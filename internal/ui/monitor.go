package ui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/cvt"

	"github.com/sudo-joaopuser/taskmer/internal/runner"
	"github.com/sudo-joaopuser/taskmer/internal/store"
	"github.com/sudo-joaopuser/taskmer/internal/sysinfo"
	"github.com/sudo-joaopuser/taskmer/internal/task"
	"github.com/sudo-joaopuser/taskmer/internal/text"
)

const (
	logTick  = 100 * time.Millisecond
	typeTick = 20 * time.Millisecond // while the user types
	sysTick  = time.Second
)

// monitor is the screen of a running, finished or previewed task.
type monitor struct {
	run      *store.Run // nil in a preview
	follower *store.Follower
	task     *task.Task
	values   map[string]string
	layout   *task.Node
	theme    theme
	now      func() time.Time

	state    store.State
	logs     logView
	cpu      sysinfo.CPU
	cores    []int
	commands map[*task.Node]*commandState

	w, h     int
	term     *terminal // not nil while the keys go to the task
	live     *terminal // the screen of a step that draws on it, instead of the log
	logW     int       // the size of the log, as last drawn
	logH     int
	side     *pane // a terminal of the user, next to the running task
	sideOn   bool  // it is on the screen
	dialog   *dialog
	sessions map[int]bool // terminal sessions that were already shown
	asked    int          // the session whose end was already talked about
	asking   string       // what the step asked for and was already shown
	question int          // the last question that was already shown
	auto     bool         // the terminal opened by itself, because of that
	autoSide bool         // it took the place of the terminal of the user
	guard    time.Time    // until then, the keys were meant for the other terminal
	alerted  bool
	notice   string
}

type (
	logTickMsg struct{ m *monitor }
	sysTickMsg struct{ m *monitor }
)

func newScreen(t *task.Task, values map[string]string) *monitor {
	m := &monitor{task: t, values: values, layout: t.UI.Layout, theme: newTheme(t.UI.Colors), now: time.Now,
		commands: map[*task.Node]*commandState{}, sessions: map[int]bool{}}
	if m.layout == nil {
		m.layout = task.DefaultLayout()
	}
	m.cpu.Sample()
	m.cores = m.cpu.Sample()
	return m
}

func newMonitor(r *store.Run) *monitor {
	m := newScreen(r.Task, r.Meta.Values)
	m.run, m.follower = r, store.NewFollower(r)
	m.read()
	return m
}

// newPreview shows how the screen will look, with made-up data. Nothing runs.
func newPreview(t *task.Task) *monitor {
	values, _ := t.Values(nil)
	m := newScreen(t, values)
	m.state = store.InitialState(t, values)
	m.state.Status = store.Running
	m.state.Start = time.Now().Add(-(15*time.Minute + 39*time.Second))
	var enabled []int
	for i, s := range m.state.Steps {
		if s.Status != store.Skipped {
			enabled = append(enabled, i)
		}
	}
	for n, i := range enabled {
		if n < len(enabled)/2 {
			m.state.Steps[i].Status = store.OK
		} else {
			m.state.Steps[i].Status, m.state.Steps[i].Pct = store.Running, 45
			m.state.Current = i
			break
		}
	}
	for i := 1; i <= 200; i++ {
		m.logs.add([]string{fmt.Sprintf("sample output line %d", i)}, "")
	}
	return m
}

// grabsKeys implements grabber: in the terminal, Ctrl+C belongs to the program.
func (m *monitor) grabsKeys() bool { return m.term != nil || m.sideOn }

func (m *monitor) init() tea.Cmd {
	if m.run == nil {
		return nil
	}
	m.sync()
	return tea.Batch(m.tickLog(), m.tickSys(), m.runCommands())
}

func (m *monitor) tickLog() tea.Cmd {
	every := logTick
	if m.term != nil {
		every = typeTick
	}
	return tea.Tick(every, func(time.Time) tea.Msg { return logTickMsg{m} })
}

func (m *monitor) tickSys() tea.Cmd {
	return tea.Tick(sysTick, func(time.Time) tea.Msg { return sysTickMsg{m} })
}

// read brings in what happened since the last time. Events come first: the
// runner writes the log before them, so at the end nothing is missed.
func (m *monitor) read() {
	before := m.state.Current
	m.state = m.follower.State()
	if m.state.Current != before { // each step has a terminal of its own
		m.logs.cleaner = cleaner{}
	}
	m.logs.add(m.follower.Log())
}

// stepsCols is the width of the steps on the right.
const stepsCols = 34

// termSize is the room for the terminal on the screen. With enough space, the
// steps stay on the right.
func (m *monitor) termSize() (w, h int) {
	w = m.w - 4
	if w >= 120 {
		w -= stepsCols + divider
	}
	return w, m.h - 5
}

// sync opens and closes the terminal as the task changes. It returns a bell
// the first time the task needs the user.
func (m *monitor) sync() tea.Cmd {
	c := m.state.Control
	if t := m.term; t != nil {
		gone := m.state.Status.Over()
		if t.session > 0 {
			gone = gone || c == nil || !c.Shell || c.Session != t.session
		} else {
			gone = gone || c != nil || m.state.Current != t.step || m.state.Steps[t.step].Status != store.Running
		}
		if gone {
			t.feed()
			m.leaveTerminal()
			m.dialog = nil
		}
	}
	m.syncLive()
	if d := m.dialog; d != nil && d.pick && c == nil && !m.state.Status.Over() && d.step != m.state.Current {
		// Another step is running now, and an old choice could stop it.
		m.dialog = m.pickDialog()
		m.dialog.list.at = d.list.at
	}
	if m.w == 0 { // the size of the window is not known yet
		return nil
	}
	m.syncAsking()
	q := m.state.Ask
	if d := m.dialog; d != nil && d.ask > 0 && (q == nil || q.N != d.ask) {
		m.dialog = nil // answered from another screen
	}
	switch {
	case m.sideOn: // do not take the screen from someone who is typing
	case q != nil && q.N != m.question:
		if m.question = q.N; m.dialog != nil {
			// What was being chosen in the other one is not the answer.
			m.guard = time.Now().Add(guardTime)
		}
		m.dialog = m.askDialog()
	case c != nil && c.Shell && !m.sessions[c.Session]:
		m.dialog = nil
		m.enterShell()
	case c != nil && !c.Shell && m.asked != c.Session:
		m.asked = c.Session
		m.dialog = m.controlDialog()
	case c == nil && m.dialog != nil && m.state.Status.Over():
		m.dialog = nil
	}
	if needs := m.state.NeedsUser(); needs != m.alerted {
		m.alerted = needs
		if needs {
			return tea.Raw("\a")
		}
	}
	return nil
}

// guardTime is how long the keyboard has to rest, when the screen changes while
// the user is typing, before the keys count as an answer.
const guardTime = 700 * time.Millisecond

// syncAsking goes to the terminal of the step whenever it asks for a password
// or an answer, and comes back when it got one.
func (m *monitor) syncAsking() {
	what := m.state.Waiting
	if m.auto && (what == "" || m.term == nil) {
		m.leaveTerminal()
		m.sideOn = m.autoSide && m.side != nil
		m.auto, m.autoSide = false, false
	}
	if what == m.asking {
		return // nothing new, or the user chose to leave it for later
	}
	m.asking = what
	if what == "" || m.term != nil {
		return
	}
	m.dialog = nil
	if m.autoSide = m.sideOn; m.sideOn {
		// What was being typed in the other terminal is not the answer.
		m.sideOn, m.guard = false, time.Now().Add(guardTime)
	}
	m.typeInStep()
	m.auto = m.term != nil
}

// syncLive keeps the screen of a step that draws on it, such as the build of
// Android, in the place of the log. The step is told the size of that place, so
// that it draws for it.
func (m *monitor) syncLive() {
	i := m.state.Current
	want := m.logs.live && m.term == nil && m.logW > 0 && m.state.Status == store.Running &&
		m.state.Control == nil && m.state.Ask == nil && m.state.Steps[i].Status == store.Running
	if t := m.live; t != nil && (!want || t.step != i) {
		m.closeLive()
	}
	if !want {
		return
	}
	if m.live == nil {
		m.live, _ = openTerminal(m.run, 0, i, m.run.LogPath(), m.follower.LogPos(), m.seed(m.logH), m.logW, m.logH)
		return
	}
	m.live.resize(m.logW, m.logH)
	for m.live.feed() {
	}
}

// seed is how a screen of h lines starts for a step that draws on it: with the
// end of the log, leaving the lines that the step will use for itself.
func (m *monitor) seed(h int) []string { return m.logs.tail(h - min(max(h/4, 1), 10)) }

func (m *monitor) closeLive() {
	if m.live == nil {
		return
	}
	_ = m.live.ctl.Send(store.Command{Op: store.OpResize, W: 200, H: 50})
	m.live.close()
	m.live = nil
}

// openSide opens a terminal in the folder of the task, or goes back to the one
// that is open. The task does not notice it.
func (m *monitor) openSide() tea.Cmd {
	if m.side != nil {
		m.sideOn = true
		return nil
	}
	step := m.task.Steps[m.state.Current]
	env := runner.Environment(m.run, step)
	dir, err := runner.Dir(m.run, step, env)
	if err != nil {
		m.notice = err.Error()
		return nil
	}
	cmd := exec.Command("bash", "-i")
	cmd.Dir, cmd.Env = dir, env.List()
	w, h := m.termSize()
	if m.side, err = newPane(cmd, w, h); err != nil {
		m.side, m.notice = nil, err.Error()
		return nil
	}
	m.sideOn, m.notice = true, ""
	return m.side.wait()
}

// leave closes the screen. A terminal that is still open would close too, so
// it asks first.
func (m *monitor) leave() tea.Cmd {
	if m.side == nil {
		m.closeLive()
		return pop
	}
	m.dialog = newDialog("Your terminal is open", "Leaving closes it, with what is running in it. The task is not affected.", []option{
		{"Back to the terminal", "Nothing is closed.", m.openSide},
		{"Leave and close it", "The task goes on by itself.", func() tea.Cmd {
			m.side.close()
			m.closeLive()
			return pop
		}},
	})
	return nil
}

// enterShell shows the terminal session that is open.
func (m *monitor) enterShell() tea.Cmd {
	if c := m.state.Control; c != nil && c.Shell {
		m.sessions[c.Session] = true
		m.enter(c.Session, c.Step, m.run.ShellFile(c.Session), 0, nil)
	}
	return nil
}

// typeInStep sends the keys to the running step.
func (m *monitor) typeInStep() tea.Cmd {
	if i := m.state.Current; m.state.Steps[i].Status == store.Running && m.state.Control == nil && m.state.Ask == nil {
		if _, h := m.termSize(); m.logs.live {
			m.enter(0, i, m.run.LogPath(), m.follower.LogPos(), m.seed(h))
		} else {
			m.enter(0, i, m.run.LogPath(), m.state.Steps[i].Pos, nil)
		}
	}
	return nil
}

func (m *monitor) enter(session, step int, path string, from int64, seed []string) {
	m.leaveTerminal()
	m.closeLive()
	w, h := m.termSize()
	t, err := openTerminal(m.run, session, step, path, from, seed, w, h)
	if t != nil {
		m.term = t
	}
	m.notice = ""
	if err != nil {
		m.notice = err.Error()
	}
}

func (m *monitor) leaveTerminal() {
	if m.term == nil {
		return
	}
	if m.term.session == 0 { // steps go back to a wide terminal
		_ = m.term.ctl.Send(store.Command{Op: store.OpResize, W: 200, H: 50})
	}
	m.term.close()
	m.term = nil
}

func (m *monitor) update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		if m.term != nil {
			m.term.resize(m.termSize())
		}
		if m.side != nil {
			m.side.resize(m.termSize())
		}
	case paneMsg:
		if m.side != nil && msg.pane == m.side {
			return m.side.wait()
		}
	case paneExitMsg:
		if m.side != nil && msg.pane == m.side {
			m.side, m.sideOn = nil, false
		}
	case logTickMsg:
		if msg.m != m {
			return nil
		}
		m.read()
		if m.term != nil {
			m.term.feed()
		}
		bell := m.sync()
		if m.state.Status.Over() {
			return nil
		}
		return tea.Batch(m.tickLog(), bell)
	case sysTickMsg:
		if msg.m != m || m.state.Status.Over() {
			return nil
		}
		m.cores = m.cpu.Sample()
		return tea.Batch(m.tickSys(), m.runCommands())
	case commandMsg:
		if c := m.commands[msg.node]; msg.m == m && c != nil {
			c.lines, c.running = msg.lines, false
			c.next = time.Now().Add(commandInterval(msg.node))
		}
	case tea.PasteMsg:
		switch {
		case m.dialog != nil:
		case m.sideOn:
			m.side.paste(msg.Content)
		case m.term != nil && time.Now().After(m.guard):
			m.term.paste(msg.Content)
		}
	case tea.KeyPressMsg:
		k := msg.String()
		switch {
		case m.dialog != nil && m.dialog.ask > 0 && time.Now().Before(m.guard):
		case m.dialog != nil:
			chosen, over := m.dialog.key(k)
			if over {
				m.dialog = nil
			}
			if chosen != nil {
				return chosen.do()
			}
		case m.sideOn && k == "ctrl+t":
			m.sideOn = false
		case m.sideOn:
			m.side.key(msg.Key())
		case k == "ctrl+t" && m.side != nil && m.term == nil:
			m.sideOn = true
		case m.term == nil:
			return m.key(k)
		case k != "ctrl+t":
			if now := time.Now(); now.After(m.guard) {
				m.term.key(msg.Key())
			} else {
				m.guard = now.Add(guardTime)
			}
		case m.term.session > 0:
			m.dialog = m.controlDialog()
		default:
			m.leaveTerminal()
			m.auto, m.autoSide = false, false
		}
	}
	return nil
}

// key handles the keys of the screen, when they do not go to a terminal.
func (m *monitor) key(k string) tea.Cmd {
	page := max(m.logs.height-1, 1)
	active := m.run != nil && m.state.Status == store.Running
	switch k {
	case "q", "esc", "f3", "f10":
		return m.leave()
	case "t", "T", "ctrl+t":
		if active {
			m.notice = ""
			m.dialog = m.askControl()
		}
	case "enter":
		switch {
		case !active:
		case m.state.Control != nil:
			m.dialog = m.controlDialog()
		case m.state.Ask != nil:
			m.dialog = m.askDialog()
		case m.state.Waiting != "":
			return m.typeInStep()
		}
	case "c", "C":
		if active {
			m.dialog = newDialog("Cancel the task?", "The current step is stopped and the next ones do not run.", []option{
				{"Keep running", "Nothing changes.", func() tea.Cmd { return nil }},
				{"Cancel the task", "Stops everything now.", func() tea.Cmd {
					m.notice = "Canceling..."
					if err := m.run.Cancel(); err != nil {
						m.notice = err.Error()
					}
					return nil
				}},
			})
		}
	case "up", "k":
		m.logs.move(1)
	case "down", "j":
		m.logs.move(-1)
	case "pgup":
		m.logs.move(page)
	case "pgdown", "space":
		m.logs.move(-page)
	case "home", "g":
		m.logs.move(maxLogLines * 2)
	case "end", "G":
		m.logs.move(-maxLogLines * 2)
	case "left":
		m.logs.left = max(m.logs.left-10, 0)
	case "right":
		m.logs.left = min(m.logs.left+10, 1000)
	}
	return nil
}

func (m *monitor) askControl() *dialog {
	if m.state.Control != nil {
		return m.controlDialog()
	}
	if m.state.Ask != nil {
		return m.askDialog()
	}
	return m.pickDialog()
}

func (m *monitor) view(w, h int) (string, *tea.Cursor) {
	var body []string
	var cursor *tea.Cursor
	foot := m.footer()
	if m.sideOn {
		body, cursor = m.sideView(w-4, h-3)
		foot = m.theme.keys("ctrl+t", "back to the task", "exit", "close the terminal")
	} else if m.term != nil {
		body, cursor = m.terminalView(w-4, h-3)
		foot = m.theme.keys("ctrl+t", "back to the task")
		if m.term.session > 0 {
			foot = m.theme.keys("ctrl+t", "finish, or other options")
		}
	} else {
		layout := m.layout
		if w < 64 && len(layout.Columns) > 0 { // too narrow for columns
			layout = &narrow
		}
		body = draw(layout, w-4, h-3, m.widget)
	}
	lines := margins(body, []string{foot}, w, h)
	if m.dialog != nil {
		lines, cursor = over(lines, m.dialog.view(w, h), w), nil
	}
	return strings.Join(lines, "\n"), cursor
}

// narrow is the screen for small windows, such as a phone.
var narrow = task.Node{Rows: []task.Node{
	{Widget: "steps", Height: task.Size{Value: 3}},
	{Widget: "status", Height: task.Size{Value: 4}},
	{Widget: "logs"},
}}

// terminalView is the terminal, with the steps on the right if they fit.
func (m *monitor) terminalView(w, h int) ([]string, *tea.Cursor) {
	t := m.theme
	name := text.Line(m.task.Steps[m.term.step].Name)
	title, say := "Terminal", "Finish what you need and go on."
	if m.term.session == 0 {
		title, say = name, "This is its own terminal: what you type goes to it, and ctrl+c stops it."
		if m.state.Waiting == "password" {
			say = "Type the password and press enter. It is not saved."
		}
		if time.Now().Before(m.guard) {
			say = "You were typing in the other terminal. Stop for a moment, then answer here."
		}
	} else if c := m.state.Control; c != nil && c.Text != "" {
		say = text.Line(c.Text)
	}
	return m.withSteps(t.bold("title", title)+"  "+t.paint("warn", say), m.term.emu, m.term.w, w, h), cursorOf(m.term.emu, 2, 3)
}

// sideView is the terminal of the user, while the task runs.
func (m *monitor) sideView(w, h int) ([]string, *tea.Cursor) {
	t, st := m.theme, m.state
	say := t.paint("pending", text.Line(m.stepName())+" keeps running")
	switch {
	case st.NeedsUser():
		say = t.paint("warn", "The task needs you, ctrl+t goes to it")
	case st.Status.Over():
		say = m.result()
	case st.Steps[st.Current].Pct >= 0:
		say = t.paint("pending", fmt.Sprintf("%s keeps running, %d%%", text.Line(m.stepName()), st.Steps[st.Current].Pct))
	}
	return m.withSteps(t.bold("title", "Your terminal")+"  "+say, m.side.emu, m.side.w, w, h), cursorOf(m.side.emu, 2, 3)
}

// withSteps draws a terminal of tw columns, and the steps on its right when
// there is room for them.
func (m *monitor) withSteps(title string, emu *cvt.SafeEmulator, tw, w, h int) []string {
	lines := fill(append([]string{title, ""}, strings.Split(emu.Render(), "\n")...), tw, h)
	if w > tw {
		lines = m.theme.beside(lines, fill(m.timeline(stepsCols, h), w-tw-divider, h))
	}
	return lines
}

func (m *monitor) footer() string {
	t := m.theme
	if m.run == nil {
		return t.keys("esc", "back") + "   " + t.paint("warn", "Preview with sample data, nothing is running")
	}
	mine := ""
	if m.side != nil {
		mine = t.keys("ctrl+t", "your terminal") + "   "
	}
	if m.state.Status.Over() {
		return mine + t.keys("q", "leave", "↑↓", "scroll") + "   " + m.result()
	}
	keys := t.keys("t", "control", "c", "cancel", "↑↓", "scroll", "q", "leave, keeps running")
	switch {
	case m.state.Control != nil:
		keys = t.keys("enter", "how to go on", "q", "leave, it waits for you")
	case m.state.Ask != nil:
		keys = t.keys("enter", "answer", "c", "cancel", "q", "leave, it waits for you")
	case m.state.Waiting != "":
		keys = t.keys("enter", "answer", "t", "control", "c", "cancel", "q", "leave")
	}
	keys = mine + keys
	if m.logs.up > 0 {
		keys += "   " + t.paint("warn", fmt.Sprintf("%d lines up, end to follow", m.logs.up))
	}
	if m.notice != "" {
		keys += "   " + t.paint("warn", text.Line(m.notice))
	}
	return keys
}

// result says how the run ended.
func (m *monitor) result() string {
	elapsed := " after " + duration(m.state.Elapsed())
	switch m.state.Status {
	case store.OK:
		return m.theme.bold("done", "Done") + elapsed
	case store.Failed:
		st := m.state.Steps[m.state.Current]
		return m.theme.bold("error", "Failed") + elapsed + ": " + text.Line(m.stepName()) + " " + text.Line(st.Msg)
	case store.Canceled:
		return m.theme.bold("warn", "Canceled") + elapsed
	}
	return m.theme.bold("error", "Interrupted") + elapsed + ", maybe the machine restarted"
}

func (m *monitor) stepName() string { return m.task.Steps[m.state.Current].Name }

// expand replaces $NAME in titles and panels. Unknown names stay as written.
func (m *monitor) expand(s string) string {
	return text.Line(os.Expand(s, func(k string) string {
		switch k {
		case "elapsed":
			return duration(m.state.Elapsed())
		case "step":
			return m.stepName()
		case "status":
			return m.state.Label()
		case "percent":
			return fmt.Sprintf("%d%%", m.state.Percent(m.task))
		case "task":
			return m.task.Name
		case "host":
			h, _ := os.Hostname()
			return h
		case "run":
			if m.run != nil {
				return m.run.ID
			}
			return "preview"
		}
		if v, ok := m.values[k]; ok {
			return v
		}
		if v, ok := m.task.Env[k]; ok {
			return v
		}
		return "$" + k
	}))
}

func duration(d time.Duration) string {
	s := int(d.Seconds())
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm %02ds", s/60, s%60)
	}
	return fmt.Sprintf("%dh %02dm %02ds", s/3600, s/60%60, s%60)
}
