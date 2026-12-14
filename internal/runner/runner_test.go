package runner

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sudo-joaopuser/taskmer/internal/store"
)

// The test binary doubles as the background process, like the real program.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == Command {
		os.Exit(Main(os.Args[2]))
	}
	os.Exit(m.Run())
}

type fixture struct {
	t *testing.T
	s *store.Store
}

func setup(t *testing.T) fixture {
	t.Helper()
	s, err := store.OpenAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return fixture{t, s}
}

func (f fixture) project(id, body string) store.Project {
	f.t.Helper()
	p, err := f.s.Create(id, []byte(`{"version":1,"name":"x",`+body+`}`))
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func (f fixture) start(p store.Project, values map[string]string) *store.Run {
	f.t.Helper()
	r, err := f.s.NewRun(p, values)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := Start(r); err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() {
		_ = r.Cancel()
		for i := 0; i < 300 && r.Alive(); i++ {
			time.Sleep(20 * time.Millisecond)
		}
	})
	return r
}

func (f fixture) finish(r *store.Run) (store.State, string) {
	f.t.Helper()
	fl := store.NewFollower(r)
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if st := fl.State(); st.Status.Over() {
			b, _ := os.ReadFile(r.LogPath())
			return st, strings.ReplaceAll(string(b), "\r\n", "\n")
		}
	}
	f.t.Fatal("the run did not finish")
	return store.State{}, ""
}

func TestStepsInputsAndEnvironment(t *testing.T) {
	f := setup(t)
	t.Setenv("OUTER", "outer")
	p := f.project("demo", `"env":{"GREETING":"$OUTER/$WHO/$$5"},
	  "inputs":[{"id":"WHO","type":"text","default":"x"},{"id":"SKIP","type":"toggle"}],
	  "steps":[
	    {"name":"one","run":"echo \"[$WHO]\"; echo \"$GREETING\"; pwd; export LOST=1"},
	    {"name":"two","run":"echo never","when":"SKIP"},
	    {"name":"three","run":"echo \"lost=$LOST step=$TASKMER_STEP\"; test -t 1 && echo tty"}]`)
	evil := `$(touch pwned); "; touch pwned #`
	st, log := f.finish(f.start(p, map[string]string{"WHO": evil}))
	if st.Status != store.OK || st.Steps[1].Status != store.Skipped {
		t.Fatalf("%+v\n%s", st, log)
	}
	for _, want := range []string{"[" + evil + "]\n", "outer/" + evil + "/$5\n", p.Dir + "\n", "lost= step=three\n", "tty\n"} {
		if !strings.Contains(log, want) {
			t.Errorf("missing %q in\n%s", want, log)
		}
	}
	if strings.Contains(log, "\r") || strings.Contains(log, "never") {
		t.Errorf("unexpected output:\n%q", log)
	}
	if _, err := os.Stat(filepath.Join(p.Dir, "pwned")); err == nil {
		t.Error("an input value was executed")
	}
}

func TestFailureStopsTheTask(t *testing.T) {
	f := setup(t)
	st, log := f.finish(f.start(f.project("demo", `"steps":[{"name":"a","run":"exit 7"},{"name":"b","run":"echo never"}]`), nil))
	if st.Status != store.Failed || st.Steps[0].Msg != "failed with exit code 7" || st.Steps[1].Status != store.Pending || strings.Contains(log, "never") {
		t.Fatalf("%+v\n%s", st, log)
	}
	st, log = f.finish(f.start(f.project("nodir", `"cwd":"/does/not/exist","steps":[{"name":"a","run":"echo never"}]`), nil))
	if st.Status != store.Failed || !strings.Contains(log, "/does/not/exist does not exist") {
		t.Fatalf("%+v\n%s", st, log)
	}
}

func TestProgress(t *testing.T) {
	f := setup(t)
	r := f.start(f.project("demo", `"steps":[
	  {"name":"a","weight":3,"progress":"\\[\\s*(\\d+)%","run":"printf '\\e[32m[ 50%% 1/2] x\\e[m\\r'; sleep 1; printf '[100%% 2/2]\\n'"},
	  {"name":"b","run":"exit 1"}]`), nil)
	fl, seen := store.NewFollower(r), false
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && !seen; time.Sleep(10 * time.Millisecond) {
		st := fl.State()
		seen = st.Steps[0].Pct == 50 && st.Percent(r.Task) == 37
	}
	if !seen {
		t.Error("50% was never reported")
	}
	st, _ := f.finish(r)
	if st.Steps[0].Pct != 100 || st.Percent(r.Task) != 75 {
		t.Errorf("pct=%d total=%d", st.Steps[0].Pct, st.Percent(r.Task))
	}
}

func TestBackgroundChildDoesNotHoldTheStep(t *testing.T) {
	f := setup(t)
	begin := time.Now()
	st, log := f.finish(f.start(f.project("demo", `"steps":[{"name":"a","run":"sleep 8 & echo hi"}]`), nil))
	if st.Status != store.OK || !strings.Contains(log, "hi") || time.Since(begin) > 5*time.Second {
		t.Fatalf("%v %+v\n%s", time.Since(begin), st, log)
	}
}

// processes reports whether any command line contains the marker.
func processes(marker string) bool { return exec.Command("pgrep", "-f", marker).Run() == nil }

func TestCancelLeavesNothingBehind(t *testing.T) {
	f := setup(t)
	// "set -m" gives the inner process a group of its own, as ninja does.
	mark := fmt.Sprintf("31%d.5", os.Getpid())
	r := f.start(f.project("demo", `"steps":[{"name":"a","run":"set -m; (trap '' HUP; sleep `+mark+`) & sleep `+mark+`"},{"name":"b","run":"echo never"}]`), nil)
	for end := time.Now().Add(5 * time.Second); !processes("^sleep "+mark) && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	if active, _ := f.s.Active(); len(active) != 1 {
		t.Fatalf("active = %d", len(active))
	}
	if err := r.Cancel(); err != nil {
		t.Fatal(err)
	}
	st, log := f.finish(r)
	if st.Status != store.Canceled || strings.Contains(log, "never") {
		t.Fatalf("%+v\n%s", st, log)
	}
	if processes("^sleep " + mark) {
		t.Error("processes left behind")
	}
}

func TestOnlyOneRunPerTask(t *testing.T) {
	f := setup(t)
	p := f.project("demo", `"steps":[{"name":"a","run":"sleep 30"}]`)
	f.start(p, nil)
	second, err := f.s.NewRun(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := Start(second); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(second.Dir); err == nil {
		t.Error("the folder of the refused run was kept")
	}
	f.start(f.project("other", `"steps":[{"name":"a","run":"sleep 30"}]`), nil)
}

func TestDeadRunnerShowsAsInterrupted(t *testing.T) {
	f := setup(t)
	r := f.start(f.project("demo", `"steps":[{"name":"a","run":"sleep 3"}]`), nil)
	if err := syscall.Kill(store.NewFollower(r).State().PID, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	if st, _ := f.finish(r); st.Status != store.Interrupted {
		t.Fatalf("%+v", st)
	}
	if r.Alive() || r.Cancel() == nil {
		t.Error("still alive")
	}
}

func TestFollowerReadsHugeLogs(t *testing.T) {
	f := setup(t)
	r := f.start(f.project("demo", `"steps":[{"name":"a","run":"seq 1 1000000; printf tail"}]`), nil)
	f.finish(r)
	lines, partial := store.NewFollower(r).Log()
	if n := len(lines); n == 0 || n > 999000 || strings.TrimRight(lines[n-1], "\r") != "1000000" || partial != "tail" {
		t.Fatalf("%d lines, partial %q", n, partial)
	}
	if len(strings.TrimRight(lines[0], "\r")) != 6 {
		t.Errorf("the first line is cut: %q", lines[0])
	}
}
