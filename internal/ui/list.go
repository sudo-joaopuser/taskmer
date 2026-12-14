package ui

// list is a vertical list with a cursor.
type list struct {
	n   int // how many rows
	at  int // the row under the cursor
	top int // the first row on screen
}

func (l *list) set(n int) {
	l.n = n
	l.at = min(l.at, max(n-1, 0))
}

// key moves the cursor and reports whether the key was used.
func (l *list) key(k string) bool {
	switch k {
	case "up", "k", "shift+tab":
		l.at--
	case "down", "j", "tab":
		l.at++
	case "pgup":
		l.at -= 10
	case "pgdown":
		l.at += 10
	case "home":
		l.at = 0
	case "end":
		l.at = l.n - 1
	default:
		return false
	}
	l.at = max(min(l.at, l.n-1), 0)
	return true
}

// window returns the rows to draw in h lines, keeping the cursor in view.
func (l *list) window(h int) (from, to int) {
	h = max(h, 1)
	if l.at < l.top {
		l.top = l.at
	}
	if l.at >= l.top+h {
		l.top = l.at - h + 1
	}
	l.top = max(min(l.top, l.n-h), 0)
	return l.top, min(l.top+h, l.n)
}
