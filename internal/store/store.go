// Package store manages the Taskmer folder: tasks, templates and runs.
package store

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/sudo-joaopuser/taskmer/internal/task"
)

// Store is the Taskmer folder.
type Store struct{ Dir string }

// Project is a task folder. Err says why the task cannot run, if it cannot.
type Project struct {
	ID   string
	Dir  string
	Task *task.Task
	Err  error
}

// Template is a starting point for new tasks.
type Template struct {
	Name string
	Src  []byte
	Task *task.Task
	Err  error
}

// MaxTaskSize is the largest task file Taskmer reads.
const MaxTaskSize = 1 << 20

// Open finds the Taskmer folder, ~/.taskmer, creating it on first use. The
// TASKMER_HOME variable is for tests.
func Open() (*Store, error) {
	dir := os.Getenv("TASKMER_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		dir = moveOld(filepath.Join(home, "taskmer"), filepath.Join(home, ".taskmer"))
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	return OpenAt(dir)
}

// OpenAt is Open for a given folder.
func OpenAt(dir string) (*Store, error) {
	s := &Store{dir}
	_, statErr := os.Stat(s.templatesDir())
	for _, d := range []string{s.tasksDir(), s.templatesDir(), s.runsDir(), s.locksDir()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	if errors.Is(statErr, os.ErrNotExist) {
		for _, name := range []string{"default", "android-build"} {
			if err := os.WriteFile(filepath.Join(s.templatesDir(), name+".json"), task.Builtin(name), 0o644); err != nil {
				return nil, err
			}
		}
	}
	return s, nil
}

func (s *Store) tasksDir() string     { return filepath.Join(s.Dir, "tasks") }
func (s *Store) templatesDir() string { return filepath.Join(s.Dir, "templates") }
func (s *Store) runsDir() string      { return filepath.Join(s.Dir, "runs") }
func (s *Store) locksDir() string     { return filepath.Join(s.runsDir(), ".locks") }

var validID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// CheckID reports whether id can be the folder name of a task.
func CheckID(id string) error {
	if !validID.MatchString(id) {
		return errors.New("use only letters, numbers, - _ and . (up to 64), starting with a letter or number")
	}
	return nil
}

var notID = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// Slug turns free text into a valid folder name, or "" if nothing is left.
func Slug(name string) string {
	id := strings.TrimLeft(notID.ReplaceAllString(strings.TrimSpace(name), "-"), "-._")
	if len(id) > 64 {
		id = id[:64]
	}
	return strings.TrimRight(id, "-.")
}

// ReadFile reads a file, refusing anything that is not a small regular file.
func ReadFile(path string) ([]byte, error) {
	if st, err := os.Stat(path); err != nil {
		return nil, err
	} else if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxTaskSize+1))
	if err == nil && len(b) > MaxTaskSize {
		err = fmt.Errorf("%s is larger than 1 MB", path)
	}
	return b, err
}

// Projects lists every task folder, including the ones with errors.
func (s *Store) Projects() ([]Project, error) {
	entries, err := os.ReadDir(s.tasksDir())
	if err != nil {
		return nil, err
	}
	var out []Project
	for _, e := range entries {
		st, err := os.Stat(filepath.Join(s.tasksDir(), e.Name()))
		if err != nil || !st.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		out = append(out, s.load(e.Name()))
	}
	return out, nil
}

// Project loads one task folder by name.
func (s *Store) Project(id string) (Project, error) {
	if CheckID(id) != nil || !s.Exists(id) {
		return Project{}, fmt.Errorf("there is no task called %q in %s", id, s.tasksDir())
	}
	return s.load(id), nil
}

// Exists reports whether the task folder exists.
func (s *Store) Exists(id string) bool {
	_, err := os.Lstat(filepath.Join(s.tasksDir(), id))
	return err == nil
}

func (s *Store) load(id string) Project {
	p := Project{ID: id, Dir: filepath.Join(s.tasksDir(), id)}
	if err := CheckID(id); err != nil {
		p.Err = fmt.Errorf("bad folder name: %w", err)
		return p
	}
	p.Reload()
	return p
}

// Reload reads the task file again.
func (p *Project) Reload() {
	p.Task, p.Err = nil, nil
	src, err := ReadFile(p.File())
	if errors.Is(err, os.ErrNotExist) {
		err = fmt.Errorf("%s is missing", task.FileName)
	}
	if err == nil {
		p.Task, err = task.Parse(src)
	}
	p.Err = err
}

// File is the path of the task file.
func (p *Project) File() string { return filepath.Join(p.Dir, task.FileName) }

// Create makes a task folder holding src, renamed to id. It never replaces an
// existing task.
func (s *Store) Create(id string, src []byte) (Project, error) {
	if err := CheckID(id); err != nil {
		return Project{}, err
	}
	src, err := task.Rename(src, id)
	if err != nil {
		return Project{}, err
	}
	if _, err := task.Parse(src); err != nil {
		return Project{}, err
	}
	dir := filepath.Join(s.tasksDir(), id)
	if err := os.Mkdir(dir, 0o755); err != nil {
		if errors.Is(err, os.ErrExist) {
			return Project{}, fmt.Errorf("a task called %q already exists", id)
		}
		return Project{}, err
	}
	if err := os.WriteFile(filepath.Join(dir, task.FileName), src, 0o644); err != nil {
		return Project{}, err
	}
	return s.load(id), nil
}

// Templates lists the template files.
func (s *Store) Templates() ([]Template, error) {
	files, err := filepath.Glob(filepath.Join(s.templatesDir(), "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var out []Template
	for _, f := range files {
		t := Template{Name: strings.TrimSuffix(filepath.Base(f), ".json")}
		if t.Src, t.Err = ReadFile(f); t.Err == nil {
			t.Task, t.Err = task.Parse(t.Src)
		}
		out = append(out, t)
	}
	return out, nil
}

// DefaultTemplate is templates/default.json, or the built-in one if that file
// is gone or broken.
func (s *Store) DefaultTemplate() []byte {
	src, err := ReadFile(filepath.Join(s.templatesDir(), "default.json"))
	if err == nil {
		_, err = task.Parse(src)
	}
	if err != nil {
		return task.Builtin("default")
	}
	return src
}
