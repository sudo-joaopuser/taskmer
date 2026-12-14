package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// controlFile is a named pipe that takes orders to the runner. Only the owner
// can write to it, and nothing that goes through it is saved.
const controlFile = "control"

// Command is an order to the runner.
type Command struct {
	Op   string `json:"op"`             // see the constants below
	Data []byte `json:"data,omitempty"` // OpKeys
	W    int    `json:"w,omitempty"`    // OpResize
	H    int    `json:"h,omitempty"`
	Q    int    `json:"q,omitempty"` // OpAnswer: the question, as in Question.N
	N    int    `json:"n,omitempty"` // OpAnswer: the option, from 0
}

// The orders a runner understands.
const (
	OpKeys     = "keys"   // type in the step or in the terminal
	OpResize   = "resize" // the size of the window where it is shown
	OpPickWait = "wait"   // hand over the terminal when the step ends
	OpPickStop = "stop"   // stop the step and hand over the terminal
	OpPickOff  = "off"    // forget OpPickWait
	OpShell    = "shell"  // open the terminal again
	OpNext     = "next"   // give the terminal back and go on
	OpRetry    = "retry"  // give the terminal back and repeat the step
	OpAnswer   = "answer" // choose an answer of the question of the step
)

// maxKeys keeps each order small enough to be written in one piece.
const maxKeys = 2048

func makeControl(dir string) error { return unix.Mkfifo(filepath.Join(dir, controlFile), 0o600) }

// Controls sends orders to a run.
type Controls struct{ f *os.File }

// Controls opens the way to the runner.
func (r *Run) Controls() (*Controls, error) {
	// Without a runner on the other side, this fails instead of waiting.
	f, err := os.OpenFile(filepath.Join(r.Dir, controlFile), os.O_WRONLY|unix.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ENXIO) {
		return nil, errors.New("this run does not take commands")
	}
	if err != nil {
		return nil, err
	}
	return &Controls{f}, nil
}

// Send delivers an order.
func (c *Controls) Send(cmd Command) error {
	for {
		part := cmd
		if len(cmd.Data) > maxKeys {
			part.Data, cmd.Data = cmd.Data[:maxKeys], cmd.Data[maxKeys:]
		} else {
			cmd.Data = nil
		}
		b, err := json.Marshal(part)
		if err != nil {
			return err
		}
		if _, err := c.f.Write(append(b, '\n')); err != nil {
			return fmt.Errorf("the task did not answer: %w", err)
		}
		if len(cmd.Data) == 0 {
			return nil
		}
	}
}

// Close ends the connection.
func (c *Controls) Close() { _ = c.f.Close() }

// Order sends a single order to a run.
func (r *Run) Order(op string) error { return r.Send(Command{Op: op}) }

// Send delivers a single command to a run.
func (r *Run) Send(cmd Command) error {
	c, err := r.Controls()
	if err != nil {
		return err
	}
	defer c.Close()
	return c.Send(cmd)
}

// Orders opens the runner's side. It is opened for writing too, so that it
// does not end when a screen closes.
func (r *Run) Orders() (*os.File, error) {
	return os.OpenFile(filepath.Join(r.Dir, controlFile), os.O_RDWR, 0)
}
