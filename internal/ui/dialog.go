package ui

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/sudo-joaopuser/taskmer/internal/store"
	"github.com/sudo-joaopuser/taskmer/internal/text"
)

// dialog asks for one choice, over the screen.
type dialog struct {
	title   string
	text    string
	warning string
	options []option
	list    list
	ask     int  // the question it shows, or 0
	pick    bool // it is about the step below, and follows the task
	step    int
}

type option struct {
	name, about string
	do          func() tea.Cmd
}

func newDialog(title, text string, options []option) *dialog {
	return &dialog{title: title, text: text, options: options, list: list{n: len(options)}}
}

// key returns the chosen option, and whether the dialog is over.
func (d *dialog) key(k string) (chosen *option, over bool) {
	if d.list.key(k) {
		return nil, false
	}
	if len(k) == 1 && k[0] >= '1' && int(k[0]-'1') < len(d.options) {
		return &d.options[k[0]-'1'], true
	}
	switch k {
	case "enter":
		return &d.options[d.list.at], true
	case "esc", "q":
		return nil, true
	}
	return nil, false
}

func (d *dialog) view(w, h int) []string {
	bw := min(w-2, 66)
	lines := []string{""}
	if d.text != "" {
		for _, l := range wrap(d.text, bw-4) {
			lines = append(lines, base.paint("text", l))
		}
		lines = append(lines, "")
	}
	if d.warning != "" {
		for _, l := range wrap(d.warning, bw-4) {
			lines = append(lines, base.paint("warn", l))
		}
		lines = append(lines, "")
	}
	for i, o := range d.options {
		on := i == d.list.at
		lines = append(lines, row(fmt.Sprintf("%d  %s", i+1, o.name), on))
		if on && o.about != "" {
			for _, l := range wrap(o.about, bw-9) {
				lines = append(lines, "     "+base.paint("pending", l))
			}
		}
	}
	lines = append(lines, "", base.keys("↑↓", "move", "enter", "choose", "esc", "close"))
	return base.box(d.title, lines, bw, min(len(lines)+2, h))
}

// pickDialog offers to take control of a running step.
func (m *monitor) pickDialog() *dialog {
	i := m.state.Current
	name := text.Line(m.task.Steps[i].Name)
	wait := option{"Wait finish", "Lets " + name + " end. The terminal is yours before the next step.", m.order(store.OpPickWait)}
	if m.state.Picked {
		wait = option{"Do not stop after " + name, "The task goes on by itself, as before.", m.order(store.OpPickOff)}
	}
	open := option{"Open another terminal", "A new one, in the folder of the task. " + name + " keeps running, and ctrl+t changes between the two.", m.openSide}
	if m.side != nil {
		open.name = "Back to the other terminal"
	}
	options := []option{
		{"Go to the terminal of " + name, "The same one where it is running: you see it all and can type in it.", m.typeInStep},
		open,
		{"Stop this task", "Stops " + name + " now and gives you the terminal. Then you go on, or run it again.", m.order(store.OpPickStop)},
		wait,
	}
	d := newDialog("Pick Control", "", options)
	d.pick, d.step = true, i
	return d
}

// controlDialog asks how to go on from a pause.
func (m *monitor) controlDialog() *dialog {
	c := m.state.Control
	name := text.Line(m.task.Steps[c.Step].Name)
	next := option{"Finish the task", "There are no more steps.", m.order(store.OpNext)}
	for i := c.Step + 1; i < len(m.task.Steps); i++ {
		if m.task.Steps[i].Enabled(m.values) {
			n := text.Line(m.task.Steps[i].Name)
			next = option{"Continue with " + n, "Gives the terminal back and starts " + n + ".", m.order(store.OpNext)}
			break
		}
	}
	back := option{"Back to the terminal", "You have not finished yet.", m.enterShell}
	if !c.Shell {
		back = option{"Open the terminal again", "You have not finished yet.", m.order(store.OpShell)}
	}
	options := []option{next, back}
	if m.task.Steps[c.Step].Run != "" {
		again := option{"Run " + name + " again", "Gives the terminal back and repeats " + name + ".", m.order(store.OpRetry)}
		if m.state.Steps[c.Step].Status == store.Failed { // it is what one wants after fixing it
			next.name += ", without it"
			options = []option{again, back, next}
		} else {
			options = append(options, again)
		}
	}
	options = append(options, option{"Cancel the task", "Stops everything. The next steps do not run.", func() tea.Cmd {
		if err := m.run.Cancel(); err != nil {
			m.notice = err.Error()
		}
		return nil
	}})
	msg := text.Line(c.Text)
	if msg == "" {
		msg = "Did you finish what you had to do?"
	}
	return newDialog("The terminal is yours", msg, options)
}

// askDialog shows the question of the step.
func (m *monitor) askDialog() *dialog {
	q := *m.state.Ask
	s := m.task.Steps[q.Step]
	if s.Ask == nil {
		return nil
	}
	var options []option
	for i, o := range s.Ask.Options {
		options = append(options, option{text.Line(o), "", func() tea.Cmd {
			if err := m.run.Send(store.Command{Op: store.OpAnswer, Q: q.N, N: i}); err != nil {
				m.notice = err.Error()
			}
			return nil
		}})
	}
	d := newDialog(text.Line(s.Name), text.Line(s.Ask.Text), options)
	d.warning, d.ask = text.Line(s.Ask.Warning), q.N
	return d
}

// order returns an action that sends an order to the runner.
func (m *monitor) order(op string) func() tea.Cmd {
	return func() tea.Cmd {
		if err := m.run.Order(op); err != nil {
			m.notice = err.Error()
		}
		return nil
	}
}
