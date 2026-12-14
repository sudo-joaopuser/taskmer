package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Problem is something wrong in a task file.
type Problem struct {
	Line int
	Msg  string
}

func (p Problem) String() string { return fmt.Sprintf("line %d: %s", p.Line, p.Msg) }

// Problems is every problem of a file, in line order.
type Problems []Problem

func (ps Problems) Error() string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.String()
	}
	return strings.Join(out, "\n")
}

// maxDepth limits how deep a file can nest.
const maxDepth = 40

// node is a JSON value that remembers where it was written.
type node struct {
	start, end int // byte range of the value
	line       int
	value      any // string, json.Number, bool, nil, []*node or []field
}

type field struct {
	key string
	*node
}

func (n *node) get(key string) *node {
	fields, _ := n.value.([]field)
	for _, f := range fields {
		if f.key == key {
			return f.node
		}
	}
	return nil
}

type parser struct {
	src []byte
	dec *json.Decoder
}

func (p *parser) line(off int) int {
	return 1 + bytes.Count(p.src[:min(max(off, 0), len(p.src))], []byte("\n"))
}

func (p *parser) parse(depth int) (*node, error) {
	tok, err := p.dec.Token()
	if err != nil {
		return nil, err
	}
	return p.finish(tok, depth)
}

func (p *parser) finish(tok json.Token, depth int) (*node, error) {
	if depth > maxDepth {
		return nil, errors.New("nested too deep")
	}
	end := int(p.dec.InputOffset())
	n := &node{end: end, value: tok}
	d, isDelim := tok.(json.Delim)
	if !isDelim {
		// Walk back from the end of the token to its first byte.
		switch v := tok.(type) {
		case string:
			n.start = p.stringStart(end)
		case json.Number:
			n.start = end - len(v)
		case bool:
			n.start = end - len(strconv.FormatBool(v))
		default:
			n.start = end - len("null")
		}
		n.line = p.line(n.start)
		return n, nil
	}

	n.start = end - 1
	n.line = p.line(n.start)
	if d == '[' {
		items := []*node{}
		for p.dec.More() {
			c, err := p.parse(depth + 1)
			if err != nil {
				return nil, err
			}
			items = append(items, c)
		}
		n.value = items
	} else {
		fields := []field{}
		for p.dec.More() {
			key, err := p.dec.Token()
			if err != nil {
				return nil, err
			}
			c, err := p.parse(depth + 1)
			if err != nil {
				return nil, err
			}
			fields = append(fields, field{key.(string), c})
		}
		n.value = fields
	}
	if _, err := p.dec.Token(); err != nil { // closing delimiter
		return nil, err
	}
	n.end = int(p.dec.InputOffset())
	return n, nil
}

// stringStart finds the opening quote of the string literal ending at end.
func (p *parser) stringStart(end int) int {
	for i := end - 2; i >= 0; i-- {
		if p.src[i] != '"' {
			continue
		}
		slashes := 0
		for j := i - 1; j >= 0 && p.src[j] == '\\'; j-- {
			slashes++
		}
		if slashes%2 == 0 {
			return i
		}
	}
	return 0
}

func parseTree(src []byte) (*node, *Problem) {
	p := &parser{src: src, dec: json.NewDecoder(bytes.NewReader(src))}
	p.dec.UseNumber()
	// A whole-file check first gives better offsets for syntax errors.
	var any0 any
	if err := json.Unmarshal(src, &any0); err != nil {
		var se *json.SyntaxError
		if len(bytes.TrimSpace(src)) == 0 {
			return nil, &Problem{1, "the file is empty"}
		}
		if errors.As(err, &se) {
			return nil, &Problem{p.line(int(se.Offset) - 1), "invalid JSON: " + strings.TrimPrefix(se.Error(), "json: ")}
		}
		return nil, &Problem{1, "invalid JSON: " + err.Error()}
	}
	n, err := p.parse(0)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, &Problem{p.line(int(p.dec.InputOffset())), err.Error()}
	}
	return n, nil
}

// Parse reads a task file. The error, when there is one, is a Problems value.
func Parse(src []byte) (*Task, error) {
	src = bytes.TrimPrefix(src, []byte("\xef\xbb\xbf"))
	root, prob := parseTree(src)
	if prob != nil {
		return nil, Problems{*prob}
	}
	c := &checker{}
	c.shape(root, reflect.TypeFor[Task](), "")
	if len(c.problems) > 0 {
		return nil, c.sorted()
	}
	t := &Task{}
	if err := json.Unmarshal(src, t); err != nil {
		return nil, Problems{{1, err.Error()}}
	}
	c.rules(root, t)
	if len(c.problems) > 0 {
		return nil, c.sorted()
	}
	return t, nil
}

// Rename returns src with the top-level name replaced, keeping the formatting.
func Rename(src []byte, name string) ([]byte, error) {
	src = bytes.TrimPrefix(src, []byte("\xef\xbb\xbf"))
	root, prob := parseTree(src)
	if prob != nil {
		return nil, Problems{*prob}
	}
	n := root.get("name")
	if n == nil {
		return nil, Problems{{1, "name is required"}}
	}
	quoted, err := json.Marshal(name)
	if err != nil {
		return nil, err
	}
	return slices.Concat(src[:n.start], quoted, src[n.end:]), nil
}

type checker struct{ problems Problems }

func (c *checker) add(n *node, format string, args ...any) {
	c.problems = append(c.problems, Problem{n.line, fmt.Sprintf(format, args...)})
}

func (c *checker) sorted() Problems {
	sort.SliceStable(c.problems, func(i, j int) bool { return c.problems[i].Line < c.problems[j].Line })
	return c.problems
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func label(path string) string {
	if path == "" {
		return "the file"
	}
	return path
}

// shape compares the file with the Go types: unknown or repeated fields and
// values of the wrong type.
func (c *checker) shape(n *node, t reflect.Type, path string) {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if u, ok := reflect.New(t).Interface().(json.Unmarshaler); ok {
		raw, _ := json.Marshal(plain(n))
		if t == reflect.TypeFor[Items]() {
			raw = rawItems(n)
		}
		if err := u.UnmarshalJSON(raw); err != nil {
			c.add(n, "%s %s", label(path), err)
		}
		return
	}
	switch t.Kind() {
	case reflect.Struct:
		fields, ok := n.value.([]field)
		if !ok {
			c.add(n, "%s must be an object { }", label(path))
			return
		}
		known := map[string]reflect.Type{}
		for i := range t.NumField() {
			known[t.Field(i).Tag.Get("json")] = t.Field(i).Type
		}
		seen := map[string]bool{}
		for _, f := range fields {
			ft, ok := known[f.key]
			switch {
			case !ok:
				c.add(f.node, "unknown field %q%s", join(path, f.key), suggest(f.key, known))
			case seen[f.key]:
				c.add(f.node, "%s is repeated", join(path, f.key))
			default:
				c.shape(f.node, ft, join(path, f.key))
			}
			seen[f.key] = true
		}
	case reflect.Slice:
		items, ok := n.value.([]*node)
		if !ok {
			c.add(n, "%s must be a list [ ]", label(path))
			return
		}
		for i, it := range items {
			c.shape(it, t.Elem(), fmt.Sprintf("%s[%d]", path, i))
		}
	case reflect.Map:
		fields, ok := n.value.([]field)
		if !ok {
			c.add(n, "%s must be an object { }", label(path))
			return
		}
		for _, f := range fields {
			c.shape(f.node, t.Elem(), join(path, f.key))
		}
	case reflect.String:
		if _, ok := n.value.(string); !ok {
			c.add(n, "%s must be text in quotes", label(path))
		}
	case reflect.Bool:
		if _, ok := n.value.(bool); !ok {
			c.add(n, "%s must be true or false", label(path))
		}
	case reflect.Int, reflect.Float64:
		num, ok := n.value.(json.Number)
		if ok && t.Kind() == reflect.Int {
			_, err := strconv.Atoi(string(num))
			ok = err == nil
		} else if ok {
			_, err := num.Float64()
			ok = err == nil
		}
		if !ok {
			c.add(n, "%s must be a number", label(path))
		}
	}
}

// plain turns a scalar node back into a value that encoding/json can write.
func plain(n *node) any {
	switch n.value.(type) {
	case []field, []*node:
		return map[string]any{}
	}
	return n.value
}

func rawItems(n *node) []byte {
	fields, ok := n.value.([]field)
	if !ok {
		return []byte("0")
	}
	var b bytes.Buffer
	b.WriteByte('{')
	for i, f := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(f.key)
		v, _ := json.Marshal(plain(f.node))
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes()
}

// suggest proposes a known field that differs by a small typo.
func suggest(key string, known map[string]reflect.Type) string {
	best, dist := "", 3
	for k := range known {
		if d := distance(strings.ToLower(key), k); d < dist || (d == dist && best != "" && k < best) {
			best, dist = k, d
		}
	}
	if best == "" {
		return ""
	}
	return fmt.Sprintf(", did you mean %q?", best)
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := range len(a) {
		cur := make([]int, len(b)+1)
		cur[0] = i + 1
		for j := range len(b) {
			cost := 1
			if a[i] == b[j] {
				cost = 0
			}
			cur[j+1] = min(prev[j+1]+1, cur[j]+1, prev[j]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// rules checks what the types alone cannot express.
func (c *checker) rules(root *node, t *Task) {
	at := func(n *node, key string) *node {
		if f := n.get(key); f != nil {
			return f
		}
		return n
	}
	item := func(key string, i int) *node { return root.get(key).value.([]*node)[i] }

	if t.Version != 1 {
		c.add(at(root, "version"), "version is required and must be 1")
	}
	if strings.TrimSpace(t.Name) == "" {
		c.add(at(root, "name"), "name is required")
	}
	c.env(root.get("env"), "env")

	inputs := map[string]Input{}
	for i, in := range t.Inputs {
		n, path := item("inputs", i), fmt.Sprintf("inputs[%d]", i)
		switch {
		case !envName.MatchString(in.ID):
			c.add(at(n, "id"), "%s.id is required and can only have letters, numbers and _", path)
		case strings.HasPrefix(in.ID, "TASKMER_"):
			c.add(at(n, "id"), "%s.id cannot start with TASKMER_", path)
		case inputs[in.ID].ID != "":
			c.add(at(n, "id"), "%s.id %q is already used", path, in.ID)
		}
		inputs[in.ID] = in
		switch in.Type {
		case "select":
			if len(in.Options) == 0 {
				c.add(n, "%s.options is required for a select", path)
				continue
			}
		case "text", "toggle":
			if len(in.Options) > 0 {
				c.add(at(n, "options"), "%s.options only works with type select", path)
			}
		default:
			c.add(at(n, "type"), "%s.type must be text, select or toggle", path)
			continue
		}
		if in.Default != nil {
			_, isBool := in.Default.(bool)
			_, isText := in.Default.(string)
			if isBool != (in.Type == "toggle") || (!isBool && !isText) {
				want := "text in quotes"
				if in.Type == "toggle" {
					want = "true or false"
				}
				c.add(at(n, "default"), "%s.default must be %s", path, want)
			} else if err := in.Check(in.DefaultValue()); err != nil {
				c.add(at(n, "default"), "%s.default: %s", path, err)
			}
		}
	}

	if len(t.Steps) == 0 {
		c.add(at(root, "steps"), "steps is required and needs at least one step")
	}
	for i, s := range t.Steps {
		n, path := item("steps", i), fmt.Sprintf("steps[%d]", i)
		if strings.TrimSpace(s.Name) == "" {
			c.add(at(n, "name"), "%s.name is required", path)
		}
		if strings.TrimSpace(s.Run) == "" && !s.Control.On {
			c.add(at(n, "run"), "%s.run is required", path)
		}
		if s.Ask != nil {
			c.ask(n.get("ask"), path+".ask", s, inputs)
		}
		if n.get("weight") != nil && s.Weight <= 0 {
			c.add(at(n, "weight"), "%s.weight must be greater than 0", path)
		}
		if s.Progress != "" {
			if re, err := regexp.Compile(s.Progress); err != nil {
				c.add(at(n, "progress"), "%s.progress is not a valid regex: %s", path, err)
			} else if re.NumSubexp() < 1 {
				c.add(at(n, "progress"), `%s.progress needs a group around the number, like "(\\d+)%%"`, path)
			}
		}
		c.env(n.get("env"), path+".env")
		c.when(at(n, "when"), path, s.When, inputs)
	}

	if ui := root.get("ui"); ui != nil {
		if colors := ui.get("colors"); colors != nil {
			for _, f := range colors.value.([]field) {
				if !slices.Contains(ColorKeys, f.key) {
					c.add(f.node, "ui.colors.%s does not exist, use: %s", f.key, strings.Join(ColorKeys, ", "))
				} else if v := f.value.(string); !ValidColor(v) {
					c.add(f.node, "ui.colors.%s: %q is not a color, use a name like \"green\" or \"#5f9ea0\"", f.key, v)
				}
			}
		}
		if t.UI.Layout != nil {
			c.layout(ui.get("layout"), *t.UI.Layout, "ui.layout")
		}
	}
}

func (c *checker) ask(n *node, path string, s Step, inputs map[string]Input) {
	if strings.TrimSpace(s.Run) == "" {
		c.add(n, "%s needs a run, which gets the answer", path)
	}
	at := func(key string) *node {
		if f := n.get(key); f != nil {
			return f
		}
		return n
	}
	id := s.Ask.ID
	_, isInput := inputs[id]
	switch {
	case !envName.MatchString(id):
		c.add(at("id"), "%s.id is required and can only have letters, numbers and _", path)
	case strings.HasPrefix(id, "TASKMER_"):
		c.add(at("id"), "%s.id cannot start with TASKMER_", path)
	case isInput:
		c.add(at("id"), "%s.id %q is already used by an input", path, id)
	}
	if strings.TrimSpace(s.Ask.Text) == "" {
		c.add(at("text"), "%s.text is required, it is the question", path)
	}
	if len(s.Ask.Options) < 2 {
		c.add(at("options"), "%s.options needs at least two answers", path)
	}
	for i, o := range s.Ask.Options {
		switch {
		case strings.TrimSpace(o) == "" || strings.ContainsRune(o, 0):
			c.add(at("options"), "%s.options[%d] is empty or has an invalid character", path, i)
		case slices.Contains(s.Ask.Options[:i], o):
			c.add(at("options"), "%s.options[%d] is repeated", path, i)
		}
	}
}

func (c *checker) env(n *node, path string) {
	if n == nil {
		return
	}
	for _, f := range n.value.([]field) {
		if !envName.MatchString(f.key) {
			c.add(f.node, "%s: %q is not a valid variable name", path, f.key)
		} else if strings.ContainsRune(f.value.(string), 0) {
			c.add(f.node, "%s.%s contains an invalid character", path, f.key)
		}
	}
}

func (c *checker) when(n *node, path, when string, inputs map[string]Input) {
	if when == "" {
		return
	}
	id, value, isValue := strings.Cut(when, "=")
	if !isValue {
		id = strings.TrimPrefix(id, "!")
	}
	in, ok := inputs[id]
	switch {
	case !ok:
		c.add(n, "%s.when: there is no input called %q", path, id)
	case isValue:
		if err := in.Check(value); err != nil {
			c.add(n, "%s.when: %s", path, err)
		}
	case in.Type != "toggle":
		c.add(n, `%s.when: %s is not a toggle, use "%s=value"`, path, id, id)
	}
}

// Widgets are the panels a layout can use.
var Widgets = []string{"steps", "status", "progress", "logs", "info", "system", "cpu", "memory", "disk", "text", "command"}

func (c *checker) layout(n *node, v Node, path string) {
	kinds := 0
	for _, key := range []string{"rows", "columns", "widget"} {
		if n.get(key) != nil {
			kinds++
		}
	}
	if kinds != 1 {
		c.add(n, "%s needs exactly one of: rows, columns, widget", path)
		return
	}
	for _, g := range []struct {
		key   string
		nodes []Node
	}{{"rows", v.Rows}, {"columns", v.Columns}} {
		child := n.get(g.key)
		if child == nil {
			continue
		}
		if len(g.nodes) == 0 {
			c.add(child, "%s.%s cannot be empty", path, g.key)
		}
		for i, sub := range g.nodes {
			c.layout(child.value.([]*node)[i], sub, fmt.Sprintf("%s.%s[%d]", path, g.key, i))
		}
	}
	if w := n.get("widget"); w != nil {
		if !slices.Contains(Widgets, v.Widget) {
			c.add(w, "%s.widget must be one of: %s", path, strings.Join(Widgets, ", "))
		}
		if v.Widget == "command" && strings.TrimSpace(v.Command) == "" {
			c.add(n, "%s.command is required for the command widget", path)
		}
		for key, widget := range map[string]string{"items": "info", "text": "text", "path": "disk", "command": "command", "interval": "command"} {
			if f := n.get(key); f != nil && v.Widget != widget {
				c.add(f, "%s.%s only works with the %s widget", path, key, widget)
			}
		}
		if f := n.get("interval"); f != nil && v.Interval < 1 {
			c.add(f, "%s.interval must be at least 1 second", path)
		}
	}
}

// ColorKeys are the parts of the screen a task can color.
var ColorKeys = []string{"accent", "done", "active", "pending", "error", "warn", "border", "title", "text", "select"}

var (
	hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	// ColorNames maps color names to terminal palette numbers.
	ColorNames = map[string]string{
		"black": "0", "red": "1", "green": "2", "yellow": "3", "blue": "4", "magenta": "5", "cyan": "6", "white": "7",
		"gray": "8", "bright-red": "9", "bright-green": "10", "bright-yellow": "11", "bright-blue": "12",
		"bright-magenta": "13", "bright-cyan": "14", "bright-white": "15",
	}
)

// ValidColor accepts a name, "#rrggbb" or a palette number from 0 to 255.
func ValidColor(s string) bool {
	if _, ok := ColorNames[s]; ok || hexColor.MatchString(s) {
		return true
	}
	n, err := strconv.Atoi(s)
	return err == nil && n >= 0 && n <= 255 && strconv.Itoa(n) == s
}
