// Package ui has the screens of Taskmer.
package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sudo-joaopuser/taskmer/internal/store"
)

// screen is one full-window view. Screens are stacked: leaving one shows the
// one below it.
type screen interface {
	init() tea.Cmd
	update(tea.Msg) tea.Cmd
	view(w, h int) (string, *tea.Cursor)
}

// grabber is a screen that wants every key, even Ctrl+C.
type grabber interface{ grabsKeys() bool }

type (
	pushMsg    struct{ s screen }
	replaceMsg struct{ s screen }
	popMsg     struct{}
	resumeMsg  struct{} // the screen is visible again
)

func push(s screen) tea.Cmd    { return func() tea.Msg { return pushMsg{s} } }
func replace(s screen) tea.Cmd { return func() tea.Msg { return replaceMsg{s} } }
func pop() tea.Msg             { return popMsg{} }

type app struct {
	stack []screen
	w, h  int
}

const minW, minH = 40, 12

func (a *app) top() screen { return a.stack[len(a.stack)-1] }

// Init implements tea.Model.
func (a *app) Init() tea.Cmd { return a.top().init() }

// Update implements tea.Model.
func (a *app) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	enter := func() tea.Cmd {
		return tea.Batch(a.top().update(tea.WindowSizeMsg{Width: a.w, Height: a.h}), a.top().init())
	}
	switch msg := msg.(type) {
	case pushMsg:
		a.stack = append(a.stack, msg.s)
		return a, enter()
	case replaceMsg:
		a.stack[len(a.stack)-1] = msg.s
		return a, enter()
	case popMsg:
		if len(a.stack) == 1 {
			return a, tea.Quit
		}
		a.stack = a.stack[:len(a.stack)-1]
		return a, a.top().update(resumeMsg{})
	case tea.KeyPressMsg, tea.PasteMsg:
		if k, ok := msg.(tea.KeyPressMsg); ok && k.String() == "ctrl+c" {
			if g, ok := a.top().(grabber); !ok || !g.grabsKeys() {
				return a, tea.Quit
			}
		}
		return a, a.top().update(msg)
	case tea.WindowSizeMsg:
		a.w, a.h = msg.Width, msg.Height
	}
	// Anything that is not typed goes to every screen, so that the ones below
	// keep receiving the news they asked for.
	var cmds []tea.Cmd
	for _, s := range a.stack {
		cmds = append(cmds, s.update(msg))
	}
	return a, tea.Batch(cmds...)
}

// View implements tea.Model.
func (a *app) View() tea.View {
	v := tea.NewView("")
	v.AltScreen = true
	v.WindowTitle = "Taskmer"
	switch {
	case a.w == 0:
	case a.w < minW || a.h < minH:
		v.SetContent("This window is too small for Taskmer.")
	default:
		content, cursor := a.top().view(a.w, a.h)
		v.SetContent(strings.TrimRight(content, "\n"))
		v.Cursor = cursor
	}
	return v
}

func start(s screen) error {
	_, err := tea.NewProgram(&app{stack: []screen{s}}).Run()
	return err
}

// Watch shows a run and returns how it was when the user left.
func Watch(r *store.Run) (store.State, error) {
	m := newMonitor(r)
	err := start(m)
	return store.NewFollower(r).State(), err
}
