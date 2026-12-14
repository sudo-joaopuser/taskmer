package ui

import (
	"slices"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sudo-joaopuser/taskmer/internal/store"
	"github.com/sudo-joaopuser/taskmer/internal/task"
	"github.com/sudo-joaopuser/taskmer/internal/text"
)

// form asks for the options of a task before starting it.
type form struct {
	store  *store.Store
	task   store.Project
	list   list // the options, then the Start button
	fields []formField
	notice string
}

type formField struct {
	task.Input
	value string
	input textinput.Model // type text
}

func newForm(s *store.Store, p store.Project) *form {
	f := &form{store: s, task: p}
	for _, in := range p.Task.Inputs {
		field := formField{Input: in, value: in.DefaultValue()}
		if in.Type == "text" {
			field.input = newInput("", 4096)
			field.input.SetValue(field.value)
			field.input.Blur()
		}
		f.fields = append(f.fields, field)
	}
	f.list.set(len(f.fields) + 1)
	f.focus()
	return f
}

func (f *form) init() tea.Cmd { return nil }

// field returns the option under the cursor, or nil on the Start button.
func (f *form) field() *formField {
	if f.list.at < len(f.fields) {
		return &f.fields[f.list.at]
	}
	return nil
}

func (f *form) focus() {
	for i := range f.fields {
		if f.fields[i].Type != "text" {
			continue
		}
		if i == f.list.at {
			f.fields[i].input.Focus()
		} else {
			f.fields[i].input.Blur()
		}
	}
}

// change moves a toggle or a select to another value.
func (f *formField) change(step int) {
	options := f.Options
	if f.Type == "toggle" {
		options = []string{"false", "true"}
	}
	i := slices.Index(options, f.value) + step
	f.value = options[(i+len(options))%len(options)]
}

func (f *form) update(msg tea.Msg) tea.Cmd {
	field := f.field()
	typing := field != nil && field.Type == "text"
	k, isKey := msg.(tea.KeyPressMsg)
	if isKey {
		s := k.String()
		switch s {
		case "esc":
			return pop
		case "up", "down", "tab", "shift+tab":
			f.list.key(s)
			f.focus()
			return nil
		case "enter":
			return f.start()
		}
		if !typing {
			switch {
			case s == "q":
				return pop
			case field == nil:
			case s == "space" || s == "right":
				field.change(1)
			case s == "left":
				field.change(-1)
			}
			return nil
		}
	}
	if typing {
		var cmd tea.Cmd
		field.input, cmd = field.input.Update(msg)
		field.value = field.input.Value()
		return cmd
	}
	return nil
}

func (f *form) values() map[string]string {
	values := map[string]string{}
	for _, field := range f.fields {
		values[field.ID] = field.value
	}
	return values
}

func (f *form) start() tea.Cmd {
	m, err := launch(f.store, f.task, f.values())
	if err != nil {
		f.notice = err.Error()
		return nil
	}
	return replace(m)
}

func (f *form) view(w, h int) (string, *tea.Cursor) {
	fr := newFrame(w, h, false)
	label := 0
	for _, field := range f.fields {
		label = max(label, ansi.StringWidth(text.Line(field.Title())))
	}
	label = min(label, max(fr.main-18, 8))
	pg := page{title: f.task.ID, keys: base.keys("↑↓", "move", "space", "change", "enter", "start", "esc", "back")}
	if f.notice != "" {
		pg.notice = base.paint("error", text.Line(f.notice))
	}
	from, to := f.list.window(fr.rows)
	for i := from; i < to; i++ {
		on := i == f.list.at
		if i == len(f.fields) {
			pg.lines = append(pg.lines, row("Start", on))
			continue
		}
		field := &f.fields[i]
		name := fit(text.Line(field.Title()), label) + "   "
		switch field.Type {
		case "toggle":
			value := "no"
			if field.value == "true" {
				value = "yes"
			}
			pg.lines = append(pg.lines, row(name+value, on))
		case "select":
			pg.lines = append(pg.lines, row(name+"‹ "+text.Line(field.value)+" ›", on))
		case "text":
			field.input.SetWidth(max(fr.main-label-7, 6))
			if on {
				pg.lines = append(pg.lines, row(name, true)+field.input.View())
			} else {
				pg.lines = append(pg.lines, row(name+text.Line(field.value), false))
			}
		}
	}
	t := f.task.Task
	pg.side = about(f.task.ID, text.Line(t.Description), fr.side)
	pg.side = append(pg.side, "")
	if field := f.field(); field != nil && field.Type == "select" {
		for _, o := range field.Options {
			if o == field.value {
				pg.side = append(pg.side, base.bold("title", "● "+text.Line(o)))
			} else {
				pg.side = append(pg.side, base.paint("pending", "○ "+text.Line(o)))
			}
		}
		return fr.draw(pg), nil
	}
	values := f.values()
	for _, s := range t.Steps {
		if s.Enabled(values) {
			pg.side = append(pg.side, base.paint("pending", "○ ")+base.paint("text", text.Line(s.Name)))
		} else {
			pg.side = append(pg.side, base.paint("pending", "· "+text.Line(s.Name)+", off"))
		}
	}
	return fr.draw(pg), nil
}
