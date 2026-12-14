package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sudo-joaopuser/taskmer/internal/task"
)

// Status of a run or of one of its steps.
type Status string

// Possible values of Status.
const (
	Pending     Status = "pending"
	Running     Status = "running"
	OK          Status = "ok"
	Failed      Status = "failed"
	Skipped     Status = "skipped"
	Stopped     Status = "stopped" // by the user, to take the terminal
	Canceled    Status = "canceled"
	Interrupted Status = "interrupted" // the runner died, e.g. after a reboot
)

// Over reports whether the run has ended, one way or another.
func (s Status) Over() bool { return s != Pending && s != Running }

// Event is one line of events.jsonl.
type Event struct {
	Time   int64  `json:"t"` // milliseconds
	Kind   string `json:"e"` // start, step, progress, input, ask, pick, control or end
	PID    int    `json:"pid,omitempty"`
	Step   int    `json:"i"`
	Status Status `json:"status,omitempty"`
	Pct    int    `json:"pct,omitempty"`
	Msg    string `json:"msg,omitempty"`
	Pos    int64  `json:"pos,omitempty"` // where the step starts in the log
	N      int    `json:"n,omitempty"`   // number of the terminal session or of the question
}

// StepState is how one step is going.
type StepState struct {
	Status     Status
	Pct        int // -1 when the step has not reported progress
	Start, End time.Time
	Msg        string
	Pos        int64 // where its output starts in the log
}

// Control is the pause in which the user has the terminal.
type Control struct {
	Step    int    // the step it comes after
	Text    string // what there is to do, from the task
	Shell   bool   // a terminal is open
	Session int    // its number, for ShellFile
}

// Question is what a step asks before it runs.
type Question struct {
	Step int
	N    int // its number, as the same step can ask again
}

// ShellFile is where a terminal session is shown from. It is kept apart from
// the log of the task.
func (r *Run) ShellFile(session int) string {
	return filepath.Join(r.Dir, fmt.Sprintf("terminal-%d.raw", session))
}

// LogPath is the log of the task.
func (r *Run) LogPath() string { return filepath.Join(r.Dir, LogFile) }

// State is how a run is going.
type State struct {
	Status     Status
	PID        int
	Start, End time.Time
	Steps      []StepState
	Current    int       // the running step, or the last one that ran
	Waiting    string    // "password" or "input" when the step waits for the user
	Ask        *Question // not nil while the step waits for a choice
	Picked     bool      // the user gets the terminal when the step ends
	Control    *Control  // not nil while the user has the terminal
}

// NeedsUser reports whether the run is stopped until someone does something.
func (s State) NeedsUser() bool {
	return s.Status == Running && (s.Waiting != "" || s.Ask != nil || s.Control != nil)
}

// Label is the status in words.
func (s State) Label() string {
	if s.NeedsUser() {
		return "needs you"
	}
	return string(s.Status)
}

// Elapsed is how long the run has taken.
func (s State) Elapsed() time.Duration {
	switch {
	case s.Start.IsZero():
		return 0
	case !s.End.IsZero():
		return s.End.Sub(s.Start)
	}
	return time.Since(s.Start)
}

// Percent is the overall progress, following the weight of each step.
func (s State) Percent(t *task.Task) int {
	if s.Status == OK {
		return 100
	}
	var total, done float64
	for i, st := range s.Steps {
		w := t.Steps[i].EffectiveWeight()
		switch st.Status {
		case Skipped:
			continue
		case OK:
			done += w
		case Stopped, Failed:
			if i < s.Current { // the user chose to go on
				done += w
			} else {
				done += w * float64(max(st.Pct, 0)) / 100
			}
		default:
			done += w * float64(max(st.Pct, 0)) / 100
		}
		total += w
	}
	if total == 0 {
		return 0
	}
	return min(int(done*100/total), 99)
}

// Follower reads a run as it happens. It only reads files, so any number of
// screens can follow the same run.
type Follower struct {
	run       *Run
	state     State
	eventsPos int64
	eventsBuf []byte
	logPos    int64
	logBuf    []byte
	skipLine  bool
}

// maxBacklog is how much log a screen catches up on. The file has the rest.
const maxBacklog = 4 << 20

// NewFollower starts following a run from its first event.
func NewFollower(r *Run) *Follower {
	return &Follower{run: r, state: InitialState(r.Task, r.Meta.Values)}
}

// InitialState is the state of a task that has not started.
func InitialState(t *task.Task, values map[string]string) State {
	st := State{Status: Pending, Steps: make([]StepState, len(t.Steps))}
	for i, s := range t.Steps {
		st.Steps[i] = StepState{Status: Pending, Pct: -1}
		if !s.Enabled(values) {
			st.Steps[i].Status = Skipped
		}
	}
	return st
}

// State reads new events and returns the updated state.
func (f *Follower) State() State {
	// Ask about the lock before reading: if the runner was already gone, the
	// events read next are all there will ever be.
	alive := f.run.Alive()
	for {
		b := readAt(filepath.Join(f.run.Dir, EventsFile), f.eventsPos, 1<<20)
		if len(b) == 0 {
			break
		}
		f.eventsPos += int64(len(b))
		f.eventsBuf = append(f.eventsBuf, b...)
	}
	for {
		line, rest, ok := bytes.Cut(f.eventsBuf, []byte("\n"))
		if !ok {
			break
		}
		f.eventsBuf = rest
		var e Event
		if json.Unmarshal(line, &e) == nil {
			f.apply(e)
		}
	}
	if !alive && f.state.Status == Running {
		f.state.Status, f.state.End = Interrupted, f.lastActivity()
		f.state.Waiting, f.state.Ask, f.state.Picked, f.state.Control = "", nil, false, nil
		if st := &f.state.Steps[f.state.Current]; st.Status == Running {
			st.Status, st.End = Interrupted, f.state.End
		}
	}
	out := f.state
	out.Steps = append([]StepState(nil), f.state.Steps...)
	if f.state.Control != nil {
		c := *f.state.Control
		out.Control = &c
	}
	return out
}

func (f *Follower) lastActivity() time.Time {
	last := f.state.Start
	for _, name := range []string{EventsFile, LogFile} {
		if st, err := os.Stat(filepath.Join(f.run.Dir, name)); err == nil && st.ModTime().After(last) {
			last = st.ModTime()
		}
	}
	return last
}

func (f *Follower) apply(e Event) {
	at := time.UnixMilli(e.Time)
	switch e.Kind {
	case "start":
		f.state.Status, f.state.PID, f.state.Start = Running, e.PID, at
	case "end":
		f.state.Status, f.state.End = e.Status, at
		f.state.Waiting, f.state.Ask, f.state.Picked, f.state.Control = "", nil, false, nil
	case "input":
		f.state.Waiting = e.Msg
	case "ask":
		f.state.Ask = nil
		if e.Status == Pending && e.Step >= 0 && e.Step < len(f.state.Steps) {
			f.state.Ask = &Question{Step: e.Step, N: e.N}
		}
	case "pick":
		f.state.Picked = e.Status == Pending
	case "control":
		if e.Status == OK {
			f.state.Control = nil
			return
		}
		f.state.Control = &Control{Step: e.Step, Text: e.Msg, Shell: e.Status == Running, Session: e.N}
	case "step", "progress":
		if e.Step < 0 || e.Step >= len(f.state.Steps) {
			return
		}
		st := &f.state.Steps[e.Step]
		if e.Kind == "progress" {
			st.Pct = min(max(e.Pct, 0), 100)
			return
		}
		st.Status, st.Msg = e.Status, e.Msg
		f.state.Waiting, f.state.Ask = "", nil
		switch e.Status {
		case Running:
			st.Start, f.state.Current = at, e.Step
			st.End, st.Pct, st.Pos = time.Time{}, -1, e.Pos
		case Skipped:
		default:
			st.End = at
		}
	}
}

// LogPos is how much of the log was already returned by Log.
func (f *Follower) LogPos() int64 { return f.logPos }

// Log returns the complete lines written since the last call, and the
// unfinished line at the end, if any.
func (f *Follower) Log() (lines []string, partial string) {
	path := filepath.Join(f.run.Dir, LogFile)
	if st, err := os.Stat(path); err == nil && st.Size()-f.logPos > maxBacklog {
		f.logPos, f.logBuf, f.skipLine = st.Size()-maxBacklog, nil, true
	}
	b := readAt(path, f.logPos, maxBacklog)
	f.logPos += int64(len(b))
	f.logBuf = append(f.logBuf, b...)
	if end := bytes.LastIndexByte(f.logBuf, '\n'); end >= 0 {
		lines = strings.Split(string(f.logBuf[:end]), "\n")
		f.logBuf = append([]byte(nil), f.logBuf[end+1:]...)
		if f.skipLine { // the first line was cut in half
			lines, f.skipLine = lines[1:], false
		}
	}
	const longest = 64 << 10
	if len(f.logBuf) > longest {
		f.logBuf = append([]byte(nil), f.logBuf[len(f.logBuf)-longest:]...)
	}
	if f.skipLine {
		return lines, ""
	}
	return lines, string(f.logBuf)
}

func readAt(path string, off, limit int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, _ := io.ReadAll(io.NewSectionReader(f, off, limit))
	return b
}
