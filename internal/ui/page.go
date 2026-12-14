package ui

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
)

// frame is the shape of the menu screens: a title, the list, its description
// in the corner, and the keys. There are no boxes.
type frame struct {
	w, h int
	main int // width of the list
	side int // width of the description, 0 when it does not fit
	rows int // the most lines that fit
	tall bool
}

// newFrame measures the screen. A tall frame is for long texts: it uses the
// whole window and has no description.
func newFrame(w, h int, tall bool) frame {
	f := frame{w: w, h: h, main: min(w-4, 104), rows: h - 7, tall: tall}
	if !tall && f.main >= 80 {
		f.side = f.main/2 - divider
		f.main -= f.side + divider
	}
	return f
}

// page is what a frame shows.
type page struct {
	title  string
	lines  []string
	side   []string
	notice string // already painted
	keys   string
}

func (f frame) draw(p page) string {
	rows := f.rows
	if !f.tall { // the keys stay near the list, but do not jump around
		rows = min(max(len(p.lines), len(p.side), 12), f.rows)
	}
	body := fill(p.lines, f.main, rows)
	if f.side > 0 {
		body = base.beside(body, fill(p.side, f.side, rows))
	}
	title := base.bold("title", "Taskmer")
	if p.title != "" {
		title += base.paint("pending", "  ›  ") + base.paint("text", p.title)
	}
	out := append([]string{title, ""}, body...)
	out = append(out, "", p.notice, p.keys)
	// The whole block goes in the middle of the window.
	width := f.main
	if f.side > 0 {
		width += divider + f.side
	}
	left := strings.Repeat(" ", max((f.w-width)/2, 0))
	lines := make([]string, max((f.h-len(out))/2, 1), f.h)
	for _, l := range out {
		lines = append(lines, left+l)
	}
	return strings.Join(fill(lines, f.w, f.h), "\n")
}

// row draws a list row. The one under the cursor has a mark and is brighter.
func row(s string, selected bool) string {
	if selected {
		return base.bold("title", "▌ "+s)
	}
	return "  " + base.paint("text", s)
}

// command shows how to do the same from the shell.
func command(s string, w int) []string {
	out := []string{""}
	for i, l := range wrap(s, w-2) {
		mark := "$ "
		if i > 0 {
			mark = "  "
		}
		out = append(out, base.paint("pending", mark+l))
	}
	return out
}

// about is a title and a text for the corner.
func about(title, s string, w int) []string {
	out := []string{base.bold("title", title), ""}
	for _, l := range wrap(s, w) {
		out = append(out, base.paint("text", l))
	}
	return out
}

func newInput(placeholder string, limit int) textinput.Model {
	in := textinput.New()
	in.Prompt = ""
	in.Placeholder = placeholder
	in.CharLimit = limit
	in.SetWidth(60)
	in.Focus()
	return in
}
