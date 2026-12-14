package task

import "embed"

//go:embed templates/*.json
var templates embed.FS

// Builtin returns a template shipped with Taskmer: default, android-build or
// scratch. It panics on any other name.
func Builtin(name string) []byte {
	b, err := templates.ReadFile("templates/" + name + ".json")
	if err != nil {
		panic(err)
	}
	return b
}

// DefaultLayout is the screen used by tasks that do not define one.
func DefaultLayout() *Node {
	return &Node{Columns: []Node{
		{Widget: "logs"},
		{Width: Size{Value: 34}, Rows: []Node{
			{Widget: "steps"},
			{Widget: "system", Height: Size{Value: 2}},
		}},
	}}
}
