package ui

import "github.com/sudo-joaopuser/taskmer/internal/task"

const (
	minRows = 2  // the shortest panel worth showing
	minCols = 12 // the narrowest one
)

// split divides total among sizes. Fixed sizes and percentages come first and
// the others share the rest. When not everything fits, the last ones get 0.
func split(total int, sizes []task.Size, smallest int) []int {
	out := make([]int, len(sizes))
	want := make([]int, len(sizes))
	least := make([]int, len(sizes))
	n, need := 0, 0
	for i, s := range sizes {
		switch {
		case s.Percent:
			want[i] = total * s.Value / 100
		case s.Value > 0:
			want[i] = s.Value
		}
		least[i] = smallest
		if s.Value > 0 && !s.Percent {
			least[i] = min(smallest, s.Value)
		}
		if need+least[i] > total {
			break
		}
		need += least[i]
		n++
	}
	if n == 0 {
		if len(out) > 0 {
			out[0] = total
		}
		return out
	}

	used, flexible := 0, 0
	for i := range n {
		out[i] = least[i]
		if sizes[i].Value == 0 {
			flexible++
		}
		used += least[i]
	}
	for i := range n { // grow the sized ones up to what they asked for
		if grow := min(want[i]-out[i], total-used); grow > 0 {
			out[i] += grow
			used += grow
		}
	}
	rest := total - used
	if flexible == 0 { // nobody asked for the rest, so the last one takes it
		out[n-1] += rest
		return out
	}
	// Level the flexible ones: they all started at the same minimum.
	for i, left := 0, flexible; i < n; i++ {
		if sizes[i].Value == 0 {
			share := rest / left
			out[i] += share
			rest -= share
			left--
		}
	}
	return out
}

// draw renders a layout into exactly h lines of w cells.
func draw(n *task.Node, w, h int, widget func(n *task.Node, w, h int) []string) []string {
	switch {
	case len(n.Rows) > 0:
		sizes := make([]task.Size, len(n.Rows))
		for i, r := range n.Rows {
			sizes[i] = r.Height
		}
		var out []string
		for i, rh := range split(h, sizes, minRows) {
			if rh > 0 {
				out = append(out, draw(&n.Rows[i], w, rh, widget)...)
			}
		}
		return fill(out, w, h)
	case len(n.Columns) > 0:
		sizes := make([]task.Size, len(n.Columns))
		for i, c := range n.Columns {
			sizes[i] = c.Width
		}
		// The columns are separated by a line. When one does not fit, neither
		// does its line.
		shown := len(sizes)
		for shown > 1 && shown*minCols+(shown-1)*divider > w {
			shown--
		}
		var out []string
		for i, cw := range split(w-(shown-1)*divider, sizes[:shown], minCols) {
			if cw == 0 {
				continue
			}
			block := draw(&n.Columns[i], cw, h, widget)
			if out == nil {
				out = block
			} else {
				out = base.beside(out, block)
			}
		}
		return fill(out, w, h)
	}
	return fill(widget(n, w, h), w, h)
}
