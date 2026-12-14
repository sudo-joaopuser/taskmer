package ui

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sudo-joaopuser/taskmer/internal/runner"
	"github.com/sudo-joaopuser/taskmer/internal/task"
	"github.com/sudo-joaopuser/taskmer/internal/text"
)

// commandTimeout stops a panel command that hangs.
const commandTimeout = 10 * time.Second

type commandMsg struct {
	m     *monitor
	node  *task.Node
	lines []string
}

// commandInterval is how often a command widget runs.
func commandInterval(n *task.Node) time.Duration {
	if n.Interval == 0 {
		return 5 * time.Second
	}
	return time.Duration(n.Interval * float64(time.Second))
}

// runCommands starts the command widgets whose time has come.
func (m *monitor) runCommands() tea.Cmd {
	if m.run == nil || m.state.Status.Over() {
		return nil
	}
	var cmds []tea.Cmd
	var visit func(n *task.Node)
	visit = func(n *task.Node) {
		for i := range n.Rows {
			visit(&n.Rows[i])
		}
		for i := range n.Columns {
			visit(&n.Columns[i])
		}
		if n.Widget != "command" {
			return
		}
		c := m.commands[n]
		if c == nil {
			c = &commandState{}
			m.commands[n] = c
		}
		if !c.running && !time.Now().Before(c.next) {
			c.running = true
			cmds = append(cmds, func() tea.Msg { return commandMsg{m, n, m.output(n.Command)} })
		}
	}
	visit(m.layout)
	return tea.Batch(cmds...)
}

// output runs a panel command with the variables and folder of the task.
func (m *monitor) output(command string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	env := runner.Environment(m.run, task.Step{})
	dir, err := runner.Dir(m.run, task.Step{}, env)
	if err != nil {
		return []string{text.Line(err.Error())}
	}
	var out limitedBuffer
	cmd := exec.CommandContext(ctx, "bash", "-c", command)
	cmd.Dir, cmd.Env = dir, env.List()
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	err = cmd.Run()

	var lines []string
	if s := strings.TrimRight(out.String(), "\n"); s != "" {
		for _, l := range strings.Split(s, "\n") {
			lines = append(lines, text.Log(l))
		}
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		lines = append(lines, "timed out")
	} else if err != nil && len(lines) == 0 {
		lines = append(lines, text.Line(err.Error()))
	}
	return lines
}

// limitedBuffer keeps the beginning of the output and ignores the rest.
type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := 64<<10 - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}
