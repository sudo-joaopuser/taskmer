package ui

import (
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sudo-joaopuser/taskmer/internal/task"
)

// theme holds the colors of a screen. A task can change any of them.
type theme map[string]lipgloss.Style

// The screens are white and gray. Color is kept for what it means: done,
// warning and error.
var defaultColors = map[string]string{
	"accent": "#ffffff", "active": "#ffffff", "title": "#ffffff", "text": "#c0c0c0", "pending": "#767676", "border": "#444444",
	"select": "#303030", "done": "#87d787", "warn": "#ffd75f", "error": "#ff6b6b",
}

func newTheme(colors map[string]string) theme {
	t := theme{}
	for _, key := range task.ColorKeys {
		c, ok := colors[key]
		if !ok {
			c = defaultColors[key]
		}
		if n, ok := task.ColorNames[c]; ok {
			c = n
		}
		t[key] = lipgloss.NewStyle().Foreground(lipgloss.Color(c))
	}
	return t
}

func (t theme) paint(key, s string) string { return t[key].Render(s) }
func (t theme) bold(key, s string) string  { return t[key].Bold(true).Render(s) }

var base = newTheme(nil)

// fit makes s exactly w cells wide.
func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	n := ansi.StringWidth(s)
	if n > w {
		s = ansi.Truncate(s, w, "…")
		n = ansi.StringWidth(s)
	}
	if strings.IndexByte(s, 0x1b) >= 0 {
		s += "\x1b[m"
	}
	return s + strings.Repeat(" ", max(w-n, 0))
}

// ends puts a on the left and b on the right of w cells.
func ends(a, b string, w int) string {
	room := w - ansi.StringWidth(b)
	if room < 2 {
		return fit(a, w)
	}
	return fit(a, room-1) + " " + b
}

// fill makes a block exactly w by h.
func fill(lines []string, w, h int) []string {
	out := make([]string, max(h, 0))
	for i := range out {
		if i < len(lines) {
			out[i] = fit(lines[i], w)
		} else {
			out[i] = strings.Repeat(" ", max(w, 0))
		}
	}
	return out
}

// margins puts a block inside a window, with air around it and the foot lines
// at the bottom. The block is (w - 2*side) by (h - 2 - len(foot)).
func margins(body, foot []string, w, h int) []string {
	const side = 2
	out := make([]string, 0, h)
	out = append(out, "")
	for _, l := range body {
		out = append(out, strings.Repeat(" ", side)+l)
	}
	out = fill(out, w, h-len(foot))
	for _, l := range foot {
		out = append(out, fit(strings.Repeat(" ", side)+l, w))
	}
	return out
}

const divider = 3 // cells taken by the line between two columns

// beside joins two blocks of the same height, with a line between them.
func (t theme) beside(a, b []string) []string {
	line := " " + t.paint("border", "│") + " "
	out := make([]string, len(a))
	for i := range a {
		out[i] = a[i] + line + b[i]
	}
	return out
}

// box is a frame for what goes over the screen.
func (t theme) box(title string, lines []string, w, h int) []string {
	line := func(s string) string { return t.paint("pending", s) }
	title = ansi.Truncate(title, max(w-6, 0), "…")
	out := []string{line("┌─") + " " + t.bold("title", title) + " " + line(strings.Repeat("─", max(w-5-ansi.StringWidth(title), 0))+"┐")}
	for _, l := range fill(lines, w-4, h-2) {
		out = append(out, line("│")+" "+l+" "+line("│"))
	}
	return append(out, line("└"+strings.Repeat("─", max(w-2, 0))+"┘"))
}

// over draws a block on top of another, in the middle.
func over(back, front []string, w int) []string {
	if len(front) == 0 || len(front) > len(back) {
		return back
	}
	fw := ansi.StringWidth(front[0])
	x, y := (w-fw)/2, (len(back)-len(front))/2
	out := append([]string(nil), back...)
	for i, l := range front {
		b := back[y+i]
		out[y+i] = fit(ansi.Cut(b, 0, x), x) + l + fit(ansi.Cut(b, x+fw, w), w-x-fw)
	}
	return out
}

// keys draws the help line: pairs of a key and what it does.
func (t theme) keys(pairs ...string) string {
	var out []string
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, t.bold("title", pairs[i])+" "+t.paint("pending", pairs[i+1]))
	}
	return strings.Join(out, "   ")
}

// track draws a thick line that fills up. A negative percentage means that the
// progress is unknown, and a piece of the line moves instead.
func (t theme) track(w, pct int, color string, now time.Time) string {
	w = max(w, 1)
	on := func(n int) string { return t.paint(color, strings.Repeat("━", n)) }
	off := func(n int) string { return t.paint("border", strings.Repeat("─", n)) }
	if pct >= 0 {
		n := min(pct, 100) * w / 100
		if pct > 0 {
			n = max(n, 1)
		}
		return on(n) + off(w-n)
	}
	piece := max(w/4, 1)
	free := w - piece
	at := 0
	if free > 0 { // go and come back
		at = int(now.UnixMilli()/60) % (2 * free)
		if at > free {
			at = 2*free - at
		}
	}
	return off(at) + on(piece) + off(free-at)
}

// wrap breaks text to a width, keeping its own line breaks.
func wrap(s string, w int) []string {
	return strings.Split(ansi.Wrap(s, max(w, 1), ""), "\n")
}
