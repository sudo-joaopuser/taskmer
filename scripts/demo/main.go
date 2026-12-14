// Demo records the animations of the README. It runs the real program in a
// terminal, types in it as a person would, and writes animated SVGs:
//
//	make build && go run ./scripts/demo dist/taskmer-linux-amd64 assets
//
// It uses a home folder of its own, so nothing personal shows up. The Fastfetch
// one downloads Fastfetch, and installs it only in that folder.
package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const home = "/tmp/demo"

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: demo <path of taskmer> <output folder> [run] [fastfetch]")
		os.Exit(2)
	}
	if err := run(os.Args[1], os.Args[2], os.Args[3:]); err != nil {
		fmt.Fprintln(os.Stderr, "demo:", err)
		os.Exit(1)
	}
}

var env = []string{
	"HOME=" + home, "XDG_CONFIG_HOME=" + home + "/.config", "USER=demo", "PATH=" + home + "/bin:/usr/bin:/bin", "SHELL=/bin/bash",
	"TERM=xterm-256color", "COLORTERM=truecolor", "LANG=C.UTF-8",
}

func run(bin, out string, only []string) error {
	if err := os.Mkdir(home, 0o755); err != nil {
		return err // it is deleted at the end, so it has to be ours
	}
	defer cleanup()
	files := map[string]string{
		".bashrc": `PS1='\[\e[1;32m\]❯\[\e[0m\] '` + "\n",
		".vimrc":  "set nocompatible noshowcmd ruler showmode backspace=2 nowrap shortmess+=F\nsyntax on\nset background=dark\n",
		// Only what does not tell whose computer this is.
		".config/fastfetch/config.jsonc": `{"modules":[{"type":"os","format":"{name} {version-id}"},"uptime","packages",{"type":"memory","format":"{used} / {total}"},"break","colors"]}`,
	}
	for name, body := range files {
		p := filepath.Join(home, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			return err
		}
	}
	if err := copyProgram(bin, home+"/bin/taskmer"); err != nil {
		return err
	}
	if err := addOthers(); err != nil {
		return err
	}
	for _, v := range []struct {
		name, title string
		script      func(*recorder)
		rest        time.Duration
	}{
		{"run", "Deploying a website: following the steps, leaving and coming back, reviewing the build and answering a password", runVideo, 3 * time.Second},
		{"fastfetch", "Writing a task that installs Fastfetch, and running it", fastfetchVideo, 5 * time.Second},
	} {
		if len(only) > 0 && !strings.Contains(strings.Join(only, " "), v.name) {
			continue
		}
		r, err := record(home, env, v.script)
		if err != nil {
			return err
		}
		if err := r.save(filepath.Join(out, v.name+".svg"), v.title, v.rest); err != nil {
			return err
		}
	}
	return nil
}

func taskmer(args ...string) ([]byte, error) {
	cmd := exec.Command(home+"/bin/taskmer", args...)
	cmd.Env, cmd.Dir = env, home
	return cmd.CombinedOutput()
}

func cleanup() {
	for _, t := range []string{"deploy-website", "fastfetch", "sync-photos"} {
		_, _ = taskmer("stop", t)
	}
	_ = os.RemoveAll(home)
}

func copyProgram(from, to string) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	f, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, in)
	return err
}

const typing = 55 * time.Millisecond

// runVideo shows what it is like to run a long task.
func runVideo(r *recorder) {
	p, _ := filepath.Abs("examples/deploy-website.json")
	if out, err := taskmer("import", "--yes", p); err != nil {
		fmt.Fprintf(os.Stderr, "%s\n", out)
		cleanup()
		os.Exit(1)
	}
	r.say("Pick a task")
	r.wait(0.6)
	r.write("taskmer", typing)
	r.wait(0.3)
	r.press("enter")
	r.until("Start one Task", 5)
	r.wait(1)
	r.press("enter")
	r.until("deploy-website", 5)
	r.wait(0.5)
	r.press("down", "down", "down")
	r.wait(0.7)
	r.press("up", "up")
	r.wait(1)
	r.press("enter")
	r.say("Choose where to deploy")
	r.wait(0.9)
	r.press("space")
	r.wait(1.1)
	r.press("enter")
	r.say("Follow every step, live")
	r.until("build", 15)
	r.wait(2.2)

	r.say("Leave: it keeps running without you")
	r.press("q")
	r.wait(0.3)
	r.press("esc")
	r.until("Running now", 5)
	r.wait(0.5)
	r.press("down", "down", "down")
	r.wait(1.2)
	r.say("Come back whenever you want")
	r.press("enter")
	r.until("The build is ready", 30)

	r.say("It stops for your review, with a terminal")
	r.until("❯", 5)
	r.wait(1.2)
	r.write("cat dist/report.txt", typing)
	r.press("enter")
	r.wait(2.4)
	r.press("ctrl+t")
	r.say("All good? Go on")
	r.wait(1.5)
	r.press("enter")
	r.until("Type the password", 10)
	r.say("It needs a password? You are already there")
	r.wait(1.3)
	r.write("secret", 90*time.Millisecond)
	r.press("enter")
	r.until("Uploading", 10)
	r.say("And it goes on by itself")
	r.until("Done after", 20)
	r.say("The site is live")
	r.wait(0.5)
}

// fastfetchVideo writes the example in examples/fastfetch from nothing.
func fastfetchVideo(r *recorder) {
	read := func(name string) string {
		b, err := os.ReadFile("examples/fastfetch/" + name)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return string(b)
	}
	// New scripts already come with the first lines.
	_, script, _ := strings.Cut(read("scripts/install.sh"), "set -euo pipefail\n\n")

	r.say("Let's write an installer for Fastfetch")
	r.wait(0.6)
	r.write("taskmer", typing)
	r.wait(0.3)
	r.press("enter")
	r.until("Create a New Task", 5)
	r.wait(0.7)
	r.press("down", "down", "enter")
	r.wait(0.4)
	r.write("fastfetch", typing)
	r.wait(0.4)
	r.press("enter")
	r.wait(0.5)
	r.press("down", "down")
	r.wait(0.4)
	r.press("enter")
	r.until("is valid", 5)
	r.wait(1.2)

	r.say("First the script, in your own Vim")
	r.press("ctrl+t", "n")
	r.write("scripts/install.sh", typing)
	r.wait(0.3)
	r.press("enter")
	r.until("set -euo pipefail", 5)
	r.wait(0.8)
	r.write("Gi", 100*time.Millisecond)
	r.faster(0.6)
	// With a mistake: the parenthesis after the second "aarch64" is missing.
	r.write(strings.Replace(strings.TrimRight(script, "\n"), "  aarch64) ", "  aarch64 ", 1), 11*time.Millisecond)
	r.faster(1)
	r.wait(0.8)
	r.vim(":w")
	r.press("enter")
	r.until("✗ scripts/install.sh line 5", 5)
	r.say("A mistake? It tells you the line when you save")
	r.wait(2.8)
	r.vim(":5")
	r.press("enter")
	r.wait(0.3)
	r.write("ea)", 220*time.Millisecond)
	r.wait(0.4)
	r.vim(":w")
	r.press("enter")
	r.until("no syntax errors", 5)
	r.say("Fixed")
	r.wait(1.6)
	r.vim(":q")
	r.press("enter")
	r.until("Guide", 5)
	r.wait(0.4)

	r.say("Then the task that runs it")
	r.press("up", "up")
	r.wait(0.2)
	r.press("enter")
	r.wait(0.6)
	r.vim(":%d")
	r.press("enter")
	r.write("i", 0)
	r.faster(0.6)
	r.write(strings.TrimRight(read("task-init.json"), "\n"), 11*time.Millisecond)
	r.faster(1)
	r.wait(0.4)
	r.vim(":w")
	r.press("enter")
	r.wait(1.8)

	r.say("Run it")
	r.press("f5")
	r.until("Installed in", 60)
	r.until("Done after", 20)
	r.mustNotShow("IP", "Disk", "CPU:", "GPU", "@")
	r.say("Installed, and ready to run again on any machine")
	r.wait(1)
}
