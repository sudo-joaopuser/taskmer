package importer

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/sudo-joaopuser/taskmer/internal/store"
	"github.com/sudo-joaopuser/taskmer/internal/task"
	"github.com/sudo-joaopuser/taskmer/internal/text"
)

// Found is a task that can be imported.
type Found struct {
	Name string // where it is in the repository
	Src  []byte
	Task *task.Task
	Err  error  // why it cannot be imported
	Dir  string // the folder that comes with it, "" for a single file
}

// Result is what an address has. Close deletes what was downloaded.
type Result struct {
	Tasks []Found
	tmp   string
}

// Close deletes the temporary files. Tasks already saved are not affected.
func (r *Result) Close() {
	if r != nil && r.tmp != "" {
		_ = os.RemoveAll(r.tmp)
	}
}

// Get downloads the tasks of an address: a .json file or a Git repository. It
// does not save or run anything.
func Get(ctx context.Context, address string) (*Result, error) {
	address = strings.TrimSpace(address)
	if bareHost(address) {
		address = "https://" + address
	}
	r, raw, isRepo := parseRepo(address)
	switch {
	case raw != "":
		address = raw
	case isRepo:
		return getRepo(ctx, r)
	}
	src, err := Fetch(ctx, address)
	if errors.Is(err, errWebPage) {
		// It can be the page of a repository in a site of your own.
		res, gitErr := getRepo(ctx, repo{url: address})
		if gitErr == nil || ctx.Err() != nil {
			return res, gitErr
		}
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	f := Found{Name: path.Base(address), Src: src}
	f.Task, f.Err = task.Parse(src)
	return &Result{Tasks: []Found{f}}, nil
}

func getRepo(ctx context.Context, r repo) (*Result, error) {
	tmp, err := os.MkdirTemp("", "taskmer-import-")
	if err != nil {
		return nil, err
	}
	res := &Result{tmp: tmp}
	dir := filepath.Join(tmp, "repo")
	if err = clone(ctx, r, dir); err == nil {
		res.Tasks, err = find(dir, r.path)
	}
	if err != nil {
		res.Close()
		return nil, err
	}
	return res, nil
}

// How far a repository is searched.
const (
	findDepth = 5
	findFiles = 20000
)

// find looks for tasks in a folder: folders with a task-init.json, which come
// whole, and single .json files that are tasks.
func find(dir, sub string) ([]Found, error) {
	root, err := os.OpenRoot(dir) // links cannot lead outside
	if err != nil {
		return nil, err
	}
	defer root.Close()
	sub = path.Clean("/" + sub)[1:]
	if sub == "" {
		sub = "."
	}
	st, err := root.Stat(sub)
	if err != nil {
		return nil, fmt.Errorf("the repository has no %s", text.Line(sub))
	}
	if !st.IsDir() {
		if path.Base(sub) != task.FileName {
			src, err := readSmall(root, sub)
			f := Found{Name: sub, Src: src, Err: err}
			if err == nil {
				f.Task, f.Err = task.Parse(src)
			}
			return []Found{f}, nil
		}
		sub = path.Dir(sub)
	}

	var folders, files []Found
	seen := 0
	err = fs.WalkDir(root.FS(), sub, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable, there may be others
		}
		if seen++; seen > findFiles {
			return fs.SkipAll
		}
		if e.IsDir() {
			depth := strings.Count(strings.TrimPrefix(p, sub), "/")
			if e.Name() == ".git" || e.Name() == "node_modules" || depth > findDepth {
				return fs.SkipDir
			}
			src, err := readSmall(root, path.Join(p, task.FileName))
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			name := p
			if p == "." {
				name = task.FileName
			}
			f := Found{Name: name, Src: src, Err: err, Dir: filepath.Join(dir, filepath.FromSlash(p))}
			if err == nil {
				f.Task, f.Err = task.Parse(src)
			}
			folders = append(folders, f)
			if p != "." { // at the top there can be more tasks below
				return fs.SkipDir
			}
			return nil
		}
		if e.Type().IsRegular() && strings.HasSuffix(p, ".json") && path.Base(p) != task.FileName {
			// Repositories are full of other .json files, so only the ones that
			// are tasks count.
			if src, err := readSmall(root, p); err == nil {
				if t, err := task.Parse(src); err == nil {
					files = append(files, Found{Name: p, Src: src, Task: t})
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	all := append(folders, files...)
	if len(all) == 0 {
		return nil, errors.New("this repository has no tasks. Taskmer looks for " + task.FileName + " and for .json files that are tasks")
	}
	return all, nil
}

func readSmall(root *os.Root, p string) ([]byte, error) {
	st, err := root.Stat(p)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > store.MaxTaskSize {
		return nil, errors.New(p + " is not a small file")
	}
	return root.ReadFile(p)
}

// ID proposes a folder name for the task.
func (f Found) ID(address string) string {
	if f.Task != nil {
		if id := store.Slug(f.Task.Name); id != "" {
			return id
		}
	}
	if f.Name != "" && f.Name != task.FileName {
		address = f.Name
	}
	return store.Slug(strings.TrimSuffix(strings.TrimSuffix(path.Base(address), ".json"), ".git"))
}

// maxShown is how much of the files a review shows.
const maxShown = 512 << 10

// Review is everything the task runs, including the scripts that come with it.
func (f Found) Review() []Line {
	out := Review(f.Task)
	if f.Dir == "" {
		return out
	}
	files, err := store.ListFiles(f.Dir)
	if err != nil {
		return append(out, Line{}, Line{Text: "Files: " + text.Line(err.Error())})
	}
	shown := 0
	var scripts []Line
	var names []string
	for _, p := range files {
		if p == task.FileName {
			continue
		}
		name := text.Line(p)
		b, err := os.ReadFile(filepath.Join(f.Dir, p))
		switch {
		case err != nil:
			name += "  (could not be read)"
		case bytesLookBinary(b):
			name += fmt.Sprintf("  (program or data, %d KB, NOT shown)", len(b)/1024+1)
		case shown+len(b) > maxShown:
			name += fmt.Sprintf("  (%d KB, NOT shown)", len(b)/1024+1)
		default:
			shown += len(b)
			scripts = append(scripts, Line{}, Line{Text: "File " + name})
			for _, l := range strings.Split(strings.TrimRight(text.Visible(string(b)), "\n"), "\n") {
				scripts = append(scripts, Line{"    " + l, true})
			}
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		return out
	}
	out = append(out, Line{}, Line{Text: "Files that come with it:"})
	for _, n := range names {
		out = append(out, Line{Text: "    " + n})
	}
	return append(out, scripts...)
}

func bytesLookBinary(b []byte) bool {
	head := b[:min(len(b), 8000)]
	return slices.Contains(head, 0) || (len(b) <= 8000 && !utf8.Valid(b))
}

// Save adds the task to the store, with its files.
func (f Found) Save(s *store.Store, id string) (store.Project, error) {
	if f.Dir == "" {
		return s.Create(id, f.Src)
	}
	return s.CreateFrom(id, f.Src, f.Dir)
}
