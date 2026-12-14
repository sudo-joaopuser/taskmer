// Taskmer runs tasks described in .json files, with a screen each task can
// design for itself.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/charmbracelet/x/term"

	taskmer "github.com/sudo-joaopuser/taskmer"
	"github.com/sudo-joaopuser/taskmer/internal/importer"
	"github.com/sudo-joaopuser/taskmer/internal/runner"
	"github.com/sudo-joaopuser/taskmer/internal/store"
	"github.com/sudo-joaopuser/taskmer/internal/task"
	"github.com/sudo-joaopuser/taskmer/internal/text"
	"github.com/sudo-joaopuser/taskmer/internal/ui"
)

// version is set when building a release.
var version = "dev"

const usage = `Taskmer runs tasks described in .json files.

  taskmer                          open the menu
  taskmer run <task>               start a task and watch it
        --set NAME=VALUE           choose an option (can be repeated)
        --detach                   do not open the screen
  taskmer attach [task or run]     watch a task that is running, or an old run
  taskmer ps [-a]                  list tasks in progress (-a: all runs)
  taskmer stop <task or run>       cancel a task
  taskmer edit <task>              open the editor
  taskmer import <address>         add a task from a Git repository, a URL or a
                                   file, after showing what it runs
        --task NAME                which one, if the repository has several
        --name NAME                name of the new task
        --yes                      do not ask for confirmation
  taskmer validate <task or file>  check a task for errors
  taskmer version
  taskmer licenses                 licenses of Taskmer and of the code it uses

Tasks live in ~/.taskmer.
`

// errSilent ends with an error code when the reason is already on screen.
var errSilent = errors.New("")

func main() {
	args := os.Args[1:]
	if len(args) == 2 && args[0] == runner.Command {
		os.Exit(runner.Main(args[1]))
	}
	if err := run(args); err != nil {
		if err != errSilent {
			fmt.Fprintln(os.Stderr, "taskmer:", text.Visible(err.Error()))
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	command := ""
	if len(args) > 0 {
		command, args = args[0], args[1:]
	}
	switch command {
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "licenses":
		fmt.Print(taskmer.License, "\n", taskmer.ThirdParty)
		return nil
	case "version", "--version":
		fmt.Println("taskmer", currentVersion())
		return nil
	}
	s, err := store.Open()
	if err != nil {
		return err
	}
	switch command {
	case "":
		if !interactive() {
			fmt.Print(usage)
			return nil
		}
		return ui.Menu(s)
	case "run":
		return runTask(s, args)
	case "attach":
		return attach(s, args)
	case "ps":
		return ps(s, args)
	case "stop":
		return stop(s, args)
	case "edit":
		return edit(s, args)
	case "import":
		return importTask(s, args)
	case "validate":
		return validate(s, args)
	}
	return fmt.Errorf("unknown command %q, see: taskmer help", command)
}

// currentVersion also works for a program built with "go install".
func currentVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok && version == "dev" && strings.HasPrefix(info.Main.Version, "v") {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return version
}

func interactive() bool {
	return term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd())
}

// parse reads flags placed before or after the arguments.
func parse(fs *flag.FlagSet, args []string, least, most int) ([]string, error) {
	fs.SetOutput(io.Discard)
	var rest []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, fmt.Errorf("%w, see: taskmer help", err)
		}
		if fs.NArg() == 0 {
			break
		}
		rest, args = append(rest, fs.Arg(0)), fs.Args()[1:]
	}
	if len(rest) < least || len(rest) > most {
		return nil, fmt.Errorf("wrong number of arguments for %s, see: taskmer help", fs.Name())
	}
	return rest, nil
}

type settings map[string]string

func (s settings) String() string { return "" }
func (s settings) Set(v string) error {
	k, v, ok := strings.Cut(v, "=")
	if !ok {
		return errors.New("use NAME=VALUE")
	}
	s[k] = v
	return nil
}

func runTask(s *store.Store, args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	set := settings{}
	fs.Var(set, "set", "")
	detach := fs.Bool("detach", false, "")
	names, err := parse(fs, args, 1, 1)
	if err != nil {
		return err
	}
	p, err := s.Project(names[0])
	if err != nil {
		return err
	}
	if p.Err != nil {
		return fmt.Errorf("%s has errors:\n%w", p.ID, p.Err)
	}
	r, err := s.NewRun(p, set)
	if err != nil {
		return err
	}
	if err := runner.Start(r); err != nil {
		return err
	}
	if *detach || !interactive() {
		fmt.Println(r.ID)
		return nil
	}
	return watch(r)
}

func watch(r *store.Run) error {
	st, err := ui.Watch(r)
	if err != nil {
		return err
	}
	switch st.Status {
	case store.Running:
		what := "keeps running"
		if st.NeedsUser() {
			what = "is waiting for you"
		}
		fmt.Printf("%s %s. To see it again: taskmer attach %s\n", r.Meta.Project, what, r.Meta.Project)
		return nil
	case store.OK:
		return nil
	}
	fmt.Printf("%s: %s. Full log: %s/%s\n", r.Meta.Project, st.Status, r.Dir, store.LogFile)
	return errSilent
}

func attach(s *store.Store, args []string) error {
	names, err := parse(flag.NewFlagSet("attach", flag.ContinueOnError), args, 0, 1)
	if err != nil {
		return err
	}
	r, err := s.FindRun(strings.Join(names, ""))
	if err != nil {
		return err
	}
	if !interactive() {
		return errors.New("attach needs a terminal, the log is in " + r.Dir)
	}
	return watch(r)
}

func ps(s *store.Store, args []string) error {
	fs := flag.NewFlagSet("ps", flag.ContinueOnError)
	all := fs.Bool("a", false, "")
	if _, err := parse(fs, args, 0, 0); err != nil {
		return err
	}
	list := s.Active
	if *all {
		list = s.Runs
	}
	runs, err := list()
	if err != nil {
		return err
	}
	if len(runs) == 0 {
		fmt.Println("No task is running.")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "RUN\tSTATUS\tSTEP\tDONE\tTIME")
	for _, r := range runs {
		st := store.NewFollower(r).State()
		fmt.Fprintf(w, "%s\t%s\t%s\t%d%%\t%s\n", r.ID, st.Label(), text.Line(r.Task.Steps[st.Current].Name),
			st.Percent(r.Task), st.Elapsed().Round(time.Second))
	}
	return w.Flush()
}

func stop(s *store.Store, args []string) error {
	names, err := parse(flag.NewFlagSet("stop", flag.ContinueOnError), args, 1, 1)
	if err != nil {
		return err
	}
	r, err := s.FindRun(names[0])
	if err != nil {
		return err
	}
	if err := r.Cancel(); err != nil {
		return err
	}
	for end := time.Now().Add(20 * time.Second); r.Alive(); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(end) {
			return errors.New("the task was asked to stop, but is still ending")
		}
	}
	fmt.Println(r.ID, store.NewFollower(r).State().Status)
	return nil
}

func edit(s *store.Store, args []string) error {
	names, err := parse(flag.NewFlagSet("edit", flag.ContinueOnError), args, 1, 1)
	if err != nil {
		return err
	}
	p, err := s.Project(names[0])
	if err != nil {
		return err
	}
	if !interactive() {
		return errors.New("edit needs a terminal")
	}
	return ui.Edit(s, p)
}

func importTask(s *store.Store, args []string) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	name := fs.String("name", "", "")
	which := fs.String("task", "", "")
	yes := fs.Bool("yes", false, "")
	names, err := parse(fs, args, 1, 1)
	if err != nil {
		return err
	}
	var res *importer.Result
	if importer.IsURL(names[0]) {
		res, err = importer.Get(context.Background(), names[0])
	} else {
		f := importer.Found{Name: names[0]}
		if f.Src, err = store.ReadFile(names[0]); err == nil {
			f.Task, f.Err = task.Parse(f.Src)
		}
		res = &importer.Result{Tasks: []importer.Found{f}}
	}
	if err != nil {
		return err
	}
	defer res.Close()
	found := res.Tasks[0]
	if i := slices.IndexFunc(res.Tasks, func(f importer.Found) bool { return f.Name == *which }); i >= 0 {
		found = res.Tasks[i]
	} else if len(res.Tasks) > 1 || *which != "" {
		fmt.Println("Tasks in this repository:")
		for _, f := range res.Tasks {
			fmt.Println("  " + text.Line(f.Name))
		}
		return errors.New("choose one with --task")
	}
	if found.Err != nil {
		return fmt.Errorf("the task has errors:\n%w", found.Err)
	}
	if *name == "" {
		*name = found.ID(names[0])
	}
	if err := store.CheckID(*name); err != nil {
		return fmt.Errorf("choose a name with --name: %w", err)
	}
	if s.Exists(*name) {
		return fmt.Errorf("a task called %q already exists, choose another name with --name", *name)
	}
	for _, l := range found.Review() {
		fmt.Println(l.Text)
	}
	if !*yes {
		if !interactive() {
			return errors.New("not saved: read the commands above and use --yes to accept them")
		}
		fmt.Printf("\nOnly save it if you trust what it runs. Save as %s? [y/N] ", *name)
		answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			fmt.Println("Not saved.")
			return nil
		}
	}
	p, err := found.Save(s, *name)
	if err != nil {
		return err
	}
	fmt.Printf("\nSaved in %s. To start it: taskmer run %s\n", p.Dir, p.ID)
	return nil
}

func validate(s *store.Store, args []string) error {
	names, err := parse(flag.NewFlagSet("validate", flag.ContinueOnError), args, 1, 1)
	if err != nil {
		return err
	}
	if strings.ContainsAny(names[0], "/") || strings.HasSuffix(names[0], ".json") {
		src, err := store.ReadFile(names[0])
		if err != nil {
			return err
		}
		if _, err := task.Parse(src); err != nil {
			return err
		}
	} else if p, err := s.Project(names[0]); err != nil {
		return err
	} else if p.Err != nil {
		return p.Err
	}
	fmt.Println("valid")
	return nil
}
