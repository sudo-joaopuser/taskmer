package importer

import (
	"context"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sudo-joaopuser/taskmer/internal/store"
)

func TestIsURL(t *testing.T) {
	for in, want := range map[string]bool{
		"https://x/y": true, "git@github.com:u/r.git": true, "github.com/u/r": true, "GitHub.com/u/r": true,
		"./task.json": false, "task.json": false, "github.com/u": false, "folder/a/b.json": false, "/home/me/x.json": false,
	} {
		if IsURL(in) != want {
			t.Errorf("%s: %v", in, !want)
		}
	}
}

func TestParseRepo(t *testing.T) {
	for in, want := range map[string][4]string{ // url, branch, path, raw
		"https://github.com/u/r":                               {"https://github.com/u/r"},
		"https://github.com/u/r/":                              {"https://github.com/u/r"},
		"https://www.github.com/u/r?tab=readme-ov-file#x":      {"https://www.github.com/u/r"},
		"https://github.com/u/r/issues/3":                      {"https://github.com/u/r"},
		"https://github.com/u/r.git":                           {"https://github.com/u/r.git"},
		"https://github.com/u/r/tree/main":                     {"https://github.com/u/r", "main"},
		"https://github.com/u/r/tree/main/tasks/rom":           {"https://github.com/u/r", "main", "tasks/rom"},
		"https://github.com/u/r/blob/main/a/task-init.json":    {"https://github.com/u/r", "main", "a/task-init.json"},
		"https://github.com/u/r/blob/main/a%20b/x.json":        {"", "", "", "https://raw.githubusercontent.com/u/r/main/a%20b/x.json"},
		"https://gist.github.com/u/abc123":                     {"https://gist.github.com/u/abc123"},
		"https://gitlab.com/g/sub/r":                           {"https://gitlab.com/g/sub/r"},
		"https://gitlab.com/g/sub/r/-/tree/dev/x?ref_type=h":   {"https://gitlab.com/g/sub/r", "dev", "x"},
		"https://codeberg.org/u/r/src/branch/main/t":           {"https://codeberg.org/u/r", "main", "t"},
		"https://bitbucket.org/u/r/src/main/t":                 {"https://bitbucket.org/u/r", "main", "t"},
		"https://git.example.com/team/r.git":                   {"https://git.example.com/team/r.git"},
		"git@github.com:u/r.git":                               {"git@github.com:u/r.git"},
		"ssh://git@example.com:2222/u/r":                       {"ssh://git@example.com:2222/u/r"},
		"https://example.com/task.json":                        {},
		"https://raw.githubusercontent.com/u/r/main/task.json": {},
		"https://github.com/u":                                 {},
		"file:///etc/passwd":                                   {},
		"ext::sh -c id":                                        {},
		"--upload-pack=id":                                     {},
	} {
		r, raw, ok := parseRepo(in)
		if got := [4]string{r.url, r.branch, r.path, raw}; got != want || ok != (want != [4]string{}) {
			t.Errorf("%s:\n got %q %v\nwant %q", in, got, ok, want)
		}
	}
}

const tiny = `{"version":1,"name":"NAME","steps":[{"name":"a","run":"./scripts/go.sh"}]}`

// gitServer publishes a repository with these files over HTTP, as a real Git
// server does. A name ending in * is executable.
func gitServer(t *testing.T, files map[string]string) string {
	t.Helper()
	out, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skip("git is not installed")
	}
	backend := filepath.Join(strings.TrimSpace(string(out)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip(err)
	}
	root, work := t.TempDir(), t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = work
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, b)
		}
	}
	git("init", "-q", "-b", "main")
	for name, body := range files {
		mode := os.FileMode(0o644)
		if n, ok := strings.CutSuffix(name, "*"); ok {
			name, mode = n, 0o755
		}
		p := filepath.Join(work, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if target, ok := strings.CutPrefix(body, "link:"); ok {
			if err := os.Symlink(target, p); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-A")
	git("commit", "-q", "-m", "x")
	git("clone", "-q", "--bare", ".", filepath.Join(root, "team", "repo"))
	h := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/team/repo" { // the page of the repository in the site
			_, _ = w.Write([]byte("<html>"))
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/team/repo"
}

func named(n string) string { return strings.Replace(tiny, "NAME", n, 1) }

func TestImportAFolderWithItsScripts(t *testing.T) {
	addr := gitServer(t, map[string]string{
		"task-init.json*": named("rom"), "scripts/go.sh*": "#!/bin/bash\necho \x1b[2Jhidden\n", "README.md": "hello",
		"data.bin": "\x00\x01", "passwd": "link:/etc/passwd", "etc": "link:/etc", "package.json": `{"name":"not a task"}`,
	})
	res, err := Get(context.Background(), addr)
	if err != nil {
		t.Fatal(err)
	}
	tmp := res.tmp
	if len(res.Tasks) != 1 || res.Tasks[0].Err != nil || res.Tasks[0].ID(addr) != "rom" {
		t.Fatalf("%+v", res.Tasks)
	}
	var b strings.Builder
	for _, l := range res.Tasks[0].Review() {
		b.WriteString(l.Text + "\n")
	}
	for _, want := range []string{"./scripts/go.sh", "File scripts/go.sh", `echo \x1b[2Jhidden`, "data.bin  (program or data, 1 KB, NOT shown)"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %q in\n%s", want, b.String())
		}
	}
	if strings.Contains(b.String(), "root:") || strings.Contains(b.String(), "passwd") {
		t.Error("a link was followed")
	}

	s, err := store.OpenAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := res.Tasks[0].Save(s, "my-rom")
	if err != nil || p.Err != nil || p.Task.Name != "my-rom" {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := res.Tasks[0].Save(s, "my-rom"); err == nil {
		t.Error("replaced an existing task")
	}
	if st, err := os.Stat(filepath.Join(p.Dir, "scripts/go.sh")); err != nil || st.Mode()&0o100 == 0 {
		t.Errorf("script: %v %v", st, err)
	}
	if st, err := os.Stat(p.File()); err != nil || st.Mode()&0o100 != 0 {
		t.Errorf("task file: %v %v", st, err)
	}
	for _, no := range []string{".git", "passwd", "etc"} {
		if _, err := os.Lstat(filepath.Join(p.Dir, no)); err == nil {
			t.Errorf("%s was copied", no)
		}
	}
	if ps, _ := s.Projects(); len(ps) != 1 {
		t.Errorf("%d tasks", len(ps))
	}
	if left, _ := filepath.Glob(filepath.Join(s.Dir, "tasks", ".import-*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
	res.Close()
	if _, err := os.Stat(tmp); err == nil {
		t.Error("the download was not deleted")
	}
}

func TestRepositoryWithSeveralTasks(t *testing.T) {
	addr := gitServer(t, map[string]string{
		"tasks/one/task-init.json": named("one"), "tasks/two/task-init.json": "{", "single.json": named("single"), "other.json": "[]",
	})
	res, err := Get(context.Background(), addr+".git")
	if err == nil {
		t.Fatal("the server has no repo.git")
	}
	if res, err = getRepo(context.Background(), repo{url: addr}); err != nil {
		t.Fatal(err)
	}
	defer res.Close()
	var names []string
	for _, f := range res.Tasks {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, " "); got != "tasks/one tasks/two single.json" || res.Tasks[1].Err == nil {
		t.Errorf("%s", got)
	}
	for sub, want := range map[string]string{"tasks/one": "tasks/one", "single.json": "single.json", "tasks/one/task-init.json": "tasks/one"} {
		r, err := getRepo(context.Background(), repo{url: addr, branch: "main", path: sub})
		if err != nil || len(r.Tasks) != 1 || r.Tasks[0].Name != want {
			t.Errorf("%s: %+v %v", sub, r, err)
		}
		r.Close()
	}
	for _, bad := range []struct {
		repo
		want string
	}{{repo{url: addr, path: "nope"}, "has no nope"}, {repo{url: addr, path: "../../../etc"}, "has no etc"},
		{repo{url: addr, branch: "nope"}, "no branch"}, {repo{url: addr, branch: "--upload-pack=id"}, ""}} {
		if _, err := getRepo(context.Background(), bad.repo); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

func TestRepositoryWithoutTasks(t *testing.T) {
	addr := gitServer(t, map[string]string{"README.md": "x", "package.json": "{}"})
	if _, err := getRepo(context.Background(), repo{url: addr}); err == nil || !strings.Contains(err.Error(), "no tasks") {
		t.Error(err)
	}
	left, _ := filepath.Glob(filepath.Join(os.TempDir(), "taskmer-import-*"))
	if len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestOnlyNetworkAddressesAreCloned(t *testing.T) {
	dir := t.TempDir()
	for _, u := range []string{"file://" + dir, dir, "ext::touch " + dir + "/pwned"} {
		if err := clone(context.Background(), repo{url: u}, filepath.Join(dir, "out")); err == nil {
			t.Errorf("%s was accepted", u)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "pwned")); err == nil {
		t.Error("a command was executed")
	}
}
