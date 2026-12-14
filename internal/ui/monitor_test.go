package ui

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sudo-joaopuser/taskmer/internal/store"
	"github.com/sudo-joaopuser/taskmer/internal/task"
)

func mustParse(t *testing.T, src string) *task.Task {
	t.Helper()
	tk, err := task.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

// checkSize fails unless the content is exactly w by h cells.
func checkSize(t *testing.T, content string, w, h int) {
	t.Helper()
	lines := strings.Split(content, "\n")
	if len(lines) != h {
		t.Fatalf("%dx%d: got %d lines", w, h, len(lines))
	}
	for i, l := range lines {
		if n := ansi.StringWidth(l); n != w {
			t.Fatalf("%dx%d: line %d has %d cells: %q", w, h, i, n, ansi.Strip(l))
		}
	}
}

func TestSplitAlwaysAddsUp(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for range 20000 {
		sizes := make([]task.Size, 1+r.Intn(6))
		for i := range sizes {
			switch r.Intn(3) {
			case 0:
				sizes[i] = task.Size{Value: 1 + r.Intn(30)}
			case 1:
				sizes[i] = task.Size{Value: 1 + r.Intn(100), Percent: true}
			}
		}
		total, sum := 1+r.Intn(120), 0
		got := split(total, sizes, 3)
		for _, n := range got {
			if n < 0 {
				t.Fatalf("split(%d, %v) = %v", total, sizes, got)
			}
			sum += n
		}
		if sum != total {
			t.Fatalf("split(%d, %v) = %v", total, sizes, got)
		}
	}
	if got := split(100, []task.Size{{Value: 72, Percent: true}, {}}, 12); got[0] != 72 || got[1] != 28 {
		t.Errorf("72%% of 100 = %v", got)
	}
}

func TestScreenFillsAnyWindow(t *testing.T) {
	everything := `{"version":1,"name":"all","steps":[{"name":"日本語 step","run":"x"},{"name":"b","run":"x"},{"name":"c","run":"x"},{"name":"d","run":"x"}],
	  "ui":{"layout":{"columns":[
	    {"rows":[{"widget":"steps","height":3},{"widget":"progress","height":1},{"widget":"status"},{"widget":"system"},{"widget":"logs"},{"widget":"text","text":"two\nlines $task"}]},
	    {"width":"30%","rows":[{"widget":"info","items":{"A":"$elapsed"}},{"widget":"cpu"},{"widget":"memory"},{"widget":"disk","path":"/nope"},{"widget":"command","command":"date"}]}]}}}`
	for name, src := range map[string]string{"default": string(task.Builtin("default")), "android": string(task.Builtin("android-build")), "scratch": string(task.Builtin("scratch")), "all": everything} {
		t.Run(name, func(t *testing.T) {
			m := newPreview(mustParse(t, src))
			m.logs.add([]string{strings.Repeat("wide ", 100), "\x1b[31mred 日本語日本語日本語日本語日本語日本語日本語日本語日本語日本語日本語日本語"}, "partial")
			for w := minW; w < 200; w += 7 {
				for h := minH; h < 60; h += 5 {
					content, _ := m.view(w, h)
					checkSize(t, content, w, h)
				}
			}
		})
	}
}

func TestScreenMatchesTheReference(t *testing.T) {
	m := newPreview(mustParse(t, string(task.Builtin("android-build"))))
	m.cores = []int{10, 99, 10, 10}
	content, _ := m.view(120, 40)
	plain := ansi.Strip(content)
	for _, want := range []string{"│ ✓ Sync", "│ ● Build", "45%", "│ ○ Artifacts", "Upload", "│   Compiles the ROM", "15m 39s", "│ cpu ▁█▁▁", "│ ram ━", "sample output line 200"} {
		if !strings.Contains(plain, want) {
			t.Errorf("missing %q in\n%s", want, plain)
		}
	}
}

func TestManyCoresUseSeveralColumns(t *testing.T) {
	m := newPreview(mustParse(t, string(task.Builtin("scratch"))))
	m.cores = make([]int, 64)
	out := ansi.Strip(strings.Join(m.cpuLines(60, 20), "\n"))
	if !strings.Contains(out, "63 ") {
		t.Errorf("the last core is missing:\n%s", out)
	}
}

func TestCrumbsKeepTheCurrentStepInView(t *testing.T) {
	var steps []string
	for i := range 30 {
		steps = append(steps, fmt.Sprintf(`{"name":"step-%02d","run":"x"}`, i))
	}
	m := newPreview(mustParse(t, `{"version":1,"name":"x","steps":[`+strings.Join(steps, ",")+`]}`))
	m.state.Current = 25
	m.state.Steps[25].Status = store.Running
	if got := ansi.Strip(strings.Join(m.timeline(30, 12), "\n")); !strings.Contains(got, "● step-25") || strings.Count(got, "\n") > 11+20 {
		t.Error(got)
	}
	if got := ansi.Strip(strings.Join(m.stepper(60), "\n")); !strings.Contains(got, "step-25") {
		t.Error(got)
	}
}

func TestLogScrollStaysPut(t *testing.T) {
	var l logView
	for i := range 100 {
		l.add([]string{fmt.Sprint("line ", i)}, "")
	}
	if got := l.visible(20, 10); got[9] != "line 99" {
		t.Fatal(got)
	}
	l.move(20)
	before := strings.Join(l.visible(20, 10), "|")
	l.add([]string{"new", "newer"}, "half")
	if after := strings.Join(l.visible(20, 10), "|"); before != strings.ReplaceAll(after, "half", "") {
		t.Errorf("moved:\n%s\n%s", before, after)
	}
	l.move(-maxLogLines)
	if got := l.visible(20, 10); got[9] != "half" {
		t.Error(got)
	}
	l.move(maxLogLines * 2)
	if got := l.visible(20, 10); got[0] != "line 0" {
		t.Error(got)
	}
	for range 5 {
		l.add(make([]string, 3000), "")
	}
	if len(l.lines) > maxLogLines+1000 {
		t.Errorf("%d lines kept", len(l.lines))
	}
}

func TestPreviewNeverRuns(t *testing.T) {
	m := newPreview(mustParse(t, string(task.Builtin("default"))))
	if m.init() != nil || m.runCommands() != nil {
		t.Error("the preview starts something")
	}
	for _, k := range []string{"c", "t", "enter"} {
		if m.key(k); m.dialog != nil || m.term != nil {
			t.Errorf("%s does something in a preview", k)
		}
	}
	if m.state.Status != store.Running {
		t.Error(m.state.Status)
	}
}
