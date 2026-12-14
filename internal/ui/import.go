package ui

import (
	"context"
	"fmt"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sudo-joaopuser/taskmer/internal/importer"
	"github.com/sudo-joaopuser/taskmer/internal/store"
	"github.com/sudo-joaopuser/taskmer/internal/text"
)

// importScreen downloads a task, shows what it runs and saves it after a yes.
type importScreen struct {
	store  *store.Store
	stage  importStage
	url    textinput.Model
	name   textinput.Model
	cancel context.CancelFunc
	result *importer.Result
	list   list // the tasks found
	found  importer.Found
	review []importer.Line
	top    int // first review line on screen
	end    bool
	notice string
}

type importStage int

const (
	askURL importStage = iota
	loading
	choosing
	reviewing
	askName
)

type fetchedMsg struct {
	s   *importScreen
	ctx context.Context
	res *importer.Result
	err error
}

func newImport(s *store.Store) *importScreen {
	return &importScreen{store: s, url: newInput("https://github.com/user/repo", 2048), name: newInput("name", 64)}
}

func (s *importScreen) init() tea.Cmd { return textinput.Blink }

func (s *importScreen) update(msg tea.Msg) tea.Cmd {
	if m, ok := msg.(fetchedMsg); ok {
		if m.s != s {
			return nil
		}
		if m.ctx.Err() != nil || s.stage != loading { // canceled
			m.res.Close()
			return nil
		}
		s.fetched(m.res, m.err)
		return nil
	}
	k, isKey := msg.(tea.KeyPressMsg)
	var cmd tea.Cmd
	switch s.stage {
	case askURL:
		if isKey && k.String() == "esc" {
			return pop
		}
		if isKey && k.String() == "enter" {
			return s.fetch()
		}
		s.url, cmd = s.url.Update(msg)
	case loading:
		if isKey && (k.String() == "esc" || k.String() == "q") {
			s.cancel()
			s.stage = askURL
		}
	case choosing:
		if !isKey || s.list.key(k.String()) {
			return nil
		}
		switch k.String() {
		case "enter":
			s.choose()
		case "esc", "q":
			s.discard()
		}
	case reviewing:
		if isKey {
			s.reviewKey(k.String())
		}
	case askName:
		if isKey && k.String() == "esc" {
			s.stage = reviewing
			return nil
		}
		if isKey && k.String() == "enter" {
			return s.save()
		}
		s.name, cmd = s.name.Update(msg)
	}
	return cmd
}

func (s *importScreen) fetch() tea.Cmd {
	s.notice, s.stage = "", loading
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	address := s.url.Value()
	return func() tea.Msg {
		res, err := importer.Get(ctx, address)
		return fetchedMsg{s, ctx, res, err}
	}
}

func (s *importScreen) fetched(res *importer.Result, err error) {
	if err != nil {
		s.stage, s.notice = askURL, err.Error()
		return
	}
	s.result, s.list = res, list{n: len(res.Tasks)}
	if len(res.Tasks) > 1 {
		s.stage = choosing
		return
	}
	s.choose()
}

// choose opens the review of the task under the cursor.
func (s *importScreen) choose() {
	s.found, s.notice = s.result.Tasks[s.list.at], ""
	if err := s.found.Err; err != nil {
		s.notice = "This task has errors. " + err.Error()
		if s.stage != choosing {
			s.discard()
		}
		return
	}
	s.review = s.found.Review()
	s.stage, s.top, s.end = reviewing, 0, false
	s.name.SetValue(s.found.ID(s.url.Value()))
}

// discard deletes what was downloaded and goes back to the address.
func (s *importScreen) discard() {
	s.result.Close()
	s.result, s.stage = nil, askURL
}

func (s *importScreen) reviewKey(k string) {
	switch k {
	case "up", "k":
		s.top--
	case "down", "j":
		s.top++
	case "pgup":
		s.top -= 10
	case "pgdown", "space":
		s.top += 10
	case "esc", "n", "N", "q":
		if len(s.result.Tasks) > 1 {
			s.stage = choosing
		} else {
			s.discard()
		}
	case "y", "Y":
		if s.end {
			s.stage, s.notice = askName, ""
		}
	}
}

func (s *importScreen) save() tea.Cmd {
	p, err := s.found.Save(s.store, s.name.Value())
	if err != nil {
		s.notice = err.Error()
		return nil
	}
	s.result.Close()
	pk := newPicker(s.store)
	for i, t := range pk.tasks {
		if t.ID == p.ID {
			pk.list.at = i
		}
	}
	return replace(pk)
}

func (s *importScreen) view(w, h int) (string, *tea.Cursor) {
	if s.stage == reviewing {
		return s.reviewView(w, h), nil
	}
	f := newFrame(w, h, false)
	pg := page{title: "Import from a URL"}
	pg.side = about("Import from a URL", "Paste the address of a Git repository (GitHub, GitLab or any other), of a folder in it, or of a .json file. The scripts of the task come along.", f.side)
	pg.side = append(pg.side, command("taskmer import <url>", f.side)...)
	switch s.stage {
	case askURL:
		s.url.SetWidth(f.main - 3)
		pg.lines = []string{base.paint("text", "Address of the Git repository or .json file"), "", base.bold("title", "▌ ") + s.url.View()}
		pg.keys = base.keys("enter", "download", "esc", "back")
	case loading:
		pg.lines = []string{base.paint("text", "Downloading...")}
		pg.keys = base.keys("esc", "stop")
	case choosing:
		pg.keys = base.keys("↑↓", "move", "enter", "select", "esc", "back")
		from, to := s.list.window(f.rows)
		for i := from; i < to; i++ {
			l := row(text.Line(s.result.Tasks[i].Name), i == s.list.at)
			if s.result.Tasks[i].Err != nil {
				l += "  " + base.paint("error", "has errors")
			}
			pg.lines = append(pg.lines, l)
		}
		if t := s.result.Tasks[s.list.at].Task; t != nil {
			pg.side = append(about(text.Line(t.Name), text.Line(t.Description), f.side), "")
			for _, st := range t.Steps {
				pg.side = append(pg.side, base.paint("pending", "○ ")+base.paint("text", text.Line(st.Name)))
			}
		}
	case askName:
		s.name.SetWidth(f.main - 3)
		pg.lines = []string{base.paint("text", "Save the task as"), "", base.bold("title", "▌ ") + s.name.View()}
		pg.keys = base.keys("enter", "save", "esc", "back")
	}
	if s.notice != "" {
		pg.lines = append(pg.lines, "")
		for _, l := range wrap(text.Visible(s.notice), f.main) {
			pg.lines = append(pg.lines, base.paint("error", l))
		}
	}
	return f.draw(pg), nil
}

// reviewView never cuts a line short, since the end could hide a command.
func (s *importScreen) reviewView(w, h int) string {
	f := newFrame(w, h, true)
	var all []string
	for _, l := range s.review {
		color := "pending"
		if l.Code {
			color = "title"
		}
		for _, part := range wrapHard(l.Text, f.main) {
			all = append(all, base.paint(color, part))
		}
	}
	room := f.rows
	s.top = max(min(s.top, len(all)-room), 0)
	end := min(s.top+room, len(all))
	s.end = s.end || end == len(all)

	pg := page{title: "Import from a URL", lines: all[s.top:end], notice: base.paint("warn", "Read what this task runs. Only save it if you trust it.")}
	pg.keys = base.keys("↑↓", "read", "n", "discard")
	if s.end {
		pg.keys += "   " + base.keys("y", "save this task")
	} else {
		pg.keys += "   " + base.paint("warn", fmt.Sprintf("%d more lines, go to the end to save", len(all)-end))
	}
	return f.draw(pg)
}

// wrapHard breaks at exactly w cells, so that spaces are never dropped.
func wrapHard(s string, w int) []string {
	var out []string
	for ansi.StringWidth(s) > w {
		head := ansi.Truncate(s, w, "")
		if head == "" {
			break
		}
		out = append(out, head)
		s = s[len(head):]
	}
	return append(out, s)
}
