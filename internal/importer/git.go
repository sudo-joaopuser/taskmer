package importer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/sudo-joaopuser/taskmer/internal/text"
)

// GitTimeout is the longest a clone can take.
const GitTimeout = 3 * time.Minute

// repo is a place inside a Git repository.
type repo struct {
	url    string
	branch string // "" for the default one
	path   string // a file or folder inside it, "" for everything
}

// scpLike is the short form of an SSH address: git@github.com:user/repo.git
var scpLike = regexp.MustCompile(`^[A-Za-z0-9._-]+@[A-Za-z0-9.-]+:[^:]+$`)

// knownHosts are sites where user/repo is a repository even without ".git".
var knownHosts = []string{"github.com", "gitlab.com", "codeberg.org", "bitbucket.org", "gist.github.com"}

// parseRepo recognizes the address of a repository, or of a page of it on the
// usual sites. raw is set instead when the page shows a single file that can
// be downloaded directly.
func parseRepo(address string) (r repo, raw string, ok bool) {
	if scpLike.MatchString(address) {
		return repo{url: address}, "", true
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return repo{}, "", false
	}
	if u.Scheme == "ssh" {
		return repo{url: address}, "", true
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return repo{}, "", false
	}
	u.RawQuery, u.Fragment = "", ""
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	parts := strings.FieldsFunc(u.Path, func(c rune) bool { return c == '/' })
	at := func(n int) repo { // the repository is made of the first n parts
		c := *u
		c.Path, c.RawPath = "/"+strings.Join(parts[:n], "/"), ""
		return repo{url: c.String()}
	}

	if i := slices.IndexFunc(parts, func(p string) bool { return strings.HasSuffix(p, ".git") }); i >= 0 {
		return at(i + 1), "", true
	}
	if !slices.Contains(knownHosts, host) || len(parts) < 2 {
		return repo{}, "", false
	}

	// Pages of a branch: what separates the repository from the branch.
	size, kind, rest := 2, "", []string(nil)
	switch host {
	case "gitlab.com": // the repository can be inside several groups
		size = len(parts)
		if i := slices.Index(parts, "-"); i >= 2 {
			size = i
			if len(parts) > i+1 {
				kind, rest = parts[i+1], parts[i+2:]
			}
		}
	case "gist.github.com":
		return at(2), "", true
	case "codeberg.org": // user/repo/src/branch/main/folder
		if len(parts) > 4 && parts[2] == "src" && parts[3] == "branch" {
			kind, rest = "tree", parts[4:]
		}
	case "bitbucket.org": // user/repo/src/main/folder
		if len(parts) > 3 && parts[2] == "src" {
			kind, rest = "tree", parts[3:]
		}
	default:
		if len(parts) > 2 {
			kind, rest = parts[2], parts[3:]
		}
	}
	r = at(size)
	if (kind == "tree" || kind == "blob") && len(rest) > 0 {
		r.branch, r.path = rest[0], strings.Join(rest[1:], "/")
	}
	// The task file of a folder brings the folder with it, for its scripts.
	// Any other file is downloaded alone.
	if kind == "blob" && host == "github.com" && len(rest) > 1 && path.Base(r.path) != "task-init.json" {
		return repo{}, "https://raw.githubusercontent.com/" + strings.Join(parts[:2], "/") + "/" + strings.Join(escape(rest), "/"), true
	}
	return r, "", true
}

func escape(parts []string) []string {
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = url.PathEscape(p)
	}
	return out
}

// clone downloads the latest version of a repository to a new folder. It never
// asks anything, and nothing from the repository runs.
func clone(ctx context.Context, r repo, dir string) error {
	git, err := exec.LookPath("git")
	if err != nil {
		return errors.New("git was not found, install it with: sudo apt install git")
	}
	ctx, cancel := context.WithTimeout(ctx, GitTimeout)
	defer cancel()
	args := []string{"-c", "core.hooksPath=/dev/null", "-c", "protocol.ext.allow=never", "clone", "--quiet", "--depth=1", "--single-branch", "--no-tags"}
	if r.branch != "" {
		args = append(args, "--branch="+r.branch)
	}
	cmd := exec.CommandContext(ctx, git, append(args, "--", r.url, dir)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=true", "SSH_ASKPASS_REQUIRE=never",
		"GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout=15", "GIT_ALLOW_PROTOCOL=https:http:ssh",
		"GIT_LFS_SKIP_SMUDGE=1", "LC_ALL=C")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	// Away from this terminal, and stopped together with what it started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return errors.New("the download took too long")
		case ctx.Err() != nil:
			return ctx.Err()
		}
		return explain(stderr.String(), r)
	}
	return nil
}

// explain turns what git says into something useful.
func explain(out string, r repo) error {
	has := func(words ...string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(out, w) })
	}
	switch {
	case has("Remote branch"):
		return fmt.Errorf("the repository has no branch called %q", text.Line(r.branch))
	case has("Host key verification failed"):
		return errors.New("this SSH server is new to you: connect to it once with ssh, then try again")
	case has("Permission denied (publickey"):
		return errors.New("the server refused your SSH key")
	case has("could not read Username", "Authentication failed", "not found", "Repository not found", "could not read Password"):
		return errors.New("the repository does not exist or is private. For a private one, use its SSH address (git@...)")
	case has("Could not resolve host"):
		return errors.New("the server was not found, check the address and your connection")
	}
	last := "git failed"
	for l := range strings.Lines(out) {
		if l = strings.TrimSpace(l); l != "" {
			last = strings.TrimPrefix(l, "fatal: ")
		}
	}
	return errors.New(text.Line(last))
}
