package task

import (
	"strings"
	"testing"
)

func TestControl(t *testing.T) {
	tk, err := Parse([]byte(`{"version":1,"name":"x","steps":[
	  {"name":"a","run":"b","control":true,"description":"d"},{"name":"b","control":"Do this"},{"name":"c","run":"x","control":false}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if s := tk.Steps; s[0].Control != (Control{On: true}) || s[0].About != "d" || s[1].Control != (Control{true, "Do this"}) || s[2].Control.On {
		t.Errorf("%+v", s)
	}
	for src, want := range map[string]string{
		`{"name":"a","run":"b","control":3}`:  "steps[0].control must be true or the text",
		`{"name":"a","run":"b","control":{}}`: "steps[0].control must be true or the text",
		`{"name":"a","control":false}`:        "steps[0].run is required",
	} {
		if _, err := Parse([]byte(`{"version":1,"name":"x","steps":[` + src + `]}`)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestRetryIsTrueOrFalse(t *testing.T) {
	_, err := Parse([]byte(`{"version":1,"name":"x","retry":"yes","steps":[{"name":"a","run":"b","retry":1}]}`))
	if err == nil || !strings.Contains(err.Error(), "retry must be true or false") || !strings.Contains(err.Error(), "steps[0].retry must be true or false") {
		t.Error(err)
	}
}

func TestAskIsChecked(t *testing.T) {
	_, err := Parse([]byte(`{"version":1,"name":"x","inputs":[{"id":"IN","type":"text"}],"steps":[
	  {"name":"a","run":"b","ask":{"id":"IN","options":["x","x"]}},
	  {"name":"b","control":true,"ask":{"id":"1","text":"?","options":["x"]}},
	  {"name":"c","run":"b","ask":{"id":"OK","text":"?","option":["x","y"]}}]}`))
	if err == nil || !strings.Contains(err.Error(), "did you mean \"options\"?") {
		t.Fatal(err)
	}
	_, err = Parse([]byte(`{"version":1,"name":"x","inputs":[{"id":"IN","type":"text"}],"steps":[
	  {"name":"a","run":"b","ask":{"id":"IN","options":["x","x"]}},
	  {"name":"b","control":true,"ask":{"id":"1","text":"?","options":["x"]}}]}`))
	for _, want := range []string{"already used by an input", "steps[0].ask.text is required", "options[1] is repeated", "steps[1].ask needs a run", "steps[1].ask.id is required", "at least two answers"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("no %q in: %v", want, err)
		}
	}
	if _, err = Parse([]byte(`{"version":1,"name":"x","steps":[{"name":"a","run":"b","ask":{"id":"OK","text":"?","options":["x","y"]}}]}`)); err != nil {
		t.Error(err)
	}
}
