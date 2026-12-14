package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/sudo-joaopuser/taskmer/internal/store"
	"github.com/sudo-joaopuser/taskmer/internal/task"
	"github.com/sudo-joaopuser/taskmer/internal/text"
)

// desk is where the orders of the user meet what is running.
type desk struct {
	mu     sync.Mutex
	now    *program           // what gets the keys
	stop   context.CancelFunc // stops the running step, nil between steps
	picked bool               // the user wants the terminal after the step
	cols   int                // the size of the user's window, once known
	rows   int
	choice chan string // how to go on from a pause
	answer chan store.Command
}

func (d *desk) set(p *program, stop context.CancelFunc) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.now, d.stop = p, stop
}

func (d *desk) size() (cols, rows int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cols == 0 {
		return 100, 30
	}
	return d.cols, d.rows
}

// takePick tells whether the terminal was asked for, and forgets it.
func (d *desk) takePick() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	p := d.picked
	d.picked = false
	return p
}

// listen obeys the orders that arrive through the control pipe.
func (x *execution) listen() {
	lines := bufio.NewScanner(x.orders)
	for lines.Scan() {
		var c store.Command
		if json.Unmarshal(lines.Bytes(), &c) == nil {
			x.obey(c)
		}
	}
}

func (x *execution) obey(c store.Command) {
	d := &x.desk
	switch c.Op {
	case store.OpShell, store.OpNext, store.OpRetry:
		select {
		case d.choice <- c.Op:
		case <-time.After(100 * time.Millisecond): // nothing is paused
		}
		return
	case store.OpAnswer:
		select {
		case d.answer <- c:
		case <-time.After(100 * time.Millisecond): // nothing was asked
		}
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	switch c.Op {
	case store.OpKeys:
		if d.now != nil {
			d.now.typeKeys(c.Data)
		}
	case store.OpResize:
		if c.W > 0 && c.H > 0 {
			d.cols, d.rows = c.W, c.H
			if d.now != nil {
				d.now.resize(c.W, c.H)
			}
		}
	case store.OpPickWait, store.OpPickStop:
		if d.stop == nil {
			return
		}
		d.picked = true
		x.emit(store.Event{Kind: "pick", Status: store.Pending})
		if c.Op == store.OpPickStop {
			d.stop()
		}
	case store.OpPickOff:
		d.picked = false
		x.emit(store.Event{Kind: "pick", Status: store.OK})
	}
}

func (x *execution) run(ctx context.Context) store.Status {
	for i := 0; i < len(x.r.Task.Steps); {
		s := x.r.Task.Steps[i]
		if ctx.Err() != nil {
			return store.Canceled
		}
		if !s.Enabled(x.r.Meta.Values) {
			x.emit(store.Event{Kind: "step", Step: i, Status: store.Skipped})
			i++
			continue
		}
		var pos int64
		if st, err := x.log.Stat(); err == nil {
			pos = st.Size()
		}
		// Orders are taken from before the step is announced: someone can ask to
		// stop it as soon as it shows up.
		stepCtx, stop := context.WithCancel(ctx)
		if s.Run != "" {
			x.desk.set(nil, stop)
		}
		fmt.Fprintf(x.log, "\x1b[1m==> %s\x1b[m\r\n", s.Name)
		x.emit(store.Event{Kind: "step", Step: i, Status: store.Running, Pos: pos})
		status, msg := store.OK, ""
		if s.Ask != nil {
			status, msg = x.ask(ctx, stepCtx, i, &s)
		}
		if s.Run != "" && status == store.OK {
			status, msg = x.step(ctx, stepCtx, stop, i, s)
			x.desk.set(nil, nil) // also when the command did not even start
		}
		stop()
		if msg != "" {
			fmt.Fprintf(x.log, "\x1b[31m==> %s: %s\x1b[m\r\n", s.Name, msg)
		}
		picked := x.desk.takePick()
		if picked {
			x.emit(store.Event{Kind: "pick", Status: store.OK})
		}
		todo := s.Control.Text
		retry := status == store.Failed && (s.Retry || x.r.Task.Retry)
		if retry {
			todo = s.Name + " " + msg + ". Fix it, then press Ctrl+T and run it again."
		}
		paused := picked || retry || (s.Control.On && status == store.OK)
		if s.Run != "" || !paused {
			x.emit(store.Event{Kind: "step", Step: i, Status: status, Msg: msg})
		}
		if status == store.Canceled || (status != store.OK && !paused) {
			return status
		}
		if paused {
			choice := x.pause(ctx, i, s, todo)
			if choice == "" {
				return store.Canceled
			}
			if choice == store.OpRetry {
				continue
			}
			if s.Run == "" {
				x.emit(store.Event{Kind: "step", Step: i, Status: store.OK})
			}
		}
		i++
	}
	return store.OK
}

func (x *execution) command(s task.Step, args ...string) (*exec.Cmd, error) {
	env := Environment(x.r, s)
	dir, err := Dir(x.r, s, env)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(x.bash, args...)
	cmd.Dir, cmd.Env = dir, env.List()
	return cmd, nil
}

// step runs the command of a step. Canceling ctx ends the task, and stepCtx only
// the step.
func (x *execution) step(ctx, stepCtx context.Context, stop context.CancelFunc, i int, s task.Step) (store.Status, string) {
	cmd, err := x.command(s, "-c", s.Run)
	if err != nil {
		return store.Failed, err.Error()
	}
	p, err := startProgram(cmd, stepCols, stepRows)
	if err != nil {
		return store.Failed, err.Error()
	}
	defer p.ptmx.Close()
	x.desk.set(p, stop)
	defer x.desk.set(nil, nil) // before it closes, so that no order reaches it

	stopped := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-p.over:
		case <-stepCtx.Done():
			stopped = true
			// Ctrl+C also reaches what runs as another user, such as sudo.
			p.typeKeys([]byte{3})
			endSession(cmd.Process.Pid, syscall.SIGTERM, killAfter)
			<-p.over
		}
	}()

	m := newMeter(s.Progress, func(pct int) {
		x.emit(store.Event{Kind: "progress", Step: i, Pct: pct})
	})
	p.copyOutput(io.MultiWriter(x.log, m), done, func(what string) {
		x.emit(store.Event{Kind: "input", Step: i, Msg: what})
	})
	<-done

	var ee *exec.ExitError
	switch {
	case p.err == nil:
		return store.OK, ""
	case stopped && ctx.Err() != nil:
		return store.Canceled, "canceled"
	case stopped:
		return store.Stopped, "stopped by you"
	case errors.As(p.err, &ee) && ee.ExitCode() >= 0:
		return store.Failed, fmt.Sprintf("failed with exit code %d", ee.ExitCode())
	}
	return store.Failed, p.err.Error()
}

// ask waits until the user answers the question of the step, and leaves the
// answer in its variables.
func (x *execution) ask(ctx, stepCtx context.Context, i int, s *task.Step) (store.Status, string) {
	x.questions++
	n := x.questions
	x.emit(store.Event{Kind: "ask", Step: i, Status: store.Pending, N: n})
	for {
		select {
		case c := <-x.desk.answer:
			if c.Q != n || c.N < 0 || c.N >= len(s.Ask.Options) {
				continue // from a screen that was showing another question
			}
			answer := s.Ask.Options[c.N]
			fmt.Fprintf(x.log, "\x1b[36m==> %s %s\x1b[m\r\n", text.Line(s.Ask.Text), text.Line(answer))
			x.emit(store.Event{Kind: "ask", Step: i, Status: store.OK, N: n})
			env := map[string]string{}
			maps.Copy(env, s.Env)
			env[s.Ask.ID] = strings.ReplaceAll(answer, "$", "$$")
			s.Env = env
			return store.OK, ""
		case <-stepCtx.Done():
			if ctx.Err() != nil {
				return store.Canceled, "canceled"
			}
			return store.Stopped, "stopped by you"
		}
	}
}

// pause gives the terminal to the user and waits until they choose how to go
// on. It returns OpNext, OpRetry, or nothing if the task was canceled.
func (x *execution) pause(ctx context.Context, i int, s task.Step, todo string) string {
	say := func(what string) { fmt.Fprintf(x.log, "\x1b[36m==> %s\x1b[m\r\n", what) }
	say("The terminal is yours")
	for {
		x.sessions++
		n := x.sessions
		choice := make(chan string, 1)
		shellCtx, stop := context.WithCancel(ctx)
		go func() { // an order can arrive while the terminal is open
			defer close(choice)
			select {
			case c := <-x.desk.choice:
				choice <- c
				stop()
			case <-shellCtx.Done():
			}
		}()
		x.emit(store.Event{Kind: "control", Step: i, Status: store.Running, Msg: todo, N: n})
		if err := x.shell(shellCtx, s, n); err != nil {
			say("The terminal did not open: " + err.Error())
		}
		stop()

		c := <-choice
		for c == "" { // the user closed the terminal, and has to say what now
			x.emit(store.Event{Kind: "control", Step: i, Status: store.Pending, Msg: todo, N: n})
			select {
			case c = <-x.desk.choice:
			case <-ctx.Done():
				return ""
			}
		}
		if ctx.Err() != nil {
			return ""
		}
		if c != store.OpShell {
			x.emit(store.Event{Kind: "control", Status: store.OK})
			say("Going on")
			return c
		}
	}
}

// shell runs an interactive terminal in the folder of the step.
func (x *execution) shell(ctx context.Context, s task.Step, n int) error {
	out, err := os.OpenFile(x.r.ShellFile(n), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	cmd, err := x.command(s, "-i")
	if err != nil { // its folder does not exist, which can be what has to be fixed
		cmd = exec.Command(x.bash, "-i")
		cmd.Dir, cmd.Env = x.r.Meta.ProjectDir, Environment(x.r, s).List()
	}
	cols, rows := x.desk.size()
	p, err := startProgram(cmd, cols, rows)
	if err != nil {
		return err
	}
	defer p.ptmx.Close()
	x.desk.set(p, nil)
	defer x.desk.set(nil, nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-p.over:
		case <-ctx.Done():
			endSession(cmd.Process.Pid, syscall.SIGHUP, 3*time.Second)
			<-p.over
		}
	}()
	p.copyOutput(out, done, nil)
	<-done
	return nil
}
