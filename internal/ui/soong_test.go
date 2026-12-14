package ui

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sudo-joaopuser/taskmer/internal/store"
)

// soongArg makes the test binary write to the terminal the way soong_ui, the
// build tool of Android, does: it splits the screen, scrolls the messages in
// the upper part and keeps redrawing a table of running actions below. The
// sequence of codes follows build/soong/ui/terminal/smart_status.go.
const soongArg = "__soong"

func soong(total int, pause time.Duration) {
	out := os.Stdout
	w, h, table := 0, 0, 0
	measure := func() {
		ws, err := unix.IoctlGetWinsize(int(out.Fd()), unix.TIOCGWINSZ)
		if err != nil {
			fmt.Println("not a terminal")
			os.Exit(1)
		}
		w, h = int(ws.Col), int(ws.Row)
		table = min(max(h/4, 1), 10, h-1)
	}
	cut := func(s string, n int) string { return s[:min(len(s), max(n, 0))] }
	started := time.Now()
	current := 0
	drawTable := func() {
		top := h - table
		fmt.Fprintf(out, "\x1b[%d;%dr", 1, top)
		for i := range table {
			fmt.Fprintf(out, "\x1b[%d;%dH", top+1+i, 1)
			if i < 4 {
				sec := int(time.Since(started).Seconds())
				took := fmt.Sprintf("   %2d:%02d ", sec/60, sec%60)
				fmt.Fprint(out, took, "\x1b[0m", cut(fmt.Sprintf("//frameworks/base:table-%d clang++ job-%d.cpp", i, current+i), w-len(took)))
			}
			fmt.Fprint(out, "\x1b[K")
		}
		fmt.Fprintf(out, "\x1b[%d;%dH", top, 1)
	}
	measure()
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	for range table {
		fmt.Fprintln(out)
	}
	fmt.Fprint(out, "\x1b[?25l")
	drawTable()

	last := time.Now()
	for current = 1; current <= total; current++ {
		line := fmt.Sprintf("[%3d%% %d/%d 5m3s remaining] //external/module-%d:lib%d clang++ file-%d.cpp", 100*current/total, current, total, current, current, current)
		fmt.Fprint(out, "\r\x1b[1m", cut(line, w), "\x1b[0m\x1b[K")
		if current%10 == 0 { // an action that printed something
			fmt.Fprintf(out, "\nwarning: from action %d\n", current)
		}
		select {
		case <-winch:
			old := h - table
			measure()
			if now := h - table; now < old {
				fmt.Fprintf(out, "\x1b[%dS", min(old-now, table))
			}
			drawTable()
		default:
		}
		if time.Since(last) > 100*time.Millisecond {
			drawTable()
			last = time.Now()
		}
		time.Sleep(pause)
	}
	fmt.Fprintln(out)
	for i := range table {
		fmt.Fprintf(out, "\x1b[%d;1H\x1b[K", h-table+1+i)
	}
	fmt.Fprintf(out, "\x1b[r\x1b[%d;1H\x1b[?25h", h-table)
	fmt.Fprintln(out, "\x1b[32m#### build completed successfully ####\x1b[0m")
}

func TestAndroidBuildLooksLikeInATerminal(t *testing.T) {
	d := newDrive(t, `{"name":"Build","progress":"\\[\\s*(\\d+)%","run":"echo PLATFORM; `+os.Args[0]+` `+soongArg+`"},{"name":"End","run":"echo plain"}`)
	d.until("the screen of the build", func() bool { d.screen(); return d.m.live != nil })
	d.sees("//frameworks/base:table-3")
	d.sees("from action 60")
	d.until("the current action, right above the table", func() bool {
		lines := strings.Split(d.screen(), "\n")
		for i, l := range lines {
			if strings.Contains(l, "table-0") {
				return strings.Contains(lines[i-1], "remaining]")
			}
		}
		return false
	})
	if strings.Contains(d.screen(), "\x1b") || d.m.state.Steps[0].Pct < 5 {
		t.Errorf("%d%%\n%s", d.m.state.Steps[0].Pct, d.screen())
	}

	// What already passed is a list of messages, without pieces of the table.
	d.m.key("home")
	d.sees("PLATFORM")
	if out := d.screen(); strings.Contains(out, "table-") {
		t.Errorf("%s", out)
	}
	d.m.key("end")

	// Its own terminal is the same thing, with all the room.
	press(d.m, "t", "enter")
	if d.m.term == nil || d.m.live != nil {
		t.Fatal("did not enter the terminal of the step")
	}
	d.sees("//frameworks/base:table-3")
	press(d.m, "ctrl+t")
	d.until("the screen again", func() bool { d.screen(); return d.m.live != nil })
	d.until("the end", func() bool { return d.m.state.Status == store.OK })
	out := d.screen()
	if d.m.live != nil || !strings.Contains(out, "build completed successfully") || !strings.Contains(out, "plain") || strings.Contains(out, "table-") {
		t.Errorf("%s", out)
	}
	for _, l := range d.m.logs.lines {
		if strings.Contains(l, "table-") {
			t.Fatalf("a piece of the table is in the log: %q", l)
		}
	}
}

func TestCleaner(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                              "plain",
		"\x1b[31mred\x1b[m":                  "\x1b[31mred\x1b[m",
		"a\x1b[1;5r\x1b[6;1Htable\x1b[5;1Hb": "a\rb",
		"a\x1b[1;5r\x1b[6;1Htable\x1b[r\x1b[4;1Hb": "a\rb",
		"a\x1b[0;5rb\x1b[5;1Hc":                    "abc", // the way apt does it
		"x\x1b[?1049hmenu\x1b[?1049ly":             "xy",
		"\x1b[H\x1b[2Jcleared":                     "\x1b[2Jcleared",
	} {
		var c cleaner
		if got := c.clean(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
