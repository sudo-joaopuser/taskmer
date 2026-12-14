package ui

import (
	"bytes"
	"io"
	"os"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"charm.land/cvt"

	"github.com/sudo-joaopuser/taskmer/internal/store"
)

// terminal shows a terminal that belongs to the runner, and types in it. The
// screen is rebuilt from what the runner saves, so it also works when coming
// back to a task that was left alone.
type terminal struct {
	session int // 0 for a step, or the number of the terminal session
	step    int
	path    string
	file    *os.File
	pos     int64
	emu     *cvt.SafeEmulator
	ctl     *store.Controls
	w, h    int
	close   func()
	input   chan func()
}

const (
	maxReplay = 256 << 10 // how much past output is enough to rebuild a screen
	maxFeed   = 1 << 20   // how much is read at a time
)

// live separates the answers to old questions from the new ones: programs ask
// the terminal things, and reading old output would answer them again.
var live = []byte("\x00taskmer live\x00")

// openTerminal shows the output from a position on. With seed, the screen starts
// with those lines. Without it, the screen is rebuilt from the older output.
func openTerminal(r *store.Run, session, step int, path string, from int64, seed []string, w, h int) (*terminal, error) {
	ctl, err := r.Controls()
	if err != nil {
		return nil, err
	}
	w, h = max(w, 2), max(h, 2)
	t := &terminal{session: session, step: step, path: path, pos: from, emu: cvt.NewSafeEmulator(w, h), ctl: ctl, w: w, h: h,
		input: make(chan func(), 1024)}
	stop := make(chan struct{})
	t.close = sync.OnceFunc(func() {
		close(stop)
		_ = t.emu.Close()
		ctl.Close()
		if t.file != nil {
			t.file.Close()
		}
	})

	go func() { // what is typed, and the live answers of the terminal
		buf, old := make([]byte, 32<<10), true
		for {
			n, err := t.emu.Read(buf)
			if err != nil {
				return
			}
			if bytes.Equal(buf[:n], live) {
				old = false
			} else if !old {
				_ = ctl.Send(store.Command{Op: store.OpKeys, Data: bytes.Clone(buf[:n])})
			}
		}
	}()
	go func() {
		for {
			select {
			case f := <-t.input:
				f()
			case <-stop:
				return
			}
		}
	}()

	if seed != nil {
		_, _ = t.emu.WriteString(strings.Join(seed, "\r\n"))
	} else {
		if st, err := os.Stat(path); err == nil && st.Size()-t.pos > maxReplay {
			t.pos = st.Size() - maxReplay
		}
		for t.feed() {
		}
	}
	t.emu.SendText(string(live))
	return t, ctl.Send(store.Command{Op: store.OpResize, W: w, H: h})
}

// feed shows new output, and reports whether there was any.
func (t *terminal) feed() bool {
	if t.file == nil {
		f, err := os.Open(t.path)
		if err != nil {
			return false // the runner is about to create it
		}
		t.file = f
	}
	if st, err := t.file.Stat(); err == nil && st.Size()-t.pos > 2*maxFeed {
		t.pos = st.Size() - maxReplay // too much to follow, only the end is seen
	}
	b, _ := io.ReadAll(io.NewSectionReader(t.file, t.pos, maxFeed))
	t.pos += int64(len(b))
	if len(b) > 0 {
		_, _ = t.emu.Write(b)
	}
	return len(b) > 0
}

func (t *terminal) queue(f func()) {
	select {
	case t.input <- f:
	default:
	}
}

func (t *terminal) key(k tea.Key)  { t.queue(func() { t.emu.SendKey(keyEvent(k)) }) }
func (t *terminal) paste(s string) { t.queue(func() { t.emu.Paste(s) }) }

func (t *terminal) resize(w, h int) {
	w, h = max(w, 2), max(h, 2)
	if w == t.w && h == t.h {
		return
	}
	t.w, t.h = w, h
	t.emu.Resize(w, h)
	_ = t.ctl.Send(store.Command{Op: store.OpResize, W: w, H: h})
}
