package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sudo-joaopuser/taskmer/internal/task"
)

// Run is one execution of a task. Everything about it lives in its folder.
type Run struct {
	ID   string
	Dir  string
	Meta Meta
	Task *task.Task
}

// Meta is what run.json records when the run is created.
type Meta struct {
	Project    string            `json:"project"`
	ProjectDir string            `json:"project_dir"`
	Values     map[string]string `json:"values"`
}

// File names inside a run folder.
const (
	EventsFile = "events.jsonl"
	LogFile    = "output.log"
	lockFile   = "lock"
	metaFile   = "run.json"
)

// NewRun creates the folder of a run. The task file is copied, so editing the
// task later does not change runs that already started.
func (s *Store) NewRun(p Project, values map[string]string) (*Run, error) {
	src, err := ReadFile(p.File())
	if err != nil {
		return nil, err
	}
	t, err := task.Parse(src)
	if err != nil {
		return nil, err
	}
	if values, err = t.Values(values); err != nil {
		return nil, err
	}
	r := &Run{Task: t, Meta: Meta{Project: p.ID, ProjectDir: p.Dir, Values: values}}
	base := time.Now().Format("20060102-150405") + "-" + p.ID
	for i := 1; ; i++ {
		r.ID = base
		if i > 1 {
			r.ID = fmt.Sprintf("%s-%d", base, i)
		}
		r.Dir = filepath.Join(s.runsDir(), r.ID)
		err := os.Mkdir(r.Dir, 0o700) // logs can hold private data
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) || i > 100 {
			return nil, err
		}
	}
	meta, err := json.MarshalIndent(r.Meta, "", "  ")
	if err != nil {
		return nil, err
	}
	for name, b := range map[string][]byte{"task.json": src, metaFile: meta, EventsFile: nil, LogFile: nil} {
		if err := os.WriteFile(filepath.Join(r.Dir, name), b, 0o600); err != nil {
			return nil, err
		}
	}
	if err := makeControl(r.Dir); err != nil {
		return nil, err
	}
	return r, nil
}

// LoadRun reads a run folder.
func LoadRun(dir string) (*Run, error) {
	b, err := ReadFile(filepath.Join(dir, metaFile))
	if err != nil {
		return nil, err
	}
	r := &Run{ID: filepath.Base(dir), Dir: dir}
	if err := json.Unmarshal(b, &r.Meta); err != nil {
		return nil, err
	}
	src, err := ReadFile(filepath.Join(dir, "task.json"))
	if err != nil {
		return nil, err
	}
	r.Task, err = task.Parse(src)
	return r, err
}

// runDirs lists run folders, newest first.
func (s *Store) runDirs() ([]string, error) {
	entries, err := os.ReadDir(s.runsDir())
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, filepath.Join(s.runsDir(), e.Name()))
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(out)))
	return out, nil
}

func (s *Store) runsWhere(keep func(dir string) bool) ([]*Run, error) {
	dirs, err := s.runDirs()
	if err != nil {
		return nil, err
	}
	var out []*Run
	for _, dir := range dirs {
		if !keep(dir) {
			continue
		}
		if r, err := LoadRun(dir); err == nil {
			out = append(out, r)
		}
	}
	return out, nil
}

// Runs lists every run that started, newest first.
func (s *Store) Runs() ([]*Run, error) {
	return s.runsWhere(func(dir string) bool {
		st, err := os.Stat(filepath.Join(dir, EventsFile))
		return err == nil && st.Size() > 0
	})
}

// Active lists the runs in progress, newest first.
func (s *Store) Active() ([]*Run, error) {
	return s.runsWhere(func(dir string) bool { return locked(filepath.Join(dir, lockFile)) })
}

// FindRun finds a run by its ID or by task name. For a task name, the run in
// progress wins over older ones. An empty name means the only run in progress.
func (s *Store) FindRun(name string) (*Run, error) {
	active, err := s.Active()
	if err != nil {
		return nil, err
	}
	if name == "" {
		switch len(active) {
		case 0:
			return nil, errors.New("no task is running")
		case 1:
			return active[0], nil
		}
		return nil, errors.New("more than one task is running, choose one from: taskmer ps")
	}
	all, err := s.Runs()
	if err != nil {
		return nil, err
	}
	for _, r := range append(active, all...) {
		if r.ID == name || r.Meta.Project == name {
			return r, nil
		}
	}
	return nil, fmt.Errorf("there is no run called %q, see: taskmer ps -a", name)
}

// Lock marks the run as alive, and its task as busy, until release is called.
// The kernel drops the locks when the process dies.
func (r *Run) Lock() (release func(), err error) {
	p, err := lock(filepath.Join(filepath.Dir(r.Dir), ".locks", r.Meta.Project))
	if errors.Is(err, unix.EAGAIN) || errors.Is(err, unix.EACCES) {
		return nil, fmt.Errorf("%s is already running, see it with: taskmer attach %s", r.Meta.Project, r.Meta.Project)
	} else if err != nil {
		return nil, err
	}
	l, err := lock(filepath.Join(r.Dir, lockFile))
	if err != nil {
		p.Close()
		return nil, err
	}
	return func() { l.Close(); p.Close() }, nil
}

// These are open file description locks: unlike flock they can be queried
// without being taken, so looking at a run never disturbs it.
func lock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.FcntlFlock(f.Fd(), unix.F_OFD_SETLK, &unix.Flock_t{Type: unix.F_WRLCK}); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func locked(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	q := unix.Flock_t{Type: unix.F_WRLCK}
	return unix.FcntlFlock(f.Fd(), unix.F_OFD_GETLK, &q) == nil && q.Type != unix.F_UNLCK
}

// Alive reports whether the run is in progress.
func (r *Run) Alive() bool { return locked(filepath.Join(r.Dir, lockFile)) }

// Cancel asks the runner to stop the task. It returns before the task is gone.
func (r *Run) Cancel() error {
	pid := NewFollower(r).State().PID
	if !r.Alive() {
		return errors.New("this run is not in progress")
	}
	if pid <= 1 {
		return errors.New("the task is still starting, try again")
	}
	// The lock is held, so the recorded PID still belongs to the runner.
	return syscall.Kill(pid, syscall.SIGTERM)
}
