package ui

import (
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/sudo-joaopuser/taskmer/internal/store"
	"github.com/sudo-joaopuser/taskmer/internal/task"
	"github.com/sudo-joaopuser/taskmer/internal/text"
)

// create makes a new task: its name, where to start from, then the editor.
type create struct {
	store     *store.Store
	stage     createStage
	name      textinput.Model
	list      list
	templates []store.Template
	notice    string
}

type createStage int

const (
	askTaskName createStage = iota
	askStart
	askTemplate
)

var startItems = []struct{ name, about string }{
	{"Use a Template", "Choose one of the .json files in your templates folder."},
	{"Use Default Template", "A small task that works, with options, progress and a full screen. Good to learn from."},
	{"Start from Scratch", "The smallest task: one step with one command."},
}

func newCreate(s *store.Store) *create {
	return &create{store: s, name: newInput("my-task", 100)}
}

func (c *create) init() tea.Cmd { return textinput.Blink }

// id is the folder name for what was typed: spaces become dashes.
func (c *create) id() string { return store.Slug(c.name.Value()) }

func (c *create) update(msg tea.Msg) tea.Cmd {
	k, isKey := msg.(tea.KeyPressMsg)
	if c.stage == askTaskName {
		if isKey && k.String() == "esc" {
			return pop
		}
		if isKey && k.String() == "enter" {
			c.named()
			return nil
		}
		var cmd tea.Cmd
		c.name, cmd = c.name.Update(msg)
		return cmd
	}
	if !isKey || c.list.key(k.String()) {
		return nil
	}
	switch s := k.String(); s {
	case "esc", "q":
		c.notice = ""
		c.stage--
		c.list = list{n: len(startItems)}
	case "1", "2", "3":
		if c.stage == askStart {
			c.list.at = int(s[0] - '1')
			return c.choose()
		}
	case "enter":
		return c.choose()
	}
	return nil
}

func (c *create) named() {
	id := c.id()
	c.notice = ""
	if err := store.CheckID(id); err != nil {
		c.notice = err.Error()
	} else if c.store.Exists(id) {
		c.notice = "A task called " + id + " already exists."
	} else {
		c.stage, c.list = askStart, list{n: len(startItems)}
	}
}

func (c *create) choose() tea.Cmd {
	c.notice = ""
	if c.stage == askTemplate {
		if len(c.templates) == 0 {
			return nil
		}
		t := c.templates[c.list.at]
		if t.Err != nil {
			c.notice = "This template has errors: " + t.Err.Error()
			return nil
		}
		return c.save(t.Src)
	}
	switch c.list.at {
	case 0:
		var err error
		if c.templates, err = c.store.Templates(); err != nil {
			c.notice = err.Error()
			return nil
		}
		c.stage, c.list = askTemplate, list{n: len(c.templates)}
		return nil
	case 1:
		return c.save(c.store.DefaultTemplate())
	}
	return c.save(task.Builtin("scratch"))
}

func (c *create) save(src []byte) tea.Cmd {
	p, err := c.store.Create(c.id(), src)
	if err != nil {
		c.notice = err.Error()
		return nil
	}
	e, err := newEditor(c.store, p)
	if err != nil {
		c.notice = err.Error()
		return nil
	}
	return replace(e)
}

func (c *create) view(w, h int) (string, *tea.Cursor) {
	f := newFrame(w, h, false)
	pg := page{title: "Create a New Task", keys: base.keys("↑↓", "move", "enter", "select", "esc", "back")}
	switch c.stage {
	case askTaskName:
		c.name.SetWidth(f.main - 3)
		pg.lines = []string{base.paint("text", "Name of the new task"), "", base.bold("title", "▌ ") + c.name.View()}
		if id := c.id(); id != "" && id != c.name.Value() {
			pg.lines = append(pg.lines, "", base.paint("pending", "The folder will be called "+id))
		}
		pg.side = about("A new task", "Each task has a folder of its own, with task-init.json and the scripts it uses.", f.side)
		pg.keys = base.keys("enter", "next", "esc", "back")
	case askStart:
		pg.title += base.paint("pending", "  ›  ") + base.paint("text", c.id())
		for i, it := range startItems {
			pg.lines = append(pg.lines, row(it.name, i == c.list.at))
		}
		it := startItems[c.list.at]
		pg.side = about(it.name, it.about, f.side)
	case askTemplate:
		pg.title = "Choose a template"
		if len(c.templates) == 0 {
			pg.lines = []string{base.paint("text", "There are no templates.")}
		}
		from, to := c.list.window(f.rows)
		for i := from; i < to; i++ {
			l := row(text.Line(c.templates[i].Name), i == c.list.at)
			if c.templates[i].Err != nil {
				l += "  " + base.paint("error", "has errors")
			}
			pg.lines = append(pg.lines, l)
		}
		if c.list.at < len(c.templates) {
			if t := c.templates[c.list.at]; t.Task != nil {
				pg.side = append(about(text.Line(t.Name), text.Line(t.Task.Description), f.side), "")
				for _, s := range t.Task.Steps {
					pg.side = append(pg.side, base.paint("pending", "○ ")+base.paint("text", text.Line(s.Name)))
				}
				pg.side = append(pg.side, "")
			}
		}
		for _, l := range wrapHard("Yours go in "+c.store.Dir+"/templates", max(f.side, 10)) {
			pg.side = append(pg.side, base.paint("pending", l))
		}
	}
	if c.notice != "" {
		pg.lines = append(pg.lines, "")
		for _, l := range wrap(text.Visible(c.notice), f.main) {
			pg.lines = append(pg.lines, base.paint("error", l))
		}
	}
	return f.draw(pg), nil
}
