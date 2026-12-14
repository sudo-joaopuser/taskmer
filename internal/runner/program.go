package runner

import (
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

// The terminal size of a step while nobody is typing in it.
const stepCols, stepRows = 200, 50

// program is a command running on a terminal of its own.
type program struct {
	cmd  *exec.Cmd
	ptmx *os.File
	fd   int    // of ptmx: asking for it again is not safe while it is in use
	tty  string // its path, as seen in /proc
	keys chan []byte
	over chan struct{} // closed when the command ended
	err  error         // valid after over
}

func startProgram(cmd *exec.Cmd, cols, rows int) (*program, error) {
	ptmx, tty, err := pty.Open()
	if err != nil {
		return nil, err
	}
	defer tty.Close()
	_ = pty.Setsize(ptmx, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)})
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	// Its own session, so that all its processes can be found when stopping,
	// and the terminal that /dev/tty means, so that sudo and ssh can ask.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		ptmx.Close()
		return nil, err
	}
	p := &program{cmd: cmd, ptmx: ptmx, fd: int(ptmx.Fd()), tty: tty.Name(), keys: make(chan []byte, 256), over: make(chan struct{})}
	go func() {
		p.err = cmd.Wait()
		close(p.over)
	}()
	// Typing has its own goroutine: a program that does not read must not
	// hold back the order to stop it.
	go func() {
		for {
			select {
			case b := <-p.keys:
				_, _ = p.ptmx.Write(b)
			case <-p.over:
				return
			}
		}
	}()
	return p, nil
}

func (p *program) typeKeys(b []byte) {
	select {
	case p.keys <- b:
	default: // it stopped reading long ago
	}
}

func (p *program) resize(cols, rows int) {
	if cols > 0 && rows > 0 && cols < 1000 && rows < 1000 {
		_ = unix.IoctlSetWinsize(p.fd, unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(rows), Col: uint16(cols)})
	}
}

// copyOutput saves what the program shows until done is closed. A process left
// in the background can keep the terminal open, so the end of the program
// decides, not the end of the output. When it goes quiet, idle is called with
// what it is waiting for: "password", "input" or nothing.
func (p *program) copyOutput(w io.Writer, done <-chan struct{}, idle func(string)) {
	const quiet = 600 * time.Millisecond
	buf := make([]byte, 64<<10)
	var deadline time.Time
	last, waiting := time.Now(), ""
	var checked time.Time
	var tail []byte // the end of the output, where a question would be
	report := func(s string) {
		if idle != nil && s != waiting {
			waiting = s
			idle(s)
		}
	}
	for {
		ending := false
		select {
		case <-done:
			ending = true
			if deadline.IsZero() {
				deadline = time.Now().Add(2 * time.Second)
			}
			if time.Now().After(deadline) {
				return
			}
		default:
		}
		fds := []unix.PollFd{{Fd: int32(p.fd), Events: unix.POLLIN}}
		n, err := unix.Poll(fds, 20)
		if err != nil && err != unix.EINTR {
			return
		}
		if n <= 0 {
			if ending {
				return
			}
			if idle != nil && time.Since(last) > quiet {
				report(p.waitingFor(tail))
				last = time.Now()
			}
			continue
		}
		n, err = unix.Read(p.fd, buf)
		if n > 0 {
			_, _ = w.Write(buf[:n])
			tail = append(tail, buf[max(n-256, 0):n]...)
			tail = append([]byte(nil), tail[max(len(tail)-256, 0):]...)
			last = time.Now()
			// Answered, and busy again: do not wait for a pause to say so.
			if waiting != "" && time.Since(checked) > quiet/2 {
				checked = last
				report(p.waitingFor(tail))
			}
			continue
		}
		if err == unix.EINTR || err == unix.EAGAIN {
			continue
		}
		return // every program closed the terminal
	}
}

// secret recognizes the question when the program reads key by key, as the new
// sudo does to draw asterisks.
var secret = regexp.MustCompile(`(?i)(pass(word|phrase|code)|senha|\bpin\b)[^\n]*$`)

// waitingFor tells what the program needs from the keyboard, if anything.
func (p *program) waitingFor(tail []byte) string {
	tio, err := unix.IoctlGetTermios(p.fd, unix.TCGETS)
	if err != nil {
		return ""
	}
	raw, hidden := tio.Lflag&unix.ICANON == 0, tio.Lflag&unix.ECHO == 0
	switch {
	case hidden && (!raw || secret.Match(tail)):
		return "password"
	case raw:
		return "input" // a menu or an editor
	}
	for _, pid := range sessionPIDs(p.cmd.Process.Pid) {
		if p.reading(pid) {
			return "input"
		}
	}
	return ""
}

// reading reports whether a process is stopped reading this terminal.
func (p *program) reading(pid int) bool {
	dir := "/proc/" + strconv.Itoa(pid)
	b, err := os.ReadFile(dir + "/syscall")
	if err != nil {
		return false
	}
	f := strings.Fields(string(b)) // number of the call, then its arguments
	if len(f) < 2 || f[0] != strconv.Itoa(unix.SYS_READ) {
		return false
	}
	fd, err := strconv.ParseUint(strings.TrimPrefix(f[1], "0x"), 16, 31)
	if err != nil {
		return false
	}
	file, err := os.Readlink(dir + "/fd/" + strconv.FormatUint(fd, 10))
	return err == nil && (file == p.tty || file == "/dev/tty")
}
