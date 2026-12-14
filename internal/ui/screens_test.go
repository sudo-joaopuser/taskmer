package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sudo-joaopuser/taskmer/internal/importer"
	"github.com/sudo-joaopuser/taskmer/internal/runner"
	"github.com/sudo-joaopuser/taskmer/internal/store"
	"github.com/sudo-joaopuser/taskmer/internal/task"
)

// The test binary doubles as the background process, like the real program.
func TestMain(m *testing.M) {
	if len(os.Args) == 3 && os.Args[1] == runner.Command {
		os.Exit(runner.Main(os.Args[2]))
	}
	if len(os.Args) == 2 && os.Args[1] == soongArg {
		soong(300, 20*time.Millisecond)
		return
	}
	os.Exit(m.Run())
}

func press(s screen, keys ...string) tea.Cmd {
	named := map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "down": tea.KeyDown, "up": tea.KeyUp, "space": tea.KeySpace}
	var cmd tea.Cmd
	for _, k := range keys {
		msg := tea.KeyPressMsg{Text: k}
		if r, ok := named[k]; ok {
			msg = tea.KeyPressMsg{Code: r}
		} else if k == "ctrl+t" {
			msg = tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}
		} else {
			msg.Code = []rune(k)[0]
		}
		cmd = s.update(msg)
	}
	return cmd
}

func TestEveryScreenFillsAnyWindow(t *testing.T) {
	s, err := store.OpenAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Create("demo", task.Builtin("android-build"))
	if err != nil {
		t.Fatal(err)
	}
	review := newImport(s)
	one := importer.Found{Name: "a.json", Src: task.Builtin("android-build"), Task: p.Task}
	review.fetched(&importer.Result{Tasks: []importer.Found{one}}, nil)
	several := newImport(s)
	several.fetched(&importer.Result{Tasks: []importer.Found{one, {Name: "broken", Err: errNoVim}}}, nil)
	start, templates := newCreate(s), newCreate(s)
	start.name.SetValue("new task")
	start.named()
	templates.name.SetValue("other")
	templates.named()
	templates.choose()
	dialogs := newPreview(p.Task)
	dialogs.dialog = dialogs.pickDialog()
	paused := newPreview(p.Task)
	paused.state.Control = &store.Control{Step: 0, Text: "Do it"}
	paused.dialog = paused.controlDialog()

	for name, sc := range map[string]screen{
		"menu": &menu{store: s, list: list{n: len(menuItems)}}, "picker": newPicker(s), "form": newForm(s, p), "url": newImport(s),
		"review": review, "several": several, "name": newCreate(s), "start": start, "templates": templates, "help": &helpScreen{}, "pick": dialogs, "paused": paused,
	} {
		for w := minW; w < 200; w += 9 {
			for h := minH; h < 60; h += 4 {
				content, _ := sc.view(w, h)
				if lines := strings.Split(content, "\n"); len(lines) != h {
					t.Fatalf("%s %dx%d: %d lines", name, w, h, len(lines))
				}
				checkSize(t, content, w, h)
			}
		}
	}
}

// drive runs the monitor of a real run, as the program loop would.
type drive struct {
	t *testing.T
	m *monitor
}

func newDrive(t *testing.T, steps string) drive {
	t.Helper()
	s, err := store.OpenAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Create("demo", []byte(`{"version":1,"name":"x","steps":[`+steps+`]}`))
	if err != nil {
		t.Fatal(err)
	}
	m, err := launch(s, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		m.leaveTerminal()
		_ = m.run.Cancel()
		for i := 0; i < 300 && m.run.Alive(); i++ {
			time.Sleep(20 * time.Millisecond)
		}
	})
	m.update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.init()
	return drive{t, m}
}

func (d drive) screen() string {
	s, _ := d.m.view(100, 30)
	checkSize(d.t, s, 100, 30)
	return ansi.Strip(s)
}

func (d drive) until(what string, ok func() bool) {
	d.t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		d.m.update(logTickMsg{d.m})
		if ok() {
			return
		}
	}
	d.t.Fatalf("timeout waiting for %s\n%s", what, d.screen())
}

func (d drive) sees(s string) {
	d.t.Helper()
	d.until(s, func() bool { return strings.Contains(d.screen(), s) })
}

func (d drive) types(s string) {
	d.t.Helper()
	for _, r := range s {
		d.m.update(tea.KeyPressMsg{Text: string(r), Code: r})
	}
	press(d.m, "enter")
}

func TestAnswerAPassword(t *testing.T) {
	d := newDrive(t, `{"name":"Login","run":"read -rsp 'Password: ' p; echo; echo \"got ${#p}\"; sleep 0.5"},{"name":"End","run":"echo fin"}`)
	d.sees("Type the password") // it goes there by itself
	// Leaving it for later is possible, and then Enter goes back.
	press(d.m, "ctrl+t")
	d.sees("Asking for a password")
	for range 30 {
		d.m.update(logTickMsg{d.m})
		time.Sleep(10 * time.Millisecond)
	}
	if d.m.term != nil {
		t.Error("it insisted")
	}
	press(d.m, "enter")
	d.sees("Type the password")
	d.types("hunter2")
	d.until("the end", func() bool { return d.m.state.Status == store.OK })
	if out := d.screen(); d.m.term != nil || !strings.Contains(out, "got 7") || strings.Contains(out, "hunter2") {
		t.Errorf("%s", out)
	}
}

func TestTerminalAfterAStep(t *testing.T) {
	d := newDrive(t, `{"name":"Sync","run":"echo synced","control":"Apply your patches"},{"name":"Build","run":"cat patch.txt"}`)
	d.until("the terminal", func() bool { return d.m.term != nil })
	d.sees("Apply your patches")
	d.types("echo made-$((40+2)) > patch.txt; tput cup 3 5; echo done-$((1+1))")
	d.sees("done-2") // the result, not what was typed
	press(d.m, "q")  // goes to the terminal, not to the screen
	d.sees("q")
	press(d.m, "ctrl+t")
	if out := d.screen(); !strings.Contains(out, "Continue with Build") || !strings.Contains(out, "Run Sync again") || !strings.Contains(out, "Back to the terminal") {
		t.Fatalf("%s", out)
	}
	press(d.m, "enter")
	d.until("the end", func() bool { return d.m.state.Status == store.OK })
	d.sees("made-42")
	if d.m.term != nil || d.m.dialog != nil {
		t.Error("something is still open")
	}
}

func TestPickControlStopsAndRepeats(t *testing.T) {
	d := newDrive(t, `{"name":"Long","run":"test -e go || sleep 60; echo finished"}`)
	d.until("the step", func() bool { return d.m.state.Steps[0].Status == store.Running })
	press(d.m, "t")
	if out := d.screen(); !strings.Contains(out, "Pick Control") || !strings.Contains(out, "Stop this task") || !strings.Contains(out, "Wait finish") {
		t.Fatalf("%s", out)
	}
	press(d.m, "3")
	d.until("the terminal", func() bool { return d.m.term != nil })
	d.types("touch go; exit")
	d.sees("Run Long again") // the terminal was closed, so it asks by itself
	press(d.m, "3")
	d.until("the end", func() bool { return d.m.state.Status == store.OK })
	d.sees("finished")
}

func TestFullScreenProgramsStayOutOfTheLog(t *testing.T) {
	var l logView
	l.add([]string{"before", "x\x1b[?1049hmenu", "more menu", "end\x1b[?1049lafter", "last"}, "")
	if got := strings.Join(l.lines, "|"); got != "before|x|after|last" {
		t.Errorf("%q", got)
	}
}

func TestTerminalNextToARunningTask(t *testing.T) {
	d := newDrive(t, `{"name":"Long","env":{"WORD":"fromstep"},"run":"until [ -e go ]; do sleep 0.1; done; read -rp 'ok? ' x; echo finished"}`)
	d.until("the step", func() bool { return d.m.state.Steps[0].Status == store.Running })
	press(d.m, "t")
	if out := d.screen(); !strings.Contains(out, "Open another terminal") {
		t.Fatalf("%s", out)
	}
	press(d.m, "2")
	if d.m.side == nil || !d.m.sideOn || !d.m.grabsKeys() {
		t.Fatal("no terminal")
	}
	d.types("echo $WORD-$((40+2))")
	d.sees("fromstep-42")
	if d.m.state.Status != store.Running || d.m.state.Control != nil {
		t.Fatalf("the task noticed: %+v", d.m.state)
	}
	if !strings.Contains(d.screen(), "Long keeps running") {
		t.Errorf("%s", d.screen())
	}

	// To the task and back: the terminal is still there, and q does not close it
	// without asking.
	press(d.m, "ctrl+t")
	if out := d.screen(); d.m.sideOn || !strings.Contains(out, "your terminal") {
		t.Errorf("%s", out)
	}
	if press(d.m, "q"); d.m.dialog == nil {
		t.Fatal("left without asking")
	}
	press(d.m, "enter")
	d.sees("fromstep-42")

	// The step asks for something: the screen goes to it. The keys that were on
	// their way to the other terminal are not an answer.
	d.types("touch go")
	d.until("the question", func() bool { return d.m.term != nil })
	if d.m.sideOn {
		t.Error("still in the other terminal")
	}
	for range 12 { // someone who goes on typing, for longer than the guard
		d.types("half a command")
		time.Sleep(guardTime / 7)
	}
	d.sees("Stop for a moment")
	time.Sleep(guardTime + 100*time.Millisecond)
	d.sees("ok?")
	d.types("yes")
	d.until("the end", func() bool { return d.m.state.Status == store.OK })
	d.sees("Done after") // and back to the other terminal
	if !d.m.sideOn {
		t.Error("did not come back")
	}
	if b, _ := os.ReadFile(d.m.run.LogPath()); strings.Contains(string(b), "half") || !strings.Contains(string(b), "ok? yes") {
		t.Errorf("%s", b)
	}
	d.types("exit")
	eventually(t, "the terminal to close", d.m.side.exited)
	d.m.update(paneExitMsg{d.m.side})
	if d.m.side != nil || d.m.sideOn {
		t.Error("still open")
	}
}

func TestEditorShowsTheBasicsOfVim(t *testing.T) {
	if _, err := findVim(); err != nil {
		t.Skip(err)
	}
	s, err := store.OpenAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Create("demo", task.Builtin("scratch"))
	if err != nil {
		t.Fatal(err)
	}
	e, err := newEditor(s, p)
	if err != nil {
		t.Fatal(err)
	}
	see := func(w, h int, want ...string) {
		t.Helper()
		e.update(tea.WindowSizeMsg{Width: w, Height: h})
		out, _ := e.view(w, h)
		checkSize(t, out, w, h)
		for _, x := range append(want, "task-init.json") {
			if !strings.Contains(ansi.Strip(out), x) {
				t.Errorf("%dx%d: missing %q in\n%s", w, h, x, ansi.Strip(out))
			}
		}
	}
	see(120, 40, "save and close", "rename")
	see(80, 24, "rename")
	e.typing = true
	see(80, 24, "save and close")
	for h := minH; h < 40; h++ {
		see(minW, h)
	}
}

func TestPickControlFollowsTheStep(t *testing.T) {
	d := newDrive(t, `{"name":"First","run":"until [ -e go ]; do sleep 0.05; done"},{"name":"Second","run":"sleep 30"}`)
	d.until("the step", func() bool { return d.m.state.Steps[0].Status == store.Running })
	press(d.m, "t", "down", "down")
	if !strings.Contains(d.screen(), "Stops First now") {
		t.Fatalf("%s", d.screen())
	}
	if err := os.WriteFile(d.m.run.Meta.ProjectDir+"/go", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	d.sees("Stops Second now")
}

func TestEveryQuestionBringsTheTerminal(t *testing.T) {
	d := newDrive(t, `{"name":"Ask","run":"read -rsp 'Password: ' a; echo; for i in $(seq 40); do echo busy $i; sleep 0.05; done; read -rp 'Sure? ' b; echo \"$a-$b\"; sleep 0.4"}`)
	d.until("the password", func() bool { return d.m.term != nil })
	d.types("one")
	// It comes back while the step is busy writing, not only when it stops.
	d.until("the log", func() bool { return d.m.term == nil && strings.Contains(d.screen(), "busy") })
	if strings.Contains(d.screen(), "busy 40") {
		t.Error("came back too late")
	}
	d.until("the second question", func() bool { return d.m.term != nil })
	d.types("two")
	d.until("the end", func() bool { return d.m.state.Status == store.OK })
	d.sees("one-two")
}

func TestEditorFindsMistakesInScripts(t *testing.T) {
	if _, err := findVim(); err != nil {
		t.Skip(err)
	}
	s, err := store.OpenAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Create("demo", task.Builtin("scratch"))
	if err != nil {
		t.Fatal(err)
	}
	e, err := newEditor(s, p)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BASH_ENV", p.Dir+"/env.sh") // checking must not run anything
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(p.Dir+"/"+name, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		e.tree.refresh()
		e.check()
	}
	see := func(want string) {
		t.Helper()
		if got := ansi.Strip(e.status(100)); !strings.Contains(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	see("task-init.json is valid")
	write("env.sh", "touch "+p.Dir+"/ran\n")
	write("go.sh", "#!/usr/bin/env bash\ntouch "+p.Dir+"/ran\ncase x in\n  a echo ;;\nesac\n")
	see("✗ go.sh line 4: syntax error near unexpected token `echo'")
	write("go.sh", "#!/usr/bin/env bash\ncase x in\n  a) echo fixed ;;\nesac\n")
	see("✓ task-init.json is valid, no syntax errors in the scripts")
	write("other.sh", "#!/usr/bin/env fish\nif true\n  echo hi\nend\n") // not bash
	see("no syntax errors")
	write("quote.sh", "echo \"never closed\n")
	see("✗ quote.sh line")
	if _, err := os.Stat(p.Dir + "/ran"); err == nil {
		t.Error("a script was executed")
	}
	if err := os.Remove(p.Dir + "/quote.sh"); err != nil {
		t.Fatal(err)
	}
	e.tree.refresh()
	e.check()
	see("no syntax errors")
}

func TestFixAndRunAgain(t *testing.T) {
	d := newDrive(t, `{"name":"Build","retry":true,"run":"cat fixed"},{"name":"End","run":"echo fin"}`)
	d.until("the terminal", func() bool { return d.m.term != nil })
	d.sees("Build failed with exit code 1. Fix it")
	d.types("echo good > fixed; echo saved-$((1+1))")
	d.sees("saved-2")
	press(d.m, "ctrl+t")
	if out := d.screen(); !strings.Contains(out, "1  Run Build again") || !strings.Contains(out, "Continue with End, without it") {
		t.Fatalf("%s", out)
	}
	press(d.m, "enter")
	d.until("the end", func() bool { return d.m.state.Status == store.OK })
	d.sees("good")
}

func TestAnswerAQuestion(t *testing.T) {
	d := newDrive(t, `{"name":"Build","run":"echo \"mode=$MODE\"","ask":{"id":"MODE","text":"Clean before building?","warning":"It takes longer","options":["Just build","Clean and build"]}}`)
	d.sees("Clean before building?")
	if out := d.screen(); !strings.Contains(out, "It takes longer") || !strings.Contains(out, "1  Just build") || !strings.Contains(out, "2  Clean and build") {
		t.Fatalf("%s", out)
	}
	press(d.m, "esc") // later
	for range 20 {
		d.m.update(logTickMsg{d.m})
		time.Sleep(10 * time.Millisecond)
	}
	if out := d.screen(); d.m.dialog != nil || !strings.Contains(out, "Waiting for your choice") {
		t.Fatalf("%s", out)
	}
	press(d.m, "enter")
	press(d.m, "down")
	press(d.m, "enter")
	d.until("the end", func() bool { return d.m.state.Status == store.OK })
	d.sees("mode=Clean and build")
}

func TestQuestionDoesNotTakeAnotherChoice(t *testing.T) {
	d := newDrive(t, `{"name":"Wait","run":"until [ -f go ]; do sleep 0.05; done"},{"name":"Build","run":"echo \"mode=$MODE\"","ask":{"id":"MODE","text":"Clean?","options":["Just build","Clean"]}}`)
	press(d.m, "t")
	if err := os.WriteFile(filepath.Join(d.m.run.Meta.ProjectDir, "go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	d.sees("Clean?")
	press(d.m, "enter") // it was for the menu that was open before
	if d.m.dialog == nil {
		t.Fatal("it was taken as the answer")
	}
	time.Sleep(guardTime)
	press(d.m, "enter")
	d.until("the end", func() bool { return d.m.state.Status == store.OK })
	d.sees("mode=Just build")
}
