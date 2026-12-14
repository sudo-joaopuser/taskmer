// Package importer downloads task files and shows what they would run.
package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/sudo-joaopuser/taskmer/internal/store"
	"github.com/sudo-joaopuser/taskmer/internal/task"
	"github.com/sudo-joaopuser/taskmer/internal/text"
)

// Timeout is the longest a download can take.
const Timeout = 30 * time.Second

// IsURL reports whether s looks like an address rather than a file.
func IsURL(s string) bool {
	return strings.Contains(s, "://") || scpLike.MatchString(s) || bareHost(s)
}

// bareHost recognizes github.com/user/repo, copied without the https://.
func bareHost(s string) bool {
	host, rest, _ := strings.Cut(s, "/")
	return slices.Contains(knownHosts, strings.ToLower(host)) && strings.Contains(rest, "/")
}

var errWebPage = errors.New("this address is a web page, not a .json file or a Git repository")

func checkURL(u *url.URL) error {
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("use an address that starts with http:// or https://")
	}
	return nil
}

// Fetch downloads a task file. It does not save or run anything.
func Fetch(ctx context.Context, address string) ([]byte, error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return nil, errors.New("this is not a valid address")
	}
	if err := checkURL(u); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "taskmer")
	req.Header.Set("Accept", "application/json, text/plain;q=0.9, */*;q=0.5")
	client := &http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if via[0].URL.Scheme == "https" && r.URL.Scheme != "https" {
			return errors.New("the server redirected to an address without https")
		}
		return checkURL(r.URL)
	}}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("the download took too long")
		}
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the server answered %s", text.Line(resp.Status))
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, store.MaxTaskSize+1))
	if err != nil {
		return nil, err
	}
	if len(b) > store.MaxTaskSize {
		return nil, errors.New("the file is larger than 1 MB")
	}
	if strings.HasPrefix(strings.TrimSpace(string(b)), "<") {
		return nil, errWebPage
	}
	return b, nil
}

// Line is one line of a review. Code marks what a shell will execute.
type Line struct {
	Text string
	Code bool
}

// Review lists everything in the task that can affect what gets executed.
// Hidden characters are made visible, so the text cannot lie about itself.
func Review(t *task.Task) []Line {
	var out []Line
	say := func(format string, args ...any) { out = append(out, Line{Text: fmt.Sprintf(format, args...)}) }
	code := func(indent, s string) {
		for _, l := range strings.Split(text.Visible(s), "\n") {
			out = append(out, Line{indent + l, true})
		}
	}
	env := func(indent string, m map[string]string) {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			code(indent, k+"="+m[k])
		}
	}

	say("Name: %s", text.Line(t.Name))
	if t.Description != "" {
		say("Description: %s", text.Line(t.Description))
	}
	if t.Cwd != "" {
		say("Runs in: %s", text.Line(t.Cwd))
	}
	if len(t.Env) > 0 {
		say("Variables:")
		env("    ", t.Env)
	}
	for _, in := range t.Inputs {
		say("Option %s (%s) = %s", text.Line(in.ID), in.Type, text.Line(in.DefaultValue()))
	}
	for i, s := range t.Steps {
		say("")
		head := fmt.Sprintf("Step %d: %s", i+1, text.Line(s.Name))
		if s.When != "" {
			head += " (only when " + text.Line(s.When) + ")"
		}
		say("%s", head)
		if s.Cwd != "" {
			say("    in %s", text.Line(s.Cwd))
		}
		env("    ", s.Env)
		if s.Ask != nil {
			say("    asks first: %s", text.Line(s.Ask.Text))
			for _, o := range s.Ask.Options {
				say("      %s=%s", s.Ask.ID, text.Line(o))
			}
		}
		if s.Run != "" {
			code("    ", s.Run)
		}
		if s.Control.On {
			say("    then gives you the terminal: %s", text.Line(s.Control.Text))
		}
	}
	var panels func(n *task.Node)
	panels = func(n *task.Node) {
		if n.Command != "" {
			say("")
			say("Panel that keeps running this command while the task is open:")
			code("    ", n.Command)
		}
		for i := range n.Rows {
			panels(&n.Rows[i])
		}
		for i := range n.Columns {
			panels(&n.Columns[i])
		}
	}
	if t.UI.Layout != nil {
		panels(t.UI.Layout)
	}
	return out
}
