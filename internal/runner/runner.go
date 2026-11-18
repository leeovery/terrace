// Package runner is the only code that starts a process.
package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/childenv"
)

// Command is one run of a binary.
type Command struct {
	// Dir is where it runs; "" for terrace's own directory. Where it's set,
	// the run's PWD names it, as a shell starting there would: a tool may
	// read its folder from PWD rather than asking the system.
	Dir string
	// Env is the whole environment the run gets, NAME=value each, and
	// nothing else: nil is an empty one. internal/childenv builds it.
	Env  []string
	Name string
	Args []string
}

// String is the command line, as a seeded fake reads it: the name and its
// arguments, space-separated.
func (c Command) String() string {
	return strings.Join(append([]string{c.Name}, c.Args...), " ")
}

// environ is the whole environment c's process gets: never nil, which
// os/exec reads as terrace's own.
func (c Command) environ() []string {
	if c.Dir == "" {
		return append([]string{}, c.Env...)
	}
	return childenv.With(c.Env, "PWD="+c.Dir)
}

// Result is what a run printed.
type Result struct {
	Stdout, Stderr []byte
}

// ErrNotFound is returned, wrapped, when the binary isn't on the PATH.
var ErrNotFound = errors.New("not found on the PATH")

// ExitError is a run that ended with a status other than 0.
type ExitError struct {
	Code int
	Err  error
}

// Error is the exit status, as os/exec words it.
func (e *ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

// Unwrap gives the run's own error, where there is one.
func (e *ExitError) Unwrap() error { return e.Err }

// Exec runs real processes. Each gets exactly its command's environment,
// PWD aside, and never the terminal: stdin is empty, and both output
// streams are captured. The binary is found on terrace's own PATH.
type Exec struct{}

// interruptGrace is how long a whole run has to end once its context ends
// and it's interrupted, before it's killed.
const interruptGrace = 5 * time.Second

// Run runs cmd and returns what it printed. A run that exits non-zero is an
// *ExitError, with what it printed kept in the Result. When ctx ends, the
// run gets an interrupt, then a kill if it hasn't ended within
// interruptGrace.
func (x Exec) Run(ctx context.Context, cmd Command) (Result, error) {
	c := exec.CommandContext(ctx, cmd.Name, cmd.Args...)
	c.Dir = cmd.Dir
	c.Env = cmd.environ()
	c.Cancel = func() error { return c.Process.Signal(os.Interrupt) }
	c.WaitDelay = interruptGrace
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	err := c.Run()
	res := Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	if err == nil {
		return res, nil
	}
	if ctx.Err() != nil {
		return res, fmt.Errorf("%s: %w", cmd.Name, errors.Join(ctx.Err(), err))
	}
	if errors.Is(err, exec.ErrNotFound) {
		return res, fmt.Errorf("%s: %w", cmd.Name, ErrNotFound)
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return res, &ExitError{Code: exit.ExitCode(), Err: err}
	}
	return res, fmt.Errorf("run %s: %w", cmd.Name, err)
}
