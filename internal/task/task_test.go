package task

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuiltinTemplatesAreValid(t *testing.T) {
	for _, name := range []string{"default", "android-build", "scratch"} {
		if _, err := Parse(Builtin(name)); err != nil {
			t.Errorf("%s:\n%v", name, err)
		}
	}
	if n := len(DefaultLayout().Columns); n != 2 {
		t.Errorf("default layout has %d columns", n)
	}
}

func TestProblemsPointAtTheRightLine(t *testing.T) {
	step := `"steps": [{"name":"a","run":"b"}]`
	for name, c := range map[string]struct{ src, want string }{
		"empty":          {"", "line 1: the file is empty"},
		"syntax":         {"{\n  \"version\": 1,\n  \"name\" \"x\"\n}", "line 3: invalid JSON"},
		"trailing comma": {"{\n  \"version\": 1,\n}", "line 3: invalid JSON"},
		"missing run":    {"{\n\"version\": 1, \"name\": \"x\",\n\"steps\": [\n{\"name\":\"a\",\"run\":\"b\"},\n{\"name\":\"c\"}\n]}", "line 5: steps[1].run is required"},
		"typo":           {"{\n\"version\": 1, \"name\": \"x\",\n\"stesp\": []}", `line 3: unknown field "stesp", did you mean "steps"?`},
		"wrong case":     {"{\"version\":1,\"Name\":\"x\"," + step + "}", `unknown field "Name", did you mean "name"?`},
		"repeated":       {"{\"version\":1,\"name\":\"x\",\n\"name\":\"y\"," + step + "}", "line 2: name is repeated"},
		"wrong type":     {"{\"version\":1,\"name\":\n5," + step + "}", "line 2: name must be text in quotes"},
		"null name":      {"{\"version\":1,\"name\":null," + step + "}", "name must be text in quotes"},
		"steps object":   {`{"version":1,"name":"x","steps":{}}`, "steps must be a list"},
		"no steps":       {`{"version":1,"name":"x","steps":[]}`, "needs at least one step"},
		"version":        {`{"version":2,"name":"x",` + step + `}`, "version is required and must be 1"},
		"not object":     {`[]`, "the file must be an object"},
		"bad env":        {`{"version":1,"name":"x","env":{"A B":"1"},` + step + `}`, "not a valid variable name"},
		"reserved input": {`{"version":1,"name":"x","inputs":[{"id":"TASKMER_X","type":"text"}],` + step + `}`, "cannot start with TASKMER_"},
		"select default": {`{"version":1,"name":"x","inputs":[{"id":"A","type":"select","options":["x"],"default":"y"}],` + step + `}`, "A must be one of: x"},
		"toggle default": {`{"version":1,"name":"x","inputs":[{"id":"A","type":"toggle","default":"true"}],` + step + `}`, "must be true or false"},
		"when unknown":   {`{"version":1,"name":"x","steps":[{"name":"a","run":"b","when":"NOPE"}]}`, `no input called "NOPE"`},
		"regex":          {`{"version":1,"name":"x","steps":[{"name":"a","run":"b","progress":"("}]}`, "not a valid regex"},
		"regex group":    {`{"version":1,"name":"x","steps":[{"name":"a","run":"b","progress":"\\d+%"}]}`, "needs a group"},
		"widget":         {`{"version":1,"name":"x",` + step + `,"ui":{"layout":{"rows":[{"widget":"gpu"}]}}}`, "ui.layout.rows[0].widget must be one of"},
		"two kinds":      {`{"version":1,"name":"x",` + step + `,"ui":{"layout":{"rows":[],"widget":"cpu"}}}`, "exactly one of"},
		"command":        {`{"version":1,"name":"x",` + step + `,"ui":{"layout":{"widget":"command"}}}`, "command is required"},
		"size":           {`{"version":1,"name":"x",` + step + `,"ui":{"layout":{"widget":"cpu","width":"120%"}}}`, "ui.layout.width must be a number or a percentage"},
		"color":          {`{"version":1,"name":"x",` + step + `,"ui":{"colors":{"accent":"blurple"}}}`, "is not a color"},
	} {
		_, err := Parse([]byte(c.src))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
	}
	deep := strings.Repeat("[", 5000) + strings.Repeat("]", 5000)
	if _, err := Parse([]byte(deep)); err == nil {
		t.Error("deep nesting accepted")
	}
}

func TestParseKeepsOrderAndSizes(t *testing.T) {
	tk, err := Parse([]byte("\xef\xbb\xbf" + `{"version":1,"name":"x","steps":[{"name":"a","run":"b"}],
		"ui":{"layout":{"columns":[{"widget":"info","width":"30%","items":{"Z":"1","A":"2","M":"3"}},{"widget":"cpu","width":12}]}}}`))
	if err != nil {
		t.Fatal(err)
	}
	col := tk.UI.Layout.Columns
	if got := col[0].Items; len(got) != 3 || got[0].Label != "Z" || got[2].Label != "M" {
		t.Errorf("items = %v", got)
	}
	if col[0].Width != (Size{30, true}) || col[1].Width != (Size{12, false}) {
		t.Errorf("widths = %v %v", col[0].Width, col[1].Width)
	}
}

func TestRenameKeepsFormatting(t *testing.T) {
	src := "{\n  \"version\": 1, \"steps\": [{\"name\": \"a\", \"run\": \"b\"}],\n  \"name\" : \"o\\\"ld\",\n  \"cwd\": \"/x\"\n}\n"
	got, err := Rename([]byte(src), `new "one"`)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(src, `"o\"ld"`, `"new \"one\""`, 1)
	if string(got) != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if !json.Valid(got) {
		t.Error("not valid JSON")
	}
}

func TestValuesAndWhen(t *testing.T) {
	tk, err := Parse(Builtin("android-build"))
	if err != nil {
		t.Fatal(err)
	}
	v, err := tk.Values(map[string]string{"UPLOAD": "true"})
	if err != nil || v["VARIANT"] != "userdebug" || v["UPLOAD"] != "true" {
		t.Fatalf("%v %v", v, err)
	}
	for _, bad := range []map[string]string{{"NOPE": "1"}, {"VARIANT": "x"}, {"UPLOAD": "yes"}} {
		if _, err := tk.Values(bad); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	for when, want := range map[string]bool{"": true, "UPLOAD": true, "!UPLOAD": false, "SYNC": true, "VARIANT=user": false, "VARIANT=userdebug": true} {
		if got := (Step{When: when}).Enabled(v); got != want {
			t.Errorf("when %q = %v", when, got)
		}
	}
}
