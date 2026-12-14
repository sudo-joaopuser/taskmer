package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"charm.land/cvt"
	"github.com/creack/pty"
)

const (
	cols = 96
	rows = 26
	fps  = 30
)

// recorder runs a program in a terminal, types in it and takes note of every
// change on the screen.
type recorder struct {
	emu  *cvt.SafeEmulator
	ptmx *os.File
	cmd  *exec.Cmd

	mu    sync.Mutex
	now   time.Duration // time in the video
	last  time.Time
	speed float64

	lines    [rows][]change
	cursor   []change
	captions []change
	keys     []change
	stop     chan struct{}
	stopped  sync.WaitGroup
}

// change is something that looks different from a moment on.
type change struct {
	at   time.Duration
	what string
}

func record(dir string, env []string, script func(*recorder)) (*recorder, error) {
	r := &recorder{emu: cvt.NewSafeEmulator(cols, rows), last: time.Now(), speed: 1, stop: make(chan struct{})}
	r.cmd = exec.Command("bash", "--rcfile", dir+"/.bashrc", "-i")
	r.cmd.Dir, r.cmd.Env = dir, env
	var err error
	if r.ptmx, err = pty.StartWithSize(r.cmd, &pty.Winsize{Rows: rows, Cols: cols}); err != nil {
		return nil, err
	}
	go func() { _, _ = io.Copy(r.ptmx, r.emu) }() // what the terminal answers
	go func() { _, _ = io.Copy(r.emu, r.ptmx) }()
	time.Sleep(500 * time.Millisecond) // the prompt

	r.last = time.Now()
	r.stopped.Add(1)
	go func() {
		defer r.stopped.Done()
		tick := time.NewTicker(time.Second / fps)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				r.look()
			case <-r.stop:
				return
			}
		}
	}()
	script(r)
	close(r.stop)
	r.stopped.Wait()
	_ = r.ptmx.Close()
	_ = r.cmd.Process.Kill()
	_ = r.cmd.Wait()
	return r, nil
}

// clock is the time in the video. Parts recorded with speed go faster.
func (r *recorder) clock() time.Duration {
	t := time.Now()
	r.now += time.Duration(float64(t.Sub(r.last)) * r.speed)
	r.last = t
	return r.now
}

func (r *recorder) look() {
	r.mu.Lock()
	defer r.mu.Unlock()
	at := r.clock()
	for y := range rows {
		r.lines[y] = note(r.lines[y], at, drawLine(r.emu, y))
	}
	pos := ""
	if !r.emu.CursorHidden() {
		p := r.emu.CursorPosition()
		pos = fmt.Sprintf("%d %d", p.X, p.Y)
	}
	r.cursor = note(r.cursor, at, pos)
}

func note(list []change, at time.Duration, what string) []change {
	if n := len(list); n > 0 && list[n-1].what == what {
		return list
	}
	return append(list, change{at, what})
}

func (r *recorder) mark(list *[]change, what string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	*list = append(*list, change{r.clock(), what})
}

// say changes the caption.
func (r *recorder) say(s string) { r.mark(&r.captions, s) }

// faster makes the video go faster than real life, or 1 for normal.
func (r *recorder) faster(speed float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clock()
	r.speed = speed
}

func (r *recorder) wait(seconds float64) {
	time.Sleep(time.Duration(seconds * float64(time.Second)))
}

var codes = map[string]string{
	"enter": "\r", "esc": "\x1b", "up": "\x1b[A", "down": "\x1b[B", "end": "\x1b[F", "space": " ",
	"ctrl+t": "\x14", "f3": "\x1bOR", "f5": "\x1b[15~",
}

// press types a key and shows it.
func (r *recorder) press(keys ...string) {
	for _, k := range keys {
		code, ok := codes[k]
		if !ok {
			code = k
		}
		r.mark(&r.keys, k)
		_, _ = r.ptmx.WriteString(code)
		r.wait(0.35)
	}
}

// write types a text, with a pause between letters.
func (r *recorder) write(s string, pause time.Duration) {
	for _, c := range s {
		_, _ = r.ptmx.WriteString(string(c))
		time.Sleep(pause)
	}
}

// vim types a command of Vim, which needs no announcement.
func (r *recorder) vim(s string) {
	_, _ = r.ptmx.WriteString("\x1b")
	r.wait(0.25)
	r.write(s, 70*time.Millisecond)
}

// mustNotShow stops everything if the screen tells too much about this computer.
func (r *recorder) mustNotShow(words ...string) {
	for _, w := range words {
		if strings.Contains(r.emu.String(), w) {
			fmt.Fprintf(os.Stderr, "the screen shows %q:\n%s\n", w, r.emu.String())
			_ = r.cmd.Process.Kill()
			cleanup()
			os.Exit(1)
		}
	}
}

// until waits for a text on the screen.
func (r *recorder) until(text string, seconds int) {
	for end := time.Now().Add(time.Duration(seconds) * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if strings.Contains(r.emu.String(), text) {
			return
		}
	}
	fmt.Fprintf(os.Stderr, "%q did not show up:\n%s\n", text, r.emu.String())
	_ = r.cmd.Process.Kill()
	cleanup()
	os.Exit(1)
}
