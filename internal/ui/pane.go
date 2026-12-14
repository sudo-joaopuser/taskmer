package ui

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/creack/pty"
)

// errNoVim is returned when no Vim-like editor is installed.
var errNoVim = errors.New("Vim not found. Install it with: sudo apt install vim")

// titlePrefix marks the window title Vim reports, which is how the pane learns
// whether the buffer has unsaved changes.
const titlePrefix = "taskmer:"

// pane runs a program, Vim or a shell, on a pseudo-terminal of this screen and
// keeps what it shows in memory.
type pane struct {
	path string // the file open in Vim

	emu   *cvt.SafeEmulator
	ptmx  *os.File
	cmd   *exec.Cmd
	input chan func()

	updates  chan struct{} // signalled when the screen changed
	done     chan struct{} // closed when the program exited
	modified atomic.Bool
	titled   atomic.Bool // Vim reports whether there are unsaved changes
	w, h     int
}

// paneMsg reports that a pane has something new to draw.
type paneMsg struct{ pane *pane }

// paneExitMsg reports that the program of a pane has exited.
type paneExitMsg struct{ pane *pane }

func findVim() (string, error) {
	for _, name := range []string{"vim", "nvim", "vi"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errNoVim
}

func newVimPane(path string, w, h int) (*pane, error) {
	bin, err := findVim()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(bin, "-c", "set title titlestring="+titlePrefix+"%m", "--", path)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	p, err := newPane(cmd, w, h)
	if err == nil {
		p.path = path
	}
	return p, err
}

func newPane(cmd *exec.Cmd, w, h int) (*pane, error) {
	w, h = max(w, 2), max(h, 2)
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: uint16(h), Cols: uint16(w)})
	if err != nil {
		return nil, err
	}

	p := &pane{
		emu:     cvt.NewSafeEmulator(w, h),
		ptmx:    ptmx,
		cmd:     cmd,
		input:   make(chan func(), 4096),
		updates: make(chan struct{}, 1),
		done:    make(chan struct{}),
		w:       w,
		h:       h,
	}
	p.emu.SetCallbacks(cvt.Callbacks{Title: func(s string) {
		if rest, ok := strings.CutPrefix(s, titlePrefix); ok {
			p.modified.Store(strings.Contains(rest, "+"))
			p.titled.Store(true)
		}
	}})

	go p.readScreen()
	go func() { _, _ = io.Copy(p.ptmx, p.emu) }()
	go p.sendInput()
	return p, nil
}

func (p *pane) readScreen() {
	buf := make([]byte, 32*1024)
	for {
		n, err := p.ptmx.Read(buf)
		if n > 0 {
			_, _ = p.emu.Write(buf[:n])
			select {
			case p.updates <- struct{}{}:
			default:
			}
		}
		if err != nil {
			break
		}
	}
	_ = p.cmd.Wait()
	close(p.done)
	_ = p.emu.Close()
	_ = p.ptmx.Close()
}

// sendInput delivers input in order from its own goroutine, because writing to
// the emulator blocks until the program reads, and that must never freeze the UI.
func (p *pane) sendInput() {
	for {
		select {
		case f := <-p.input:
			f()
		case <-p.done:
			return
		}
	}
}

func (p *pane) queue(f func()) {
	select {
	case p.input <- f:
	case <-p.done:
	}
}

func (p *pane) key(k tea.Key) {
	p.queue(func() { p.emu.SendKey(keyEvent(k)) })
}

func keyEvent(k tea.Key) uv.KeyPressEvent {
	return uv.KeyPressEvent{Text: k.Text, Mod: k.Mod, Code: k.Code, ShiftedCode: k.ShiftedCode, BaseCode: k.BaseCode}
}

func (p *pane) paste(s string) { p.queue(func() { p.emu.Paste(s) }) }

func (p *pane) resize(w, h int) {
	w, h = max(w, 2), max(h, 2)
	if p.exited() || (w == p.w && h == p.h) {
		return
	}
	p.w, p.h = w, h
	p.emu.Resize(w, h)
	_ = pty.Setsize(p.ptmx, &pty.Winsize{Rows: uint16(h), Cols: uint16(w)})
}

func (p *pane) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// wait returns a command that fires on the next screen change or on exit.
func (p *pane) wait() tea.Cmd {
	return func() tea.Msg {
		select {
		case <-p.updates:
			time.Sleep(8 * time.Millisecond) // join bursts into one redraw
			return paneMsg{p}
		case <-p.done:
			return paneExitMsg{p}
		}
	}
}

func (p *pane) lines() []string { return strings.Split(p.emu.Render(), "\n") }

// cursor returns where Vim's cursor is, offset to the pane position.
func (p *pane) cursor(x, y int) *tea.Cursor { return cursorOf(p.emu, x, y) }

func cursorOf(emu *cvt.SafeEmulator, x, y int) *tea.Cursor {
	if emu.CursorHidden() {
		return nil
	}
	pos := emu.CursorPosition()
	c := tea.NewCursor(x+pos.X, y+pos.Y)
	style, blink := emu.CursorStyle()
	c.Blink = blink
	switch style {
	case cvt.CursorBar:
		c.Shape = tea.CursorBar
	case cvt.CursorUnderline:
		c.Shape = tea.CursorUnderline
	default:
		c.Shape = tea.CursorBlock
	}
	return c
}

// close ends the program. On a hangup Vim keeps its swap file before leaving, so an
// unsaved buffer can still be recovered.
func (p *pane) close() {
	if p.exited() {
		return
	}
	_ = p.cmd.Process.Signal(syscall.SIGHUP)
	select {
	case <-p.done:
	case <-time.After(time.Second):
		_ = p.cmd.Process.Kill()
	}
}
