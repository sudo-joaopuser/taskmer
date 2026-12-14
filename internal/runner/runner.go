// Package runner executes a run in a background process of its own.
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/sudo-joaopuser/taskmer/internal/store"
	"github.com/sudo-joaopuser/taskmer/internal/task"
)

// Command is the hidden argument that turns this program into a runner.
const Command = "__runner"

// Start launches the run in the background, detached from this terminal, and
// returns once it is really running.
func Start(r *store.Run) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(filepath.Join(r.Dir, store.LogFile), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	defer out.Close()
	ready, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer ready.Close()

	cmd := exec.Command(exe, Command, r.Dir)
	cmd.Dir = r.Dir
	cmd.Stdout, cmd.Stderr = out, out
	cmd.ExtraFiles = []*os.File{w}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	w.Close()
	if err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }() // avoid a zombie while this program is open

	msg, _ := io.ReadAll(ready)
	if string(msg) == "ok" {
		return nil
	}
	_ = os.RemoveAll(r.Dir) // the run never started
	if len(msg) == 0 {
		return errors.New("the background process ended before starting the task")
	}
	return errors.New(string(msg))
}

// Main is the background process. It reports to Start through file 3.
func Main(dir string) int {
	syscall.CloseOnExec(3)
	ready := os.NewFile(3, "ready")
	fail := func(err error) int {
		fmt.Fprint(ready, err)
		return 1
	}
	r, err := store.LoadRun(dir)
	if err != nil {
		return fail(err)
	}
	release, err := r.Lock()
	if err != nil {
		return fail(err)
	}
	defer release()

	signal.Ignore(syscall.SIGHUP)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	x, err := newExecution(r)
	if err != nil {
		return fail(err)
	}
	defer x.close()
	x.emit(store.Event{Kind: "start", PID: os.Getpid()})
	fmt.Fprint(ready, "ok")
	ready.Close()
	x.emit(store.Event{Kind: "end", Status: x.run(ctx)})
	return 0
}

type execution struct {
	r      *store.Run
	bash   string
	events *os.File
	log    *os.File
	orders *os.File
	desk   desk

	sessions  int // terminals opened so far
	questions int // questions asked so far
}

func newExecution(r *store.Run) (*execution, error) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		return nil, errors.New("bash not found")
	}
	x := &execution{r: r, bash: bash}
	if x.events, err = os.OpenFile(filepath.Join(r.Dir, store.EventsFile), os.O_WRONLY|os.O_APPEND, 0); err != nil {
		return nil, err
	}
	if x.log, err = os.OpenFile(filepath.Join(r.Dir, store.LogFile), os.O_WRONLY|os.O_APPEND, 0); err != nil {
		x.events.Close()
		return nil, err
	}
	if x.orders, err = r.Orders(); err != nil {
		x.events.Close()
		x.log.Close()
		return nil, err
	}
	x.desk.choice, x.desk.answer = make(chan string), make(chan store.Command)
	go x.listen()
	return x, nil
}

func (x *execution) close() {
	x.events.Close()
	x.log.Close()
	x.orders.Close()
}

func (x *execution) emit(e store.Event) {
	e.Time = time.Now().UnixMilli()
	b, _ := json.Marshal(e)
	_, _ = x.events.Write(append(b, '\n'))
}

// Env is the variables a step sees.
type Env map[string]string

// Environment builds the variables for a step of the run.
func Environment(r *store.Run, s task.Step) Env {
	env := Env{}
	for _, kv := range os.Environ() {
		k, v, _ := strings.Cut(kv, "=")
		env[k] = v
	}
	env["TERM"] = "xterm-256color"
	env["TASKMER_PROJECT"] = r.Meta.ProjectDir
	env["TASKMER_RUN"] = r.Dir
	env["TASKMER_STEP"] = s.Name
	for k, v := range r.Meta.Values {
		env[k] = v
	}
	for _, m := range []map[string]string{r.Task.Env, s.Env} {
		// Expand with the values from before this map, so that the result does
		// not depend on the order of the keys.
		expanded := map[string]string{}
		for k, v := range m {
			expanded[k] = env.expand(v)
		}
		for k, v := range expanded {
			env[k] = v
		}
	}
	return env
}

// expand replaces $NAME and ${NAME}. "$$" is a literal dollar sign.
func (env Env) expand(s string) string {
	return os.Expand(s, func(k string) string {
		if k == "$" {
			return "$"
		}
		return env[k]
	})
}

// List returns the variables in the form os/exec wants.
func (env Env) List() []string {
	out := make([]string, 0, len(env))
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

// Dir is the folder where the step runs.
func Dir(r *store.Run, s task.Step, env Env) (string, error) {
	dir := r.Meta.ProjectDir
	for _, d := range []string{r.Task.Cwd, s.Cwd} {
		if d == "" {
			continue
		}
		d = env.expand(d)
		if d == "~" || strings.HasPrefix(d, "~/") {
			d = filepath.Join(env["HOME"], d[1:])
		}
		if !filepath.IsAbs(d) {
			d = filepath.Join(dir, d)
		}
		dir = d
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", fmt.Errorf("the folder %s does not exist", dir)
	}
	return dir, nil
}
