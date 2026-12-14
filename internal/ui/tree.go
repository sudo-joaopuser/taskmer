package ui

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/sudo-joaopuser/taskmer/internal/task"
)

// entry is a file or folder of the project. The root has an empty path.
type entry struct {
	path  string // relative to the project, with slashes
	dir   bool
	depth int
}

// tree is the folder structure of a project. Every change goes through
// os.Root, which refuses paths and links that lead outside the project.
type tree struct {
	root    *os.Root
	name    string
	closed  map[string]bool // folders that are collapsed
	entries []entry
	list    list
}

// maxEntries keeps huge folders from freezing the screen.
const maxEntries = 2000

func newTree(dir string) (*tree, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	t := &tree{root: root, name: filepath.Base(dir), closed: map[string]bool{}}
	t.refresh()
	return t, nil
}

func isSwap(name string) bool {
	return strings.HasPrefix(name, ".") && len(name) > 4 && strings.HasPrefix(path.Ext(name), ".sw")
}

func (t *tree) refresh() {
	at := t.selected().path
	t.entries = []entry{{dir: true}}
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		items, err := fs.ReadDir(t.root.FS(), path.Join(".", dir))
		if err != nil {
			return
		}
		sort.SliceStable(items, func(i, j int) bool { return !items[i].IsDir() && items[j].IsDir() })
		for _, it := range items {
			if isSwap(it.Name()) || len(t.entries) >= maxEntries {
				continue
			}
			e := entry{path.Join(dir, it.Name()), it.IsDir(), depth}
			t.entries = append(t.entries, e)
			if e.dir && !t.closed[e.path] {
				walk(e.path, depth+1)
			}
		}
	}
	walk("", 1)
	t.list.set(len(t.entries))
	t.choose(at)
}

// choose moves the cursor to a path, if it is there.
func (t *tree) choose(p string) {
	for i, e := range t.entries {
		if e.path == p {
			t.list.at = i
			return
		}
	}
}

func (t *tree) selected() entry {
	if t.list.at < len(t.entries) {
		return t.entries[t.list.at]
	}
	return entry{dir: true}
}

// folder is where a new file goes: the selected folder, or the one that holds
// the selected file.
func (t *tree) folder() string {
	e := t.selected()
	if e.dir {
		return e.path
	}
	if d := path.Dir(e.path); d != "." {
		return d
	}
	return ""
}

func checkName(name string) error {
	if strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return errors.New("the name has invalid characters")
	}
	if strings.TrimSpace(name) == "" || name == "." || !filepath.IsLocal(name) {
		return errors.New("use a name inside the project, like scripts/upload.sh")
	}
	return nil
}

// create makes a file or a folder, and any folder missing on the way. It
// returns the new path and never replaces anything.
func (t *tree) create(name string, dir bool) (string, error) {
	if strings.HasSuffix(name, "/") {
		dir = true
	}
	if err := checkName(name); err != nil {
		return "", err
	}
	p := path.Join(t.folder(), name)
	if _, err := t.root.Lstat(p); err == nil {
		return "", errors.New(p + " already exists")
	}
	parent := path.Dir(p)
	if dir {
		parent = p
	}
	if err := t.root.MkdirAll(parent, 0o755); err != nil {
		return "", err
	}
	if !dir {
		mode, content := os.FileMode(0o644), ""
		if strings.HasSuffix(p, ".sh") { // scripts are ready to run
			mode, content = 0o755, "#!/usr/bin/env bash\nset -euo pipefail\n\n"
		}
		f, err := t.root.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return "", err
		}
		_, err = f.WriteString(content)
		if err := errors.Join(err, f.Close()); err != nil {
			return "", err
		}
	}
	for d := path.Dir(p); d != "."; d = path.Dir(d) {
		delete(t.closed, d)
	}
	t.refresh()
	t.choose(p)
	return p, nil
}

// fixed explains why an entry cannot be renamed or deleted, if it cannot.
func (t *tree) fixed(p string) error {
	switch p {
	case "":
		return errors.New("this is the task folder itself")
	case task.FileName:
		return errors.New(task.FileName + " is the task itself and has to stay")
	}
	return nil
}

func (t *tree) rename(from, name string) error {
	if err := errors.Join(t.fixed(from), checkName(name)); err != nil {
		return err
	}
	to := path.Join(path.Dir(from), name)
	if _, err := t.root.Lstat(to); err == nil {
		return errors.New(to + " already exists")
	}
	if err := t.root.MkdirAll(path.Dir(to), 0o755); err != nil {
		return err
	}
	if err := t.root.Rename(from, to); err != nil {
		return err
	}
	t.refresh()
	t.choose(to)
	return nil
}

func (t *tree) remove(p string) error {
	if err := t.fixed(p); err != nil {
		return err
	}
	if err := t.root.RemoveAll(p); err != nil {
		return err
	}
	t.refresh()
	return nil
}
