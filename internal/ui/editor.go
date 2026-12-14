package ui

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sudo-joaopuser/taskmer/internal/store"
	"github.com/sudo-joaopuser/taskmer/internal/task"
	"github.com/sudo-joaopuser/taskmer/internal/text"
)

// editor shows Vim on the left and the structure of a task on the right.
type editor struct {
	store   *store.Store
	project store.Project
	stamp   string // changes when the task file is saved
	scripts map[string]scriptCheck
	tree    *tree
	panes   map[string]*pane
	current string // the file in Vim, "" for the guide
	typing  bool   // keys go to Vim
	ask     *question
	preview *monitor
	help    bool
	helpTop int
	notice  string
	w, h    int
}

// question is asked on the bottom line.
type question struct {
	text  string
	input *textinput.Model // nil for yes or no
	yes   func(answer string) tea.Cmd
}

type editorTickMsg struct{ e *editor }

func newEditor(s *store.Store, p store.Project) (*editor, error) {
	if _, err := findVim(); err != nil {
		return nil, err
	}
	t, err := newTree(p.Dir)
	if err != nil {
		return nil, err
	}
	e := &editor{store: s, project: p, tree: t, panes: map[string]*pane{}}
	t.choose(task.FileName)
	e.check()
	return e, nil
}

// openEditor is the command that shows the editor, or the reason it cannot.
func openEditor(s *store.Store, p store.Project, notice *string) tea.Cmd {
	e, err := newEditor(s, p)
	if err != nil {
		*notice = err.Error()
		return nil
	}
	return push(e)
}

// Edit opens the editor directly.
func Edit(s *store.Store, p store.Project) error {
	e, err := newEditor(s, p)
	if err != nil {
		return err
	}
	return start(e)
}

func (e *editor) grabsKeys() bool { return true }

func (e *editor) init() tea.Cmd {
	return tea.Batch(e.tick(), e.open(task.FileName))
}

func (e *editor) tick() tea.Cmd {
	return tea.Tick(500*time.Millisecond, func(time.Time) tea.Msg { return editorTickMsg{e} })
}

// check validates the task again if the file changed.
func (e *editor) check() {
	stamp := "missing"
	if st, err := os.Stat(e.project.File()); err == nil {
		stamp = fmt.Sprint(st.ModTime().UnixNano(), st.Size())
	}
	if stamp != e.stamp {
		e.stamp = stamp
		e.project.Reload()
	}
	e.checkScripts()
}

func (e *editor) treeWidth() int { return min(max(e.w*28/100, 18), 36) }

func (e *editor) paneSize() (w, h int) { return e.w - 4 - e.treeWidth() - divider, e.h - 5 }

// open shows a file in its own Vim, which stays open when changing files.
func (e *editor) open(p string) tea.Cmd {
	e.notice = ""
	w, h := e.paneSize()
	var cmd tea.Cmd
	if e.panes[p] == nil {
		pane, err := newVimPane(filepath.Join(e.project.Dir, filepath.FromSlash(p)), w, h)
		if err != nil {
			e.notice = err.Error()
			return nil
		}
		e.panes[p] = pane
		cmd = pane.wait()
	}
	e.panes[p].resize(w, h)
	e.current, e.typing = p, true
	return cmd
}

func (e *editor) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		e.w, e.h = msg.Width, msg.Height
		w, h := e.paneSize()
		for _, p := range e.panes {
			p.resize(w, h)
		}
	case editorTickMsg:
		if msg.e == e {
			e.tree.refresh()
			e.check()
			return e.tick()
		}
	case paneMsg:
		for _, p := range e.panes {
			if p == msg.pane {
				return p.wait()
			}
		}
	case paneExitMsg:
		for name, p := range e.panes {
			if p == msg.pane {
				delete(e.panes, name)
				if e.current == name {
					e.current, e.typing = "", false
				}
			}
		}
		e.tree.refresh()
		e.check()
	case tea.PasteMsg:
		if e.ask != nil && e.ask.input != nil {
			*e.ask.input, _ = e.ask.input.Update(msg)
		} else if e.typing && !e.help && e.preview == nil && e.ask == nil {
			e.panes[e.current].paste(msg.Content)
		}
	case tea.KeyPressMsg:
		return e.key(msg)
	}
	return nil
}

func (e *editor) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	switch {
	case e.ask != nil:
		return e.answer(msg)
	case e.preview != nil:
		switch k {
		case "q", "esc", "f3", "f10", "ctrl+c":
			e.preview = nil
		default:
			e.preview.key(k)
		}
		return nil
	case e.help:
		switch k {
		case "up", "k":
			e.helpTop--
		case "down", "j":
			e.helpTop++
		case "pgup":
			e.helpTop -= 10
		case "pgdown", "space":
			e.helpTop += 10
		default:
			e.help = false
		}
		return nil
	}

	switch k { // these work on both sides
	case "f1":
		e.help, e.helpTop = true, 0
		return nil
	case "f2", "ctrl+t":
		if e.current != "" {
			e.typing = !e.typing
		}
		return nil
	case "f3":
		if e.check(); e.project.Err != nil {
			e.notice = "Fix the errors first to see the preview."
		} else {
			e.preview = newPreview(e.project.Task)
		}
		return nil
	case "f5":
		return e.start()
	case "f10":
		return e.leave()
	}
	if e.typing {
		e.notice = ""
		e.panes[e.current].key(msg.Key())
		return nil
	}
	return e.treeKey(k)
}

func (e *editor) treeKey(k string) tea.Cmd {
	e.notice = ""
	if e.tree.list.key(k) {
		return nil
	}
	sel := e.tree.selected()
	switch k {
	case "enter", "right", "l":
		if sel.dir {
			if sel.path != "" {
				e.tree.closed[sel.path] = k == "enter" && !e.tree.closed[sel.path]
				e.tree.refresh()
			}
			return nil
		}
		return e.open(sel.path)
	case "left", "h":
		if sel.dir && sel.path != "" && !e.tree.closed[sel.path] {
			e.tree.closed[sel.path] = true
			e.tree.refresh()
		} else {
			e.tree.choose(strings.TrimPrefix(path.Dir(sel.path), "."))
		}
	case "n", "N":
		what, dir := "New file", k == "N"
		if dir {
			what = "New folder"
		}
		e.prompt(fmt.Sprintf("%s in %s/", what, path.Join(e.tree.name, e.tree.folder())), "", func(name string) tea.Cmd {
			p, err := e.tree.create(name, dir)
			if err != nil {
				e.notice = err.Error()
				return nil
			}
			if dir || strings.HasSuffix(name, "/") {
				return nil
			}
			return e.open(p)
		})
	case "r":
		if e.changeable(sel) {
			e.prompt("Rename "+sel.path+" to ", path.Base(sel.path), func(name string) tea.Cmd {
				if err := e.tree.rename(sel.path, name); err != nil {
					e.notice = err.Error()
				}
				return nil
			})
		}
	case "d", "delete":
		if e.changeable(sel) {
			what := sel.path
			if sel.dir {
				what += "/ and everything in it"
			}
			e.ask = &question{text: "Delete " + what + "? This cannot be undone.", yes: func(string) tea.Cmd {
				if err := e.tree.remove(sel.path); err != nil {
					e.notice = err.Error()
				}
				return nil
			}}
		}
	case "q", "esc", "ctrl+c":
		return e.leave()
	}
	return nil
}

// changeable reports whether the entry can be renamed or deleted now.
func (e *editor) changeable(sel entry) bool {
	if err := e.tree.fixed(sel.path); err != nil {
		e.notice = err.Error()
		return false
	}
	for name := range e.panes {
		if name == sel.path || strings.HasPrefix(name, sel.path+"/") {
			e.notice = name + " is open. Close it in Vim first with :q"
			return false
		}
	}
	return true
}

func (e *editor) prompt(label, value string, yes func(string) tea.Cmd) {
	in := newInput("", 200)
	in.SetValue(value)
	e.ask = &question{text: label, input: &in, yes: yes}
}

func (e *editor) answer(msg tea.KeyPressMsg) tea.Cmd {
	q, k := e.ask, msg.String()
	if k == "esc" || k == "ctrl+c" {
		e.ask = nil
		return nil
	}
	if q.input == nil {
		e.ask = nil
		if k == "y" || k == "Y" {
			return q.yes("")
		}
		return nil
	}
	if k == "enter" {
		e.ask = nil
		return q.yes(q.input.Value())
	}
	var cmd tea.Cmd
	*q.input, cmd = q.input.Update(msg)
	return cmd
}

// unsaved lists the open files that have, or may have, unsaved changes.
func (e *editor) unsaved() []string {
	var out []string
	for name, p := range e.panes {
		if p.modified.Load() || !p.titled.Load() {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func (e *editor) start() tea.Cmd {
	if files := e.unsaved(); len(files) > 0 {
		e.notice = "Save first with :w in " + strings.Join(files, ", ")
		return nil
	}
	if e.check(); e.project.Err != nil {
		e.notice = "Fix the errors first to run the task."
		return nil
	}
	return startTask(e.store, e.project, &e.notice)
}

func (e *editor) leave() tea.Cmd {
	quit := func(string) tea.Cmd {
		for _, p := range e.panes {
			p.close()
		}
		_ = e.tree.root.Close()
		return pop
	}
	files := e.unsaved()
	if len(files) == 0 {
		return quit("")
	}
	e.ask = &question{text: "Not saved: " + strings.Join(files, ", ") + ". Leave anyway? Vim can recover them later.", yes: quit}
	return nil
}

func (e *editor) view(w, h int) (string, *tea.Cursor) {
	if e.preview != nil {
		return e.preview.view(w, h)
	}
	if e.help {
		s, top := helpView(e.helpTop, w, h)
		e.helpTop = top
		return s, nil
	}
	tw := e.treeWidth()
	pw, ph := e.paneSize()
	head := func(s string, on bool) string {
		if on {
			return base.bold("title", s)
		}
		return base.paint("pending", s)
	}
	files := append([]string{head("Structure", !e.typing)}, e.treeLines(tw, ph)...)
	title, content := "Guide", guide
	var cursor *tea.Cursor
	if p := e.panes[e.current]; p != nil {
		title, content = text.Line(e.current)+"  vim", p.lines()
		if e.typing && e.ask == nil {
			cursor = p.cursor(2, 2)
		}
	}
	vim := append([]string{head(title, e.typing)}, content...)
	body := base.beside(fill(vim, pw, ph+1), fill(files, tw, ph+1))
	return strings.Join(margins(body, []string{e.status(w - 4), e.bottom(w - 4)}, w, h), "\n"), cursor
}

func (e *editor) treeLines(w, h int) []string {
	hints := e.hints(h - 5) // the files need some room too
	room := h - len(hints)
	var lines []string
	from, to := e.tree.list.window(room)
	for i := from; i < to; i++ {
		en := e.tree.entries[i]
		name := text.Line(path.Base(en.path))
		if en.path == "" {
			name = e.tree.name
		}
		if en.dir {
			name += "/"
			if e.tree.closed[en.path] {
				name += " …"
			}
		}
		if p := e.panes[en.path]; p != nil {
			if p.modified.Load() {
				name += " [+]"
			} else {
				name += " *"
			}
		}
		s := strings.Repeat("  ", en.depth) + name
		switch {
		case i == e.tree.list.at && !e.typing:
			s = row(s, true)
		case i == e.tree.list.at:
			s = "  " + base.bold("title", s)
		default:
			s = row(s, false)
		}
		lines = append(lines, s)
	}
	return append(fill(lines, w, room), hints...)
}

// hints are the keys for the files and the basic commands of Vim. When both do
// not fit in h lines, only the ones for the side in use are shown.
func (e *editor) hints(h int) []string {
	files := []string{"",
		base.keys("n", "file", "N", "folder"),
		base.keys("r", "rename", "d", "delete"),
		base.keys("enter", "open"),
	}
	vim := []string{"", base.paint("pending", "Vim")}
	for _, c := range vimBasics {
		vim = append(vim, base.bold("title", fit(c[0], 7))+base.paint("pending", c[1]))
	}
	if len(files)+len(vim) <= h {
		return append(files, vim...)
	}
	if e.typing {
		files = vim
	}
	if len(files) > h {
		return nil
	}
	return files
}

var vimBasics = [][2]string{
	{"i", "start typing"}, {"esc", "stop typing"}, {":w", "save"}, {":q", "close"}, {":wq", "save and close"}, {":q!", "close, do not save"},
	{"u", "undo"}, {"dd", "delete the line"}, {"yy p", "copy, paste a line"}, {"/word", "search"},
}

// status is the line about the task file.
func (e *editor) status(w int) string {
	if e.notice != "" {
		return base.paint("warn", text.Line(e.notice))
	}
	if e.project.Err == nil {
		if name, msg := e.badScript(); name != "" {
			return base.paint("error", "✗ "+text.Line(name)+" "+text.Line(msg))
		}
		ok := task.FileName + " is valid"
		if len(e.scripts) > 0 {
			ok += ", no syntax errors in the scripts"
		}
		return base.paint("done", "✓ ") + base.paint("pending", ok)
	}
	msg := text.Line(e.project.Err.Error())
	if ps, ok := e.project.Err.(task.Problems); ok {
		msg = text.Line(ps[0].String())
		if len(ps) > 1 {
			more := fmt.Sprintf("  (and %d more)", len(ps)-1)
			msg = ansi.Truncate(msg, max(w-len(task.FileName)-len(more)-6, 10), "…") + more
		}
	}
	return base.paint("error", "✗ "+task.FileName+" "+msg)
}

func (e *editor) bottom(w int) string {
	if q := e.ask; q != nil {
		if q.input == nil {
			return base.paint("warn", text.Line(q.text)) + "   " + base.keys("y", "yes", "n", "no")
		}
		q.input.SetWidth(max(w-ansi.StringWidth(q.text)-5, 10))
		return base.bold("title", text.Line(q.text)) + q.input.View()
	}
	side := "go to Vim"
	if e.typing {
		side = "go to files"
	}
	return base.keys("f1", "help", "f2", side, "f3", "preview", "f5", "run", "f10", "exit")
}
