package ui

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// scriptCheck remembers what was found in a script, until the file changes.
type scriptCheck struct {
	stamp string
	err   string // "" when there is nothing wrong
}

// maxScripts keeps a folder with many files from slowing the editor down.
const maxScripts = 40

// checkScripts looks for syntax errors in the shell scripts of the task that
// changed. Bash only reads them: nothing runs.
func (e *editor) checkScripts() {
	now := map[string]scriptCheck{}
	for _, en := range e.tree.entries {
		if en.dir || !strings.HasSuffix(en.path, ".sh") || len(now) == maxScripts {
			continue
		}
		p := filepath.Join(e.project.Dir, filepath.FromSlash(en.path))
		st, err := os.Stat(p)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		stamp := fmt.Sprint(st.ModTime().UnixNano(), st.Size())
		c, ok := e.scripts[en.path]
		if !ok || c.stamp != stamp {
			c = scriptCheck{stamp, scriptError(p)}
		}
		now[en.path] = c
	}
	e.scripts = now
}

// badScript is the first script with an error, and the error.
func (e *editor) badScript() (name, msg string) {
	for _, en := range e.tree.entries {
		if c := e.scripts[en.path]; c.err != "" {
			return en.path, c.err
		}
	}
	return "", ""
}

var (
	bashScript = regexp.MustCompile(`^#!.*\b(ba)?sh\b`)
	bashError  = regexp.MustCompile(`: (line \d+: .*)`)
)

// scriptError returns the first syntax error of a script, such as "line 7:
// syntax error near unexpected token ...". Scripts for other shells are left
// alone.
func scriptError(p string) string {
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	head := make([]byte, 128)
	n, _ := io.ReadFull(f, head)
	f.Close()
	first, _, _ := bytes.Cut(head[:n], []byte("\n"))
	if bytes.HasPrefix(first, []byte("#!")) && !bashScript.Match(first) {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", "-n", "--", p)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C"}
	out, err := cmd.CombinedOutput()
	if err == nil || ctx.Err() != nil {
		return ""
	}
	if m := bashError.FindSubmatch(out); m != nil {
		return string(m[1])
	}
	return ""
}
