package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sudo-joaopuser/taskmer/internal/task"
)

func TestTasksAndTemplates(t *testing.T) {
	s, err := OpenAt(filepath.Join(t.TempDir(), "taskmer"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Create("demo", task.Builtin("scratch"))
	if err != nil || p.Err != nil || p.Task.Name != "demo" {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := s.Create("demo", task.Builtin("scratch")); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("replaced an existing task: %v", err)
	}
	for _, bad := range []string{"", ".", "..", "a/b", "../x", "-x", ".hidden", "a b", strings.Repeat("a", 65)} {
		if _, err := s.Create(bad, task.Builtin("scratch")); err == nil {
			t.Errorf("%q accepted", bad)
		}
		if _, err := s.Project(bad); err == nil {
			t.Errorf("%q found", bad)
		}
	}
	// Broken tasks are listed with the reason.
	for dir, src := range map[string]string{"broken": "{", "empty": ""} {
		_ = os.MkdirAll(filepath.Join(s.tasksDir(), dir), 0o755)
		if src != "" {
			_ = os.WriteFile(filepath.Join(s.tasksDir(), dir, task.FileName), []byte(src), 0o644)
		}
	}
	ps, err := s.Projects()
	if err != nil || len(ps) != 3 || ps[0].Err == nil || ps[2].Err == nil || ps[1].Err != nil {
		t.Errorf("%+v %v", ps, err)
	}
	ts, err := s.Templates()
	if err != nil || len(ts) != 2 || ts[0].Err != nil || ts[1].Err != nil {
		t.Errorf("%v %v", ts, err)
	}
	// A broken default template falls back to the built-in one.
	_ = os.WriteFile(filepath.Join(s.templatesDir(), "default.json"), []byte("{"), 0o644)
	if _, err := task.Parse(s.DefaultTemplate()); err != nil {
		t.Error(err)
	}
	// Deleted templates do not come back.
	_ = os.Remove(filepath.Join(s.templatesDir(), "android-build.json"))
	_, _ = OpenAt(s.Dir)
	if ts, _ := s.Templates(); len(ts) != 1 {
		t.Errorf("%d templates", len(ts))
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{"  my task  ": "my-task", "a/b\\c": "a-b-c", "crème": "cr-me", "...": "", "x.y_z-1": "x.y_z-1"} {
		if got := Slug(in); got != want || (got != "" && CheckID(got) != nil) {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestOldFolderMovesToItsPlace(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TASKMER_HOME", "")
	old, dir := filepath.Join(home, "taskmer"), filepath.Join(home, ".taskmer")

	// A folder that only has the same name is not touched.
	if err := os.MkdirAll(filepath.Join(old, "tasks"), 0o755); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(); err != nil || s.Dir != dir {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := os.Stat(filepath.Join(old, "tasks")); err != nil {
		t.Fatal("moved a folder of someone else")
	}
	_ = os.RemoveAll(dir)
	_ = os.RemoveAll(old)

	s, err := OpenAt(old)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Create("mine", task.Builtin("scratch"))
	if err != nil {
		t.Fatal(err)
	}
	// Not while a task is running.
	r, err := s.NewRun(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	release, err := r.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if s, err := Open(); err != nil || s.Dir != old {
		t.Fatalf("%+v %v", s, err)
	}
	release()
	if s, err = Open(); err != nil || s.Dir != dir || !s.Exists("mine") {
		t.Fatalf("%+v %v", s, err)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("the old folder is still there")
	}
	// Once there is a new folder, an old one is left alone.
	if _, err := OpenAt(old); err != nil {
		t.Fatal(err)
	}
	if s, err = Open(); err != nil || s.Dir != dir || !s.Exists("mine") {
		t.Fatalf("%+v %v", s, err)
	}
}
