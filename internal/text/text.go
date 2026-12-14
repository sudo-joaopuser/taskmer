// Package text makes untrusted text safe to show in a terminal.
package text

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Visible replaces everything that could hide or disguise text (control
// characters, escape sequences, invisible and direction marks) with a readable
// code. Newlines are kept.
func Visible(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && n == 1:
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case r == '\n':
			b.WriteRune(r)
		case r == '\t':
			b.WriteString("    ")
		case r < 0x80 && unicode.IsControl(r):
			fmt.Fprintf(&b, `\x%02x`, r)
		case r == ' ' || unicode.IsPrint(r):
			b.WriteRune(r)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
		i += n
	}
	return b.String()
}

// Line is Visible for a single line.
func Line(s string) string { return strings.ReplaceAll(Visible(s), "\n", " ") }

// Log cleans one line of program output: colors stay, anything else that would
// move the cursor or change the terminal goes away. A carriage return starts
// the line over, as it does in a terminal.
func Log(s string) string {
	s = strings.TrimRight(s, "\r")
	if i := strings.LastIndexByte(s, '\r'); i >= 0 {
		s = s[i+1:]
	}
	plain := true
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] >= 0x7f {
			plain = false
			break
		}
	}
	if plain {
		return s
	}

	var b strings.Builder
	col, colored := 0, false
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			seq := Escape(s[i:])
			if isSGR(seq) {
				b.WriteString(seq)
				colored = true
			}
			i += len(seq)
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		i += n
		switch {
		case r == '\t':
			pad := 8 - col%8
			b.WriteString(strings.Repeat(" ", pad))
			col += pad
		case r == utf8.RuneError && n == 1:
			b.WriteRune('\uFFFD')
			col++
		case unicode.IsPrint(r) || r == '\u200d' || r == '\ufe0f': // joiners used by emoji
			b.WriteRune(r)
			col++
		}
	}
	if colored {
		b.WriteString("\x1b[m")
	}
	return b.String()
}

// Escape returns the escape sequence at the start of s.
func Escape(s string) string {
	if len(s) < 2 {
		return s
	}
	switch s[1] {
	case '[': // CSI: parameters, then a final byte
		for i := 2; i < len(s); i++ {
			if s[i] >= 0x40 && s[i] <= 0x7e {
				return s[:i+1]
			}
			if s[i] < 0x20 || s[i] > 0x7e {
				return s[:i]
			}
		}
		return s
	case ']', 'P', 'X', '^', '_': // strings ended by BEL or ESC \
		for i := 2; i < len(s); i++ {
			if s[i] == 0x07 {
				return s[:i+1]
			}
			if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
				return s[:i+2]
			}
		}
		return s
	}
	// Short sequences: intermediate bytes, then a final byte.
	i := 1
	for i < len(s)-1 && s[i] >= 0x20 && s[i] <= 0x2f {
		i++
	}
	if s[i] >= 0x80 {
		return s[:i]
	}
	return s[:i+1]
}

func isSGR(seq string) bool {
	if len(seq) < 3 || seq[1] != '[' || seq[len(seq)-1] != 'm' {
		return false
	}
	for _, c := range seq[2 : len(seq)-1] {
		if (c < '0' || c > '9') && c != ';' && c != ':' {
			return false
		}
	}
	return true
}
