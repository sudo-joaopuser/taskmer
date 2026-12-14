package ui

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sudo-joaopuser/taskmer/internal/runner"
	"github.com/sudo-joaopuser/taskmer/internal/store"
	"github.com/sudo-joaopuser/taskmer/internal/text"
)

// menu is the first screen.
type menu struct {
	store   *store.Store
	list    list
	running []runningTask
	notice  string
}

type runningTask struct {
	run   *store.Run
	state store.State
}

type menuTickMsg struct{ m *menu }

// The first three items come before the running tasks and the others after.
var menuItems = []struct{ name, about, command string }{
	{"Start one Task", "Choose one of your tasks, set its options and watch it run. It keeps running if you close the terminal.", "taskmer run <task>"},
	{"Import from a URL", "Download a task from a Git repository or a .json file. You see everything it runs before saving it.", "taskmer import <url>"},
	{"Create a New Task", "Give it a name, choose a template and edit it with Vim, with its files on the side.", "taskmer edit <task>"},
	{"Help", "How the files, the screen and the terminal control work.", "taskmer help"},
	{"Quit", "Tasks that are running go on by themselves.", ""},
}

// selectedRun is the running task under the cursor, if it is on one.
func (m *menu) selectedRun() *runningTask {
	if i := m.list.at - 3; i >= 0 && i < len(m.running) {
		return &m.running[i]
	}
	return nil
}

// item is the menu item under the cursor, when it is not on a running task.
func (m *menu) item() int {
	if m.list.at < 3 {
		return m.list.at
	}
	return m.list.at - len(m.running)
}

// Menu opens Taskmer on its first screen.
func Menu(s *store.Store) error {
	m := &menu{store: s}
	m.refresh()
	return start(m)
}

func (m *menu) init() tea.Cmd { return m.tick() }

func (m *menu) tick() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return menuTickMsg{m} })
}

func (m *menu) refresh() {
	after := m.list.at >= 3 && m.selectedRun() == nil
	before := len(m.running)
	m.running = nil
	runs, err := m.store.Active()
	if err != nil {
		m.notice = err.Error()
	}
	for _, r := range runs {
		m.running = append(m.running, runningTask{r, store.NewFollower(r).State()})
	}
	if after {
		m.list.at += len(m.running) - before
	} else if m.list.at >= 3+len(m.running) {
		m.list.at = 0 // the task that was selected has ended
	}
	m.list.set(len(menuItems) + len(m.running))
}

func (m *menu) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case menuTickMsg:
		m.refresh()
		return m.tick()
	case resumeMsg:
		m.refresh()
	case tea.KeyPressMsg:
		k := msg.String()
		if m.list.key(k) {
			return nil
		}
		switch k {
		case "1", "2", "3":
			m.list.at = int(k[0] - '1')
			return m.open()
		case "enter":
			return m.open()
		case "q", "esc":
			return pop
		}
	}
	return nil
}

func (m *menu) open() tea.Cmd {
	if r := m.selectedRun(); r != nil {
		return push(newMonitor(r.run))
	}
	switch m.item() {
	case 0:
		return push(newPicker(m.store))
	case 1:
		return push(newImport(m.store))
	case 2:
		return push(newCreate(m.store))
	case 3:
		return push(&helpScreen{})
	}
	return pop
}

func (m *menu) view(w, h int) (string, *tea.Cursor) {
	f := newFrame(w, h, false)
	pg := page{keys: base.keys("↑↓", "move", "enter", "select", "esc", "quit")}
	for i, it := range menuItems[:3] {
		pg.lines = append(pg.lines, row(it.name, i == m.list.at))
	}
	if len(m.running) > 0 {
		pg.lines = append(pg.lines, "", "  "+base.paint("pending", "Running now"))
		for i, r := range m.running {
			state := fmt.Sprintf("%d%%", r.state.Percent(r.run.Task))
			color := "pending"
			if r.state.NeedsUser() {
				state, color = r.state.Label(), "warn"
			}
			pg.lines = append(pg.lines, ends(row(r.run.Meta.Project, 3+i == m.list.at), base.paint(color, state), min(f.main, 44)))
		}
	}
	pg.lines = append(pg.lines, "")
	for i, it := range menuItems[3:] {
		pg.lines = append(pg.lines, row(it.name, 3+len(m.running)+i == m.list.at))
	}
	if from := len(pg.lines) - f.rows; from > 0 && m.list.at >= 3 {
		pg.lines = pg.lines[from:]
	}

	if r := m.selectedRun(); r != nil {
		step := r.run.Task.Steps[r.state.Current]
		pg.side = []string{base.bold("title", r.run.Meta.Project), ""}
		if r.state.NeedsUser() {
			pg.side = append(pg.side, base.paint("warn", "It is waiting for you"), "")
		}
		pg.side = append(pg.side,
			ends(base.paint("text", text.Line(step.Name)), base.paint("pending", duration(r.state.Elapsed())), f.side),
			base.track(f.side, r.state.Percent(r.run.Task), "active", time.Now()))
		pg.side = append(pg.side, command("taskmer attach "+r.run.Meta.Project, f.side)...)
	} else {
		it := menuItems[m.item()]
		pg.side = about(it.name, it.about, f.side)
		if it.command != "" {
			pg.side = append(pg.side, command(it.command, f.side)...)
		}
	}
	if m.notice != "" {
		pg.notice = base.paint("error", text.Line(m.notice))
	}
	return f.draw(pg), nil
}

// picker lists the tasks to start or edit.
type picker struct {
	store  *store.Store
	list   list
	tasks  []store.Project
	notice string
}

func newPicker(s *store.Store) *picker {
	p := &picker{store: s}
	p.refresh()
	return p
}

func (p *picker) refresh() {
	var err error
	if p.tasks, err = p.store.Projects(); err != nil {
		p.notice = err.Error()
	}
	p.list.set(len(p.tasks))
}

func (p *picker) init() tea.Cmd { return nil }

func (p *picker) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case resumeMsg:
		p.notice = ""
		p.refresh()
	case tea.KeyPressMsg:
		k := msg.String()
		if p.list.key(k) {
			p.notice = ""
			return nil
		}
		switch k {
		case "q", "esc":
			return pop
		case "enter", "e", "E":
			if len(p.tasks) == 0 {
				return nil
			}
			t := p.tasks[p.list.at]
			if k != "enter" {
				return openEditor(p.store, t, &p.notice)
			}
			if t.Err != nil {
				p.notice = "This task has errors. Press E to edit it."
				return nil
			}
			return startTask(p.store, t, &p.notice)
		}
	}
	return nil
}

// startTask opens the options of the task, or starts it if it has none.
func startTask(s *store.Store, p store.Project, notice *string) tea.Cmd {
	if len(p.Task.Inputs) > 0 {
		return push(newForm(s, p))
	}
	m, err := launch(s, p, nil)
	if err != nil {
		*notice = err.Error()
		return nil
	}
	return push(m)
}

func launch(s *store.Store, p store.Project, values map[string]string) (*monitor, error) {
	r, err := s.NewRun(p, values)
	if err != nil {
		return nil, err
	}
	if err := runner.Start(r); err != nil {
		return nil, err
	}
	return newMonitor(r), nil
}

func (p *picker) view(w, h int) (string, *tea.Cursor) {
	f := newFrame(w, h, false)
	pg := page{title: "Start one Task", keys: base.keys("↑↓", "move", "enter", "start", "e", "edit", "esc", "back")}
	if p.notice != "" {
		pg.notice = base.paint("error", text.Line(p.notice))
	}
	if len(p.tasks) == 0 {
		for _, l := range wrap("There are no tasks yet. Go back and choose \"Create a New Task\" or \"Import from a URL\".", f.main) {
			pg.lines = append(pg.lines, base.paint("text", l))
		}
		return f.draw(pg), nil
	}
	from, to := p.list.window(f.rows)
	for i := from; i < to; i++ {
		l := row(p.tasks[i].ID, i == p.list.at)
		if p.tasks[i].Err != nil {
			l += "  " + base.paint("error", "has errors")
		}
		pg.lines = append(pg.lines, l)
	}
	t := p.tasks[p.list.at]
	if t.Err != nil {
		pg.side = []string{base.bold("title", t.ID), ""}
		for _, l := range wrap(text.Visible(t.Err.Error()), f.side) {
			pg.side = append(pg.side, base.paint("error", l))
		}
		if f.side == 0 && p.notice == "" {
			pg.notice = base.paint("error", text.Line(t.Err.Error()))
		}
		return f.draw(pg), nil
	}
	pg.side = []string{base.bold("title", t.ID)}
	if t.Task.Description != "" {
		pg.side = about(t.ID, text.Line(t.Task.Description), f.side)
	}
	pg.side = append(pg.side, "")
	for i, st := range t.Task.Steps {
		if i == 7 && len(t.Task.Steps) > 8 {
			pg.side = append(pg.side, base.paint("pending", fmt.Sprintf("  and %d more", len(t.Task.Steps)-i)))
			break
		}
		pg.side = append(pg.side, base.paint("pending", "○ ")+base.paint("text", text.Line(st.Name)))
	}
	pg.side = append(pg.side, command("taskmer run "+t.ID, f.side)...)
	return f.draw(pg), nil
}
