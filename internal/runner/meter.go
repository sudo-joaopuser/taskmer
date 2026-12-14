package runner

import (
	"regexp"
	"strconv"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// meter finds the percentage in the output of a step.
type meter struct {
	re   *regexp.Regexp // nil when the step does not report progress
	emit func(int)
	line []byte
	last int
	at   time.Time
}

func newMeter(expr string, emit func(int)) *meter {
	m := &meter{emit: emit, last: -1}
	if expr != "" {
		m.re = regexp.MustCompile(expr) // checked by task.Parse
	}
	return m
}

// Write implements io.Writer.
func (m *meter) Write(b []byte) (int, error) {
	if m.re == nil {
		return len(b), nil
	}
	for _, c := range b {
		if c != '\n' && c != '\r' {
			if len(m.line) < 4096 {
				m.line = append(m.line, c)
			}
			continue
		}
		m.check()
		m.line = m.line[:0]
	}
	return len(b), nil
}

func (m *meter) check() {
	found := m.re.FindStringSubmatch(ansi.Strip(string(m.line)))
	if found == nil {
		return
	}
	f, err := strconv.ParseFloat(found[1], 64)
	if err != nil || f < 0 || f > 100 {
		return
	}
	pct := int(f)
	if pct == m.last || (pct != 100 && time.Since(m.at) < 100*time.Millisecond) {
		return
	}
	m.last, m.at = pct, time.Now()
	m.emit(pct)
}
