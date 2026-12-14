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
