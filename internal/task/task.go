// Package task reads and validates task-init.json files.
package task

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// FileName is the file that describes a task inside its project folder.
const FileName = "task-init.json"

// Task is the content of a task-init.json file.
type Task struct {
	Version     int               `json:"version"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Cwd         string            `json:"cwd"`
	Retry       bool              `json:"retry"` // Step.Retry for every step
	Env         map[string]string `json:"env"`
	Inputs      []Input           `json:"inputs"`
	Steps       []Step            `json:"steps"`
	UI          UI                `json:"ui"`
}

// Input is an option the user can change before the task starts.
type Input struct {
	ID      string   `json:"id"`
	Label   string   `json:"label"`
	Type    string   `json:"type"` // text, select or toggle
	Options []string `json:"options"`
	Default any      `json:"default"`
}

// Step is one command of the task. Steps run in order.
type Step struct {
	Name     string            `json:"name"`
	About    string            `json:"description"`
	Run      string            `json:"run"`
	Ask      *Ask              `json:"ask"` // a question to answer before it runs
	Control  Control           `json:"control"`
	Retry    bool              `json:"retry"` // when it fails, let the user fix it and try again
	Cwd      string            `json:"cwd"`
	Env      map[string]string `json:"env"`
	When     string            `json:"when"`
	Weight   float64           `json:"weight"`
	Progress string            `json:"progress"`
}

// Ask is a question with a few answers to choose from. The step gets the chosen
// one in the variable ID.
type Ask struct {
	ID      string   `json:"id"`
	Text    string   `json:"text"`
	Warning string   `json:"warning"`
	Options []string `json:"options"`
}

// Control hands the terminal to the user after a step. In the file it is true,
// or the text that says what there is to do.
type Control struct {
	On   bool
	Text string
}

// UnmarshalJSON accepts true, false and text.
func (c *Control) UnmarshalJSON(b []byte) error {
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	switch v := v.(type) {
	case bool:
		c.On = v
	case string:
		c.On, c.Text = true, v
	default:
		return fmt.Errorf("must be true or the text to show, like \"Apply your patches\"")
	}
	return nil
}

// UI describes the screen shown while the task runs.
type UI struct {
	Colors map[string]string `json:"colors"`
	Layout *Node             `json:"layout"`
}

// Node is either a container (rows or columns) or a widget.
type Node struct {
	Rows     []Node  `json:"rows"`
	Columns  []Node  `json:"columns"`
	Widget   string  `json:"widget"`
	Title    string  `json:"title"`
	Width    Size    `json:"width"`
	Height   Size    `json:"height"`
	Items    Items   `json:"items"`    // info
	Text     string  `json:"text"`     // text
	Path     string  `json:"path"`     // disk
	Command  string  `json:"command"`  // command
	Interval float64 `json:"interval"` // command, in seconds
}

// Size is a number of cells or a percentage. The zero value means "the rest".
type Size struct {
	Value   int
	Percent bool
}

// UnmarshalJSON accepts 8 and "72%".
func (s *Size) UnmarshalJSON(b []byte) error {
	text := string(b)
	if strings.HasPrefix(text, `"`) {
		if err := json.Unmarshal(b, &text); err != nil {
			return err
		}
		num, ok := strings.CutSuffix(text, "%")
		if !ok {
			return fmt.Errorf("must be a number or a percentage like \"50%%\"")
		}
		text, s.Percent = num, true
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 1 || (s.Percent && n > 100) {
		return fmt.Errorf("must be a number or a percentage like \"50%%\"")
	}
	s.Value = n
	return nil
}

// Item is a label and its value.
type Item struct{ Label, Value string }

// Items is a JSON object that keeps the order it was written in.
type Items []Item

// UnmarshalJSON decodes an object of strings.
func (it *Items) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return fmt.Errorf("must be an object")
	}
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return err
		}
		var v string
		if err := dec.Decode(&v); err != nil {
			return fmt.Errorf("every value must be a string")
		}
		*it = append(*it, Item{key.(string), v})
	}
	return nil
}

// Title is the name shown for an input.
func (in Input) Title() string {
	if in.Label != "" {
		return in.Label
	}
	return in.ID
}

// DefaultValue is the initial value of an input, as steps will see it.
func (in Input) DefaultValue() string {
	switch v := in.Default.(type) {
	case string:
		return v
	case bool:
		return strconv.FormatBool(v)
	}
	switch in.Type {
	case "toggle":
		return "false"
	case "select":
		if len(in.Options) > 0 {
			return in.Options[0]
		}
	}
	return ""
}

// Check reports whether v can be used as the value of the input.
func (in Input) Check(v string) error {
	switch in.Type {
	case "toggle":
		if v != "true" && v != "false" {
			return fmt.Errorf("%s must be true or false", in.ID)
		}
	case "select":
		for _, o := range in.Options {
			if o == v {
				return nil
			}
		}
		return fmt.Errorf("%s must be one of: %s", in.ID, strings.Join(in.Options, ", "))
	}
	if strings.ContainsRune(v, 0) {
		return fmt.Errorf("%s contains an invalid character", in.ID)
	}
	return nil
}

// Values returns the value of every input, using set over the defaults.
func (t *Task) Values(set map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for _, in := range t.Inputs {
		v, ok := set[in.ID]
		if !ok {
			v = in.DefaultValue()
		}
		if err := in.Check(v); err != nil {
			return nil, err
		}
		out[in.ID] = v
	}
	for id := range set {
		if _, ok := out[id]; !ok {
			return nil, fmt.Errorf("this task has no input called %q", id)
		}
	}
	return out, nil
}

// Enabled reports whether the step runs with the given input values.
// The condition is "ID", "!ID" or "ID=value".
func (s Step) Enabled(values map[string]string) bool {
	if s.When == "" {
		return true
	}
	if id, want, ok := strings.Cut(s.When, "="); ok {
		return values[id] == want
	}
	if id, ok := strings.CutPrefix(s.When, "!"); ok {
		return values[id] != "true"
	}
	return values[s.When] == "true"
}

// EffectiveWeight is how much the step counts in the progress bar.
func (s Step) EffectiveWeight() float64 {
	if s.Weight > 0 {
		return s.Weight
	}
	return 1
}
