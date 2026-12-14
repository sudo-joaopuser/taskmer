package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sudo-joaopuser/taskmer/internal/task"
)

// guide fills the right side when no file is open.
var guide = []string{
	"",
	"  No file is open.",
	"",
	"  Choose a file on the right and press Enter.",
	"",
	"  task-init.json   the task: steps, options and screen",
	"  other files      scripts and data your steps use",
	"",
	"  n   new file, for example scripts/upload.sh",
	"  N   new folder",
	"",
	"  To use a script in a step:",
	"  \"run\": \"./scripts/upload.sh\"",
	"",
	"  F1 explains everything.",
}

var helpText = strings.Split(`
THE TWO SIDES
  Left: the real Vim. Right: the files of your task.
  F2 or Ctrl+T changes side. F1 to F10 work on both.

FILES
  Enter open or fold      n new file      N new folder
  r rename                d delete        q exit
  New files go in the selected folder. You can type a path: scripts/upload.sh
  Files ending in .sh are created ready to run.
  *  the file is open     [+] it has changes that were not saved

VIM IN ONE MINUTE
  i        start typing              Esc   stop typing
  :w       save                      :q    close the file
  :wq      save and close            :q!   close without saving
  u        undo                      Ctrl+R  redo
  /word    search                    dd    delete the line
  yy       copy the line             p     paste it below

CHECK AND RUN
  Every time you save, the line above the keys tells if there is something wrong
  in task-init.json or in your .sh files, and in which line.
  F3 shows your screen with sample data. Nothing runs.
  F5 starts the task. It keeps running if you leave.

TASK-INIT.JSON
  version   always 1
  name      name of the task
  cwd       folder where the steps run. Without it, the folder of the task
  env       variables for the steps: { "USE_CCACHE": "1" }
  inputs    options asked before starting. Each one becomes a variable
            { "id": "MODE", "type": "select", "options": ["fast", "full"] }
            types: text, select, toggle (true or false)
  steps     what runs, in order. If one fails, the task stops
            name, run    required
            when         "UPLOAD", "!UPLOAD" or "MODE=full"
            progress     regex that finds the percentage: "\\[\\s*(\\d+)%"
            weight       how much it counts in the progress bar
            cwd, env     only for this step
            description  a line about it, shown while it runs
            control      gives you the terminal when the step ends: true, or
                         a text saying what to do: "Apply your patches"
                         A step can have only control, without run
            ask          a question with a menu, before the step runs. It gets
                         the chosen option in the variable, here $MODE:
                         { "id": "MODE", "text": "Clean before building?",
                           "warning": "It takes longer",
                           "options": ["Just build", "Clean and build"] }
                         It asks again each time the step runs
            retry        true: if it fails, the task stops and gives you the
                         terminal, to fix it and run it again. At the top of
                         the file, it is for every step

PICK CONTROL
  While a task runs, T lets you take the terminal:
  Go to the terminal of the step
                    the same one where it is running. You see it all, and what
                    you type goes to it, such as a password. Ctrl+C stops it
  Open another terminal
                    a new one, next to the running task. Ctrl+T changes between
                    the two. It closes when you leave. It does not have what
                    the step loaded, such as envsetup and lunch
  Stop this task    stops the step now. Later you go on, or run it again
  Wait finish       lets the step end and gives you the terminal before the next
  When a step asks for a password or an answer, the screen goes to its terminal
  by itself, and comes back after you answer.
  In the terminal, Ctrl+T (or the command exit) shows how to go on.
  What you type is not saved by Taskmer. A task that waits for you shows
  "needs you" in the menu and in taskmer ps.

SCREEN (ui)
  colors    `+strings.Join(task.ColorKeys, ", ")+`
            names like green or bright-red, or "#5f9ea0"
  layout    rows and columns, one inside the other, with widgets in them:
            `+strings.Join(task.Widgets, ", ")+`
            width and height: 8 or "30%". Without them, they share what is left
  info      "items": { "Device": "$DEVICE", "Time": "$elapsed" }
            also $step $status $percent $task $run $host
  command   shows the output of a command: "command": "df -h", "interval": 5
  disk      "path": "/home"           text   "text": "anything"
`, "\n")[1:]

// helpView draws the help from line top on, and returns the top it used.
func helpView(top, w, h int) (string, int) {
	f := newFrame(w, h, true)
	var lines []string
	for _, l := range helpText {
		if l != "" && l[0] != ' ' {
			lines = append(lines, base.bold("title", l))
			continue
		}
		for _, part := range wrap(l, f.main) {
			lines = append(lines, base.paint("text", part))
		}
	}
	top = max(min(top, len(lines)-f.rows), 0)
	end := min(top+f.rows, len(lines))
	return f.draw(page{title: "Help", lines: lines[top:end],
		keys: base.keys("↑↓", "read", "esc", "back") + base.paint("pending", fmt.Sprintf("   %d of %d", end, len(lines)))}), top
}

// helpScreen is the help opened from the menu.
type helpScreen struct{ top int }

func (s *helpScreen) init() tea.Cmd { return nil }

func (s *helpScreen) update(msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return nil
	}
	switch k.String() {
	case "up", "k":
		s.top--
	case "down", "j":
		s.top++
	case "pgup":
		s.top -= 10
	case "pgdown", "space":
		s.top += 10
	case "q", "esc", "enter":
		return pop
	}
	return nil
}

func (s *helpScreen) view(w, h int) (string, *tea.Cursor) {
	out, top := helpView(s.top, w, h)
	s.top = top
	return out, nil
}
