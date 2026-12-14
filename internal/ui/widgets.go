package ui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sudo-joaopuser/taskmer/internal/store"
	"github.com/sudo-joaopuser/taskmer/internal/sysinfo"
	"github.com/sudo-joaopuser/taskmer/internal/task"
	"github.com/sudo-joaopuser/taskmer/internal/text"
)

// widget draws one panel of the layout. There are no boxes: a title, when there
// is one, is the first line.
func (m *monitor) widget(n *task.Node, w, h int) []string {
	title := n.Title
	if title == "" {
		title = map[string]string{"cpu": "CPU", "memory": "Memory", "disk": "Disk", "command": n.Command}[n.Widget]
	}
	var head []string
	if title != "" && h > 1 {
		head = []string{m.theme.paint("pending", ansi.Truncate(m.expand(title), w, "…"))}
		h--
	}
	return append(head, m.panel(n, w, h)...)
}

func (m *monitor) panel(n *task.Node, w, h int) []string {
	switch n.Widget {
	case "steps":
		if h >= tallSteps {
			return m.timeline(w, h)
		}
		return m.stepper(w)
	case "status":
		return m.statusLines(w, h)
	case "progress":
		return []string{m.progressLine(w)}
	case "logs":
		m.logW, m.logH = w, h
		lines := m.logs.visible(w, h)
		if m.live != nil && m.logs.up == 0 && m.logs.left == 0 {
			return strings.Split(m.live.emu.Render(), "\n")
		}
		return lines
	case "system":
		return m.systemLines(w, h)
	case "cpu":
		return m.cpuLines(w, h)
	case "memory":
		u, err := sysinfo.Memory()
		return m.usage(u, err, w)
	case "disk":
		path := n.Path
		if path == "" {
			path = "/"
		}
		u, err := sysinfo.Disk(path)
		return m.usage(u, err, w)
	case "info":
		label := 0
		for _, it := range n.Items {
			label = max(label, ansi.StringWidth(text.Line(it.Label)))
		}
		label = min(label, w/2)
		var lines []string
		for _, it := range n.Items {
			lines = append(lines, m.theme.paint("pending", fit(text.Line(it.Label), label))+"  "+m.theme.paint("text", m.expand(it.Value)))
		}
		return lines
	case "text":
		var lines []string
		for _, l := range strings.Split(n.Text, "\n") {
			for _, part := range wrap(m.expand(l), w) {
				lines = append(lines, m.theme.paint("text", part))
			}
		}
		return lines
	case "command":
		if m.run == nil {
			return []string{m.theme.paint("pending", "its output goes here")}
		}
		if c := m.commands[n]; c != nil {
			return c.lines
		}
	}
	return nil
}

// tallSteps is the height from which the steps are listed one below the other.
const tallSteps = 6

// timeline lists the steps from top to bottom, with the details of the current
// one inside the list.
func (m *monitor) timeline(w, h int) []string {
	t, st := m.theme, m.state
	lines := []string{ends(t.bold("title", text.Line(m.task.Name)), t.paint("pending", duration(st.Elapsed())), w), ""}
	from, to := 0, 0 // where the current step is drawn
	for i, s := range m.task.Steps {
		state := st.Steps[i]
		name := text.Line(s.Name)
		took := ""
		if !state.Start.IsZero() && !state.End.IsZero() {
			took = t.paint("pending", duration(state.End.Sub(state.Start)))
		}
		if i != st.Current || state.Status == store.Pending {
			switch state.Status {
			case store.OK:
				lines = append(lines, ends(t.paint("done", "✓ ")+t.paint("text", name), took, w))
			case store.Stopped, store.Failed:
				lines = append(lines, ends(t.paint("warn", "■ ")+t.paint("text", name), took, w))
			case store.Skipped:
				lines = append(lines, t.paint("pending", "· ")+t["pending"].Strikethrough(true).Render(name))
			default:
				lines = append(lines, t.paint("pending", "○ "+name))
			}
			continue
		}

		from = len(lines)
		say, color := m.explain()
		right := took
		if state.Status == store.Running && state.Pct >= 0 {
			right = t.paint("text", fmt.Sprintf("%d%%", state.Pct))
		}
		mark, markColor := "● ", "active"
		switch {
		case state.Status == store.OK:
			mark, markColor = "✓ ", "done"
		case state.Status == store.Stopped:
			mark, markColor = "■ ", "warn"
		case state.Status != store.Running:
			mark, markColor = "✗ ", "error"
		}
		if st.NeedsUser() {
			mark, markColor = "● ", "warn"
		}
		lines = append(lines, ends(t.paint(markColor, mark)+t.bold("title", name), right, w))
		if say != "" {
			for _, l := range wrap(say, w-2) {
				lines = append(lines, "  "+t.paint(color, l))
			}
		}
		if state.Status == store.Running && st.Control == nil {
			pct := state.Pct
			if st.Waiting != "" || st.Ask != nil {
				pct = max(pct, 0)
			}
			lines = append(lines, "  "+t.track(w-2, pct, markColor, m.now()))
		}
		to = len(lines)
	}
	if len(lines) > h { // keep the current step in view
		skip := min(max(to-h, 0), from)
		lines = lines[skip:]
	}
	return lines
}

// explain says in words what the current step is doing, or what it needs.
func (m *monitor) explain() (say, color string) {
	st := m.state
	step, state := m.task.Steps[st.Current], st.Steps[st.Current]
	switch {
	case st.Control != nil:
		say = text.Line(st.Control.Text)
		if say == "" {
			say = "The terminal is yours."
		}
		return say, "warn"
	case st.Ask != nil:
		return "Waiting for your choice. Press enter to answer.", "warn"
	case st.Waiting == "password" && m.term != nil:
		return "Asking for a password.", "warn"
	case st.Waiting != "" && m.term != nil:
		return "Waiting for an answer.", "warn"
	case st.Waiting == "password":
		return "Asking for a password. Press enter to type it.", "warn"
	case st.Waiting != "":
		return "Waiting for an answer. Press enter to type it.", "warn"
	case st.Picked:
		return "When it ends, the terminal is yours.", "warn"
	case state.Msg != "" && state.Status != store.OK:
		return text.Line(state.Msg), "error"
	}
	return text.Line(step.About), "pending"
}

// look is the color and the sign of a step.
func look(s store.Status) (color, sign string) {
	switch s {
	case store.OK:
		return "done", "✓ "
	case store.Running:
		return "active", ""
	case store.Failed, store.Interrupted, store.Canceled:
		return "error", "✗ "
	case store.Stopped:
		return "warn", "■ "
	}
	return "pending", ""
}

// stepper draws the steps side by side, each one with its name and a line that
// fills up.
func (m *monitor) stepper(w int) []string {
	const space, narrowest = 2, 12
	inside := w
	n := len(m.task.Steps)
	fits := max(min(n, (inside+space)/(narrowest+space)), 1)
	from := max(min(m.state.Current-fits/2, n-fits), 0) // keep the current one in view

	names, lines := "", ""
	each, extra := (inside-space*(fits-1))/fits, (inside-space*(fits-1))%fits
	for k := range fits {
		i := from + k
		st := m.state.Steps[i]
		cw := each
		if k < extra {
			cw++
		}
		color, sign := look(st.Status)
		pct := 0
		switch st.Status {
		case store.OK, store.Failed, store.Canceled, store.Interrupted, store.Stopped:
			pct = 100
		case store.Running:
			pct = st.Pct
			if m.state.NeedsUser() {
				color = "warn"
				pct = max(pct, 0)
			}
		}
		name := sign + text.Line(m.task.Steps[i].Name)
		if k == 0 && from > 0 {
			name = "‹ " + name
		}
		if k == fits-1 && from+fits < n {
			name += " ›"
		}
		right := ""
		if st.Status == store.Running && st.Pct >= 0 {
			right = m.theme.paint(color, fmt.Sprintf("%d%%", st.Pct))
		}
		switch {
		case st.Status == store.Skipped:
			name = m.theme["pending"].Strikethrough(true).Render(ansi.Truncate(name, cw, "…"))
		case st.Status == store.Pending:
			name = m.theme.paint(color, name)
		default:
			name = m.theme.bold(color, name)
		}
		if k > 0 {
			names += strings.Repeat(" ", space)
			lines += strings.Repeat(" ", space)
		}
		names += ends(name, right, cw)
		lines += m.theme.track(cw, pct, color, m.now())
	}
	return []string{names, lines}
}

// statusLines is the current step: its name, what it does and its progress.
func (m *monitor) statusLines(w, h int) []string {
	t, st := m.theme, m.state
	state := st.Steps[st.Current]
	say, sayColor := m.explain()
	color, pct, right := "active", state.Pct, ""
	switch {
	case st.NeedsUser():
		color, pct = "warn", max(pct, 0)
	case state.Status == store.OK:
		color, pct = "done", 100
	case st.Status.Over():
		color, pct = "error", max(pct, 0)
	}
	if pct >= 0 {
		right = fmt.Sprintf("%d%%   ", pct)
	}
	lines := []string{ends(t.bold("title", text.Line(m.stepName())), t.paint("text", right)+t.paint("pending", duration(st.Elapsed())), w)}
	if h > 2 {
		lines = append(lines, t.paint(sayColor, say))
	}
	return append(lines, t.track(w, pct, color, m.now()))
}

// progressLine is the whole task in one line.
func (m *monitor) progressLine(w int) string {
	pct := m.state.Percent(m.task)
	color := "accent"
	switch {
	case m.state.Status == store.OK:
		color = "done"
	case m.state.Status.Over():
		color = "error"
	case m.state.NeedsUser():
		color = "warn"
	}
	name := ansi.Truncate(text.Line(m.stepName()), max(w/3, 1), "…")
	return m.theme.bold(color, name) + " " + m.theme.track(w-ansi.StringWidth(name)-6, pct, color, m.now()) +
		m.theme.paint(color, fmt.Sprintf("%5s", fmt.Sprintf("%d%%", pct)))
}

var blocks = []string{"▁", "▂", "▃", "▄", "▅", "▆", "▇", "█"}

// systemLines is the processor and the memory in a small space. Each core is a
// single character.
func (m *monitor) systemLines(w, h int) []string {
	t := m.theme
	total := 0
	for _, pct := range m.cores {
		total += pct
	}
	value := func(pct int) string {
		color := "text"
		if pct >= 90 {
			color = "warn"
		}
		return t.paint(color, fmt.Sprintf("%4d%%", pct))
	}
	room := max(w-9, 1)
	cores := ""
	for _, pct := range m.cores[:min(len(m.cores), room)] {
		color := "text"
		if pct < 10 {
			color = "pending"
		}
		cores += t.paint(color, blocks[min(pct*len(blocks)/100, len(blocks)-1)])
	}
	lines := []string{t.paint("pending", "cpu ") + fit(cores, room) + value(total/max(len(m.cores), 1))}
	if u, err := sysinfo.Memory(); err == nil {
		lines = append(lines, t.paint("pending", "ram ")+t.track(room, u.Percent(), "text", m.now())+value(u.Percent()))
		if h > 2 {
			lines = append(lines, "    "+t.paint("pending", size(u.Used)+" of "+size(u.Total)))
		}
	}
	return lines
}

// cpuLines shows one core per line, or several when they do not fit.
func (m *monitor) cpuLines(w, h int) []string {
	if len(m.cores) == 0 || h < 1 {
		return nil
	}
	const label = 3 + 5 // "00 " and " 100%"
	cols := min((len(m.cores)+h-1)/h, max(w/(label+4), 1))
	cell := w / cols
	bar := max(min(cell-label-cols/2, 22), 1)
	lines := make([]string, min(h, (len(m.cores)+cols-1)/cols))
	for i, pct := range m.cores {
		if i/len(lines) >= cols {
			break
		}
		color := "text"
		if pct >= 80 {
			color = "warn"
		}
		lines[i%len(lines)] += fit(m.theme.paint("pending", fmt.Sprintf("%02d ", i))+m.theme.track(bar, pct, color, m.now())+
			m.theme.paint("text", fmt.Sprintf(" %3d%%", pct)), cell)
	}
	return lines
}

func (m *monitor) usage(u sysinfo.Usage, err error, w int) []string {
	if err != nil {
		return []string{m.theme.paint("error", err.Error())}
	}
	color := "text"
	if u.Percent() >= 90 {
		color = "error"
	}
	return []string{
		m.theme.track(w-5, u.Percent(), color, m.now()) + m.theme.paint("text", fmt.Sprintf(" %3d%%", u.Percent())),
		m.theme.paint("pending", size(u.Used)+" of "+size(u.Total)),
	}
}

func size(b uint64) string {
	f, units := float64(b), []string{"B", "KB", "MB", "GB", "TB", "PB"}
	i := 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 || f >= 100 {
		return fmt.Sprintf("%.0f %s", f, units[i])
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

// maxLogLines is how many lines a screen keeps. The log file has all of them.
const maxLogLines = 5000

// logView is the scrollable end of the log.
type logView struct {
	lines   []string
	partial string // the line being written
	up      int    // lines scrolled up from the end, 0 follows the output
	left    int    // cells scrolled to the right
	height  int    // as last drawn
	live    bool   // the program is drawing on the screen
	cleaner
}

// cleaner takes out of the output what only makes sense on a screen. Some
// programs use the whole of it, such as menuconfig. Others, such as the build
// of Android, scroll their messages in the upper part and keep redrawing a
// table below.
type cleaner struct {
	full    bool // inside a full-screen program
	bottom  int  // last line of the part that scrolls, 0 when all of it does
	away    bool // writing below that part
	drawing bool // the program moves around the screen
}

func (c *cleaner) clean(s string) string {
	if strings.IndexByte(s, 0x1b) < 0 {
		if c.full || c.away {
			return ""
		}
		return s
	}
	var out strings.Builder
	write := func(s string) {
		if !c.full && !c.away {
			out.WriteString(s)
		}
	}
	back := func(away bool) { // coming back, the line is written again
		if c.away && !away {
			c.away = false
			write("\r")
		}
		c.away = away
	}
	for s != "" {
		i := strings.IndexByte(s, 0x1b)
		if i < 0 {
			write(s)
			break
		}
		write(s[:i])
		seq := text.Escape(s[i:])
		s = s[i+len(seq):]
		if len(seq) < 3 || seq[1] != '[' {
			write(seq)
			continue
		}
		args := seq[2 : len(seq)-1]
		switch seq[len(seq)-1] {
		case 'h', 'l':
			if args == "?1049" || args == "?1047" || args == "?47" {
				c.full = seq[len(seq)-1] == 'h'
			}
		case 'r': // the part of the screen that scrolls
			_, last, _ := strings.Cut(args, ";")
			c.bottom, _ = strconv.Atoi(last)
			c.drawing = c.bottom > 0
			if c.bottom == 0 {
				back(false)
			}
		case 'H', 'f': // go to a line
			first, _, _ := strings.Cut(args, ";")
			line, _ := strconv.Atoi(first)
			back(c.bottom > 0 && line > c.bottom)
			c.drawing = c.drawing || !c.full
		case 'A', 'F': // go up
			c.drawing = c.drawing || !c.full
		default:
			write(seq)
		}
	}
	return out.String()
}

func (l *logView) add(lines []string, partial string) {
	before := l.total()
	for _, s := range lines {
		hidden := l.full
		s = l.clean(s)
		if hidden && s == "" {
			continue
		}
		l.lines = append(l.lines, text.Log(s))
	}
	// The unfinished line is read again next time, so it only lends its state.
	c := l.cleaner
	l.partial = text.Log(c.clean(partial))
	l.live = c.drawing
	if l.up > 0 { // stay on the same text while new output arrives
		l.up = max(l.up+l.total()-before, 1)
	}
	if extra := len(l.lines) - maxLogLines; extra > 1000 {
		l.lines = append([]string(nil), l.lines[extra:]...)
	}
	l.move(0)
}

func (l *logView) total() int {
	if l.partial != "" {
		return len(l.lines) + 1
	}
	return len(l.lines)
}

func (l *logView) move(n int) {
	most := max(l.total()-l.height, 0)
	if l.live { // the log is behind the screen of the program, even if it is short
		most = max(most, 1)
	}
	l.up = min(max(l.up+n, 0), most)
}

func (l *logView) visible(w, h int) []string {
	l.height = h
	l.move(0)
	end := l.total() - l.up
	out := make([]string, 0, max(h, 0))
	for i := max(end-h, 0); i < end; i++ {
		s := l.partial
		if i < len(l.lines) {
			s = l.lines[i]
		}
		if l.left > 0 {
			s = ansi.Cut(s, l.left, l.left+w)
		} else if len(s) > w {
			s = ansi.Truncate(s, w, "")
		}
		out = append(out, s)
	}
	return out
}

// tail is the end of the log in n lines, to start a screen with it.
func (l *logView) tail(n int) []string {
	out := l.lines[max(len(l.lines)-n+1, 0):]
	return append(out[:len(out):len(out)], l.partial)
}

// commandState is the last output of a command widget.
type commandState struct {
	lines   []string
	running bool
	next    time.Time
}
