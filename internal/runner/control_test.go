package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sudo-joaopuser/taskmer/internal/store"
)

// until follows the run until its state is as wanted.
func (f fixture) until(r *store.Run, what string, ok func(store.State) bool) store.State {
	f.t.Helper()
	fl := store.NewFollower(r)
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
		if st := fl.State(); ok(st) {
			return st
		}
	}
	b, _ := os.ReadFile(r.LogPath())
	f.t.Fatalf("timeout waiting for %s: %+v\n%s", what, fl.State(), b)
	return store.State{}
}

func (f fixture) controls(r *store.Run) *store.Controls {
	f.t.Helper()
	c, err := r.Controls()
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(c.Close)
	return c
}

func shellOpen(st store.State) bool { return st.Control != nil && st.Control.Shell }

func typed(s string) store.Command { return store.Command{Op: store.OpKeys, Data: []byte(s)} }

func TestPasswordIsAskedAndNeverSaved(t *testing.T) {
	f := setup(t)
	r := f.start(f.project("demo", `"steps":[{"name":"a","run":"read -rsp 'Password: ' p < /dev/tty; echo; echo \"${#p} letters\""},
	  {"name":"b","run":"read -rp 'Go on? ' x; echo \"answer=$x\""}]`), nil)
	st := f.until(r, "password", func(st store.State) bool { return st.Waiting == "password" })
	if !st.NeedsUser() || st.Label() != "needs you" {
		t.Errorf("%+v", st)
	}
	c := f.controls(r)
	if err := c.Send(typed("s3cret-word\r")); err != nil {
		t.Fatal(err)
	}
	f.until(r, "question", func(st store.State) bool { return st.Waiting == "input" && st.Current == 1 })
	_ = c.Send(typed("yes\r"))
	end, log := f.finish(r)
	if end.Status != store.OK || end.Waiting != "" || !strings.Contains(log, "11 letters") || !strings.Contains(log, "answer=yes") {
		t.Fatalf("%+v\n%s", end, log)
	}
	files, _ := filepath.Glob(r.Dir + "/*")
	for _, name := range files {
		if st, err := os.Stat(name); err != nil || !st.Mode().IsRegular() {
			continue
		}
		if b, _ := os.ReadFile(name); strings.Contains(string(b), "s3cret") {
			t.Errorf("the password is in %s", name)
		}
	}
}

func TestBusyStepIsNotWaiting(t *testing.T) {
	f := setup(t)
	r := f.start(f.project("demo", `"steps":[{"name":"a","run":"echo quiet; sleep 2"}]`), nil)
	fl := store.NewFollower(r)
	for !fl.State().Status.Over() {
		if st := fl.State(); st.Waiting != "" {
			t.Fatalf("waiting for %s", st.Waiting)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestControlFromTheTask(t *testing.T) {
	f := setup(t)
	p := f.project("demo", `"env":{"WORD":"fromtask"},"steps":[{"name":"a","run":"echo one","control":"Patch it"},
	  {"name":"b","control":true},{"name":"c","run":"cat made-by-hand"}]`)
	r := f.start(p, nil)
	st := f.until(r, "terminal", shellOpen)
	if st.Control.Text != "Patch it" || st.Control.Step != 0 || st.Steps[0].Status != store.OK {
		t.Fatalf("%+v", st)
	}
	c := f.controls(r)
	_ = c.Send(store.Command{Op: store.OpResize, W: 91, H: 17})
	_ = c.Send(typed("echo $WORD-$COLUMNS > made-by-hand; stty size >> made-by-hand; exit\r"))
	f.until(r, "closed terminal", func(st store.State) bool { return st.Control != nil && !st.Control.Shell })
	if !r.Alive() {
		t.Fatal("went on without being told")
	}
	_ = c.Send(store.Command{Op: store.OpShell})
	f.until(r, "second terminal", func(st store.State) bool { return shellOpen(st) && st.Control.Session == 2 })
	_ = c.Send(store.Command{Op: store.OpNext}) // with the terminal still open
	st = f.until(r, "manual step", func(st store.State) bool { return shellOpen(st) && st.Control.Step == 1 })
	if st.Steps[1].Status != store.Running {
		t.Errorf("%+v", st.Steps[1])
	}
	_ = c.Send(store.Command{Op: store.OpNext})
	end, log := f.finish(r)
	if end.Status != store.OK || end.Control != nil || end.Steps[1].Status != store.OK || !strings.Contains(log, "fromtask-") || !strings.Contains(log, "17 91") {
		t.Fatalf("%+v\n%s", end, log)
	}
}

func TestPickControl(t *testing.T) {
	f := setup(t)
	p := f.project("demo", `"steps":[{"name":"a","run":"if [ -e ready ]; then echo second; else echo first; sleep 60; fi"},{"name":"b","run":"sleep 1; echo last"}]`)
	r := f.start(p, nil)
	c := f.controls(r)
	f.until(r, "first step", func(st store.State) bool { return st.Steps[0].Status == store.Running })
	time.Sleep(300 * time.Millisecond)

	// Stop this task, prepare something by hand, and run the step again.
	_ = c.Send(store.Command{Op: store.OpPickStop})
	st := f.until(r, "terminal", shellOpen)
	if st.Steps[0].Status != store.Stopped || st.Picked {
		t.Fatalf("%+v", st)
	}
	_ = c.Send(typed("touch ready\r"))
	for i := 0; i < 200; i++ {
		if _, err := os.Stat(filepath.Join(p.Dir, "ready")); err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = c.Send(store.Command{Op: store.OpRetry})

	// Wait finish.
	f.until(r, "last step", func(st store.State) bool { return st.Steps[1].Status == store.Running })
	_ = c.Send(store.Command{Op: store.OpPickWait})
	f.until(r, "pick", func(st store.State) bool { return st.Picked || st.Control != nil })
	st = f.until(r, "terminal", shellOpen)
	if st.Steps[1].Status != store.OK || st.Control.Step != 1 {
		t.Fatalf("%+v", st)
	}
	_ = c.Send(store.Command{Op: store.OpNext})
	end, log := f.finish(r)
	if end.Status != store.OK || !strings.Contains(log, "second") || !strings.Contains(log, "last") {
		t.Fatalf("%+v\n%s", end, log)
	}
}

func TestCancelWhileInControl(t *testing.T) {
	f := setup(t)
	r := f.start(f.project("demo", `"steps":[{"name":"a","run":"true","control":true}]`), nil)
	f.until(r, "terminal", shellOpen)
	begin := time.Now()
	if err := r.Cancel(); err != nil {
		t.Fatal(err)
	}
	if st, _ := f.finish(r); st.Status != store.Canceled || time.Since(begin) > 5*time.Second {
		t.Fatalf("%v %+v", time.Since(begin), st)
	}
}

func TestOrdersNeedARunner(t *testing.T) {
	f := setup(t)
	r := f.start(f.project("demo", `"steps":[{"name":"a","run":"true"}]`), nil)
	f.finish(r)
	for i := 0; i < 100 && r.Alive(); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if err := r.Order(store.OpNext); err == nil {
		t.Error("a finished run took an order")
	}
}

func TestPasswordReadKeyByKey(t *testing.T) {
	f := setup(t)
	r := f.start(f.project("demo", `"steps":[{"name":"a","run":"stty raw -echo; printf '[sudo] password for me: '; head -c 3 > /dev/null; stty sane; echo ok"}]`), nil)
	f.until(r, "password", func(st store.State) bool { return st.Waiting == "password" })
	_ = f.controls(r).Send(typed("abc"))
	if st, log := f.finish(r); st.Status != store.OK {
		t.Fatalf("%+v\n%s", st, log)
	}
}

func TestStopRightAtTheStart(t *testing.T) {
	f := setup(t)
	p := f.project("demo", `"steps":[{"name":"a","run":"sleep 60"}]`)
	for range 25 {
		r := f.start(p, nil)
		c := f.controls(r)
		fl := store.NewFollower(r)
		for fl.State().Steps[0].Status != store.Running { // no pause: the very first moment
		}
		_ = c.Send(store.Command{Op: store.OpPickStop})
		f.until(r, "terminal", shellOpen)
		_ = r.Cancel()
		f.finish(r)
		for r.Alive() {
			time.Sleep(5 * time.Millisecond)
		}
	}
}

func TestRetryAfterFixing(t *testing.T) {
	f := setup(t)
	p := f.project("demo", `"steps":[{"name":"Build","retry":true,"run":"cat fixed"},{"name":"End","run":"echo fin"}]`)
	r := f.start(p, nil)
	c := f.controls(r)
	for range 2 { // it can fail more than once
		st := f.until(r, "terminal", shellOpen)
		if st.Steps[0].Status != store.Failed || !strings.Contains(st.Control.Text, "Build failed with exit code 1. Fix it") || !st.NeedsUser() {
			t.Fatalf("%+v", st)
		}
		_ = c.Send(store.Command{Op: store.OpRetry})
		f.until(r, "the step again", func(st store.State) bool { return st.Control == nil || st.Control.Session > 1 })
	}
	f.until(r, "third terminal", func(st store.State) bool { return shellOpen(st) && st.Control.Session == 3 })
	_ = c.Send(typed("echo good > fixed; exit\r"))
	f.until(r, "closed terminal", func(st store.State) bool { return st.Control != nil && !st.Control.Shell })
	_ = c.Send(store.Command{Op: store.OpRetry})
	st, log := f.finish(r)
	if st.Status != store.OK || st.Steps[0].Status != store.OK || !strings.Contains(log, "good") || !strings.Contains(log, "fin") {
		t.Fatalf("%+v\n%s", st, log)
	}
}

func TestRetryForTheWholeTask(t *testing.T) {
	f := setup(t)
	r := f.start(f.project("demo", `"retry":true,"steps":[{"name":"a","cwd":"/does/not/exist","run":"true"}]`), nil)
	f.until(r, "terminal", shellOpen) // in the folder of the task, since its own does not exist
	_ = r.Cancel()
	if st, _ := f.finish(r); st.Status != store.Canceled {
		t.Fatalf("%+v", st)
	}
}

func TestAskBeforeAStep(t *testing.T) {
	f := setup(t)
	p := f.project("demo", `"steps":[{"name":"Build","retry":true,"env":{"X":"kept"},"ask":{"id":"MODE","text":"Clean?","options":["No","Yes, $5"]},
	  "run":"echo \"mode=$MODE x=$X\"; [ \"$MODE\" != No ]"},{"name":"End","run":"echo \"later=[$MODE]\""}]`)
	r := f.start(p, nil)
	c := f.controls(r)
	asked := func(n int) func(store.State) bool {
		return func(st store.State) bool { return st.Ask != nil && st.Ask.N == n }
	}
	st := f.until(r, "question", asked(1))
	if !st.NeedsUser() || st.Steps[0].Status != store.Running || st.Ask.Step != 0 {
		t.Fatalf("%+v", st)
	}
	_ = c.Send(store.Command{Op: store.OpAnswer, Q: 7, N: 1}) // another question
	_ = c.Send(store.Command{Op: store.OpAnswer, Q: 1, N: 2}) // no such option
	_ = c.Send(store.Command{Op: store.OpAnswer, Q: 1, N: 0})
	st = f.until(r, "terminal", shellOpen) // it failed
	if st.Ask != nil {
		t.Fatalf("%+v", st)
	}
	_ = c.Send(store.Command{Op: store.OpRetry})
	f.until(r, "the question again", asked(2))
	_ = c.Send(store.Command{Op: store.OpAnswer, Q: 2, N: 1})
	st, log := f.finish(r)
	if st.Status != store.OK || !strings.Contains(log, "mode=No x=kept") || !strings.Contains(log, "mode=Yes, $5 x=kept") || !strings.Contains(log, "later=[]") {
		t.Fatalf("%+v\n%s", st, log)
	}
}

func TestCancelAQuestion(t *testing.T) {
	f := setup(t)
	r := f.start(f.project("demo", `"steps":[{"name":"a","run":"echo ran","ask":{"id":"A","text":"Sure?","options":["No","Yes"]}}]`), nil)
	f.until(r, "question", func(st store.State) bool { return st.Ask != nil })
	_ = r.Cancel()
	if st, log := f.finish(r); st.Status != store.Canceled || st.Ask != nil || strings.Contains(log, "ran") {
		t.Fatalf("%+v\n%s", st, log)
	}
}
