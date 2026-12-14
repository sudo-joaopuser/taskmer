package store

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/sudo-joaopuser/taskmer/internal/task"
)

// Limits for the files that come with an imported task.
const (
	maxFiles = 2000
	maxBytes = 100 << 20
)

// ListFiles lists what CreateFrom copies from a folder: regular files, without
// the Git data. Links are left out, since they could lead anywhere.
func ListFiles(dir string) ([]string, error) {
	var out []string
	var total int64
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() && e.Name() == ".git" {
			return fs.SkipDir
		}
		if !e.Type().IsRegular() || e.Name() == ".git" {
			return nil
		}
		st, err := e.Info()
		if err != nil {
			return err
		}
		if total += st.Size(); total > maxBytes || len(out) >= maxFiles {
			return fmt.Errorf("the folder is too big to import (more than %d MB or %d files)", maxBytes>>20, maxFiles)
		}
		rel, err := filepath.Rel(dir, p)
		out = append(out, rel)
		return err
	})
	return out, err
}

// CreateFrom is Create for a task that comes with other files. They are copied
// first and the task shows up at once, so it is never seen half done.
func (s *Store) CreateFrom(id string, src []byte, dir string) (Project, error) {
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
	files, err := ListFiles(dir)
	if err != nil {
		return Project{}, err
	}
	tmp, err := os.MkdirTemp(s.tasksDir(), ".import-")
	if err != nil {
		return Project{}, err
	}
	defer os.RemoveAll(tmp)
	for _, f := range files {
		if f == task.FileName { // written below, with its new name
			continue
		}
		if err := copyFile(filepath.Join(dir, f), filepath.Join(tmp, f)); err != nil {
			return Project{}, err
		}
	}
	if err := os.WriteFile(filepath.Join(tmp, task.FileName), src, 0o644); err != nil {
		return Project{}, err
	}
	if err := os.Chmod(tmp, 0o755); err != nil {
		return Project{}, err
	}
	if s.Exists(id) {
		return Project{}, fmt.Errorf("a task called %q already exists", id)
	}
	if err := os.Rename(tmp, filepath.Join(s.tasksDir(), id)); err != nil {
		return Project{}, err
	}
	return s.load(id), nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if st.Mode()&0o100 != 0 { // scripts stay ready to run
		mode = 0o755
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}

// moveOld brings the folder used by the first versions, ~/taskmer, to its
// place. It says which folder to use.
func moveOld(old, dir string) string {
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		return dir
	}
	// The name is common, so make sure that it is a Taskmer folder.
	for _, sub := range []string{"tasks", "templates", filepath.Join("runs", ".locks")} {
		if st, err := os.Stat(filepath.Join(old, sub)); err != nil || !st.IsDir() {
			return dir
		}
	}
	s := &Store{old}
	if running, err := s.Active(); err != nil || len(running) > 0 {
		return old // a running task needs its files where they are, next time
	}
	if err := os.Rename(old, dir); err != nil {
		return old
	}
	return dir
}
