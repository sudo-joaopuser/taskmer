package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func typeText(p *pane, s string) {
	for _, r := range s {
		p.key(tea.Key{Text: string(r), Code: r})
	}
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatalf("timeout waiting for %s", what)
}

func openTestPane(t *testing.T, content string) *pane {
	t.Helper()
	if _, err := findVim(); err != nil {
		t.Skip(err)
	}
	file := filepath.Join(t.TempDir(), "task-init.json")
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := newVimPane(file, 60, 12)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.close)
	return p
}

func paneText(p *pane) string { return ansi.Strip(p.emu.Render()) }

func TestVimPaneEditsAndSaves(t *testing.T) {
	p := openTestPane(t, "{\n  \"name\": \"demo\"\n}\n")
	eventually(t, "file on screen", func() bool { return strings.Contains(paneText(p), `"name": "demo"`) })
	if p.modified.Load() {
		t.Fatal("modified right after opening")
	}

	// Arrow keys, insert mode, capitals, accents, Esc.
	p.key(tea.Key{Code: tea.KeyDown})
	typeText(p, "A")
	p.key(tea.Key{Code: ',', Text: ","})
	p.key(tea.Key{Code: tea.KeyEnter})
	typeText(p, `"cwd": "/Café"`)
	eventually(t, "insert mode", func() bool { return strings.Contains(paneText(p), "INSERT") })
	eventually(t, "modified flag", func() bool { return p.modified.Load() })
	p.key(tea.Key{Code: tea.KeyEscape})
	eventually(t, "leaving insert mode", func() bool { return !strings.Contains(paneText(p), "INSERT") })
	typeText(p, ":w")
	p.key(tea.Key{Code: tea.KeyEnter})
	eventually(t, "saved file", func() bool {
		b, _ := os.ReadFile(p.path)
		return strings.Contains(string(b), "\"demo\",\n") && strings.Contains(string(b), `"cwd": "/Café"`)
	})
	eventually(t, "clean flag", func() bool { return !p.modified.Load() })

	typeText(p, ":q")
	p.key(tea.Key{Code: tea.KeyEnter})
	eventually(t, "exit", p.exited)
}

func TestVimPaneResizePasteAndColors(t *testing.T) {
	p := openTestPane(t, "{ \"name\": \"demo\" }\n")
	eventually(t, "file on screen", func() bool { return strings.Contains(paneText(p), "demo") })
	p.resize(90, 20)
	eventually(t, "redraw at the new size", func() bool {
		l := strings.Split(paneText(p), "\n")
		return len(l) == 20 && strings.Contains(strings.Join(l[14:], ""), "~")
	})
	typeText(p, ":syntax on")
	p.key(tea.Key{Code: tea.KeyEnter})
	eventually(t, "colors", func() bool { return strings.Contains(p.emu.Render(), "\x1b[") })
	typeText(p, "o")
	p.paste("first\nsecond")
	eventually(t, "pasted text", func() bool { return strings.Contains(paneText(p), "second") })
	if c := p.cursor(10, 5); c == nil || c.X < 10 || c.Y < 5 {
		t.Fatalf("bad cursor: %+v", c)
	}
}
