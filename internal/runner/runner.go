// Package runner is the only code that starts a process.
package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/childenv"
	"github.com/leeovery/terrace/internal/errjoin"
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

// ErrNotStarted is returned, wrapped, for a run that never started: its
// context already ended, its binary not found, not one it may run, a
// folder it can't run in, or arguments past the system's limit. Nothing
// ran.
var ErrNotStarted = errors.New("not started")

// ErrUnfollowable is returned, wrapped, for a file a run can't stream
// through (Followable), and beside ErrNotStarted for a run given one, or
// one it can't watch: nothing ran.
var ErrUnfollowable = errors.New("a file a run can't stream through")

// ErrFollowFailed is returned, wrapped, for a run streamed through a file
// whose output couldn't be followed as it was written, or handed over:
// what its caller read of it may be short. It sits beside the run's own
// error, never inside an *ExitError's.
var ErrFollowFailed = errors.New("a run whose output couldn't be followed")

// ExitError is a run that ended with a status other than 0, or that a
// signal ended.
type ExitError struct {
	// Code is the run's exit status: -1 where a signal ended it.
	Code int
	Err  error
}

// Error is the exit status, as os/exec words it.
func (e *ExitError) Error() string { return fmt.Sprintf("exit status %d", e.Code) }

// Unwrap gives the run's own error, where there is one.
func (e *ExitError) Unwrap() error { return e.Err }

// BesideExit are the errors joined in err, a line apiece, each in its own
// words, but a run's *ExitError where it exited by itself, which what the
// child said of its failure explains. A signal's end is kept, in its own
// words, since nothing the child said explains it.
func BesideExit(err error) []string {
	if joined, ok := errjoin.Split(err); ok {
		var lines []string
		for _, b := range joined {
			lines = append(lines, BesideExit(b)...)
		}
		return lines
	}
	switch e := err.(type) { //nolint:errorlint // the exit itself: an error wrapping one says more than it
	case nil:
		return nil
	case *ExitError:
		return signalled(e)
	}
	return []string{err.Error()}
}

// signalled is the words of exit where a signal ended the run, and none
// where it exited by itself.
func signalled(exit *ExitError) []string {
	switch {
	case exit.Code >= 0:
		return nil
	case exit.Err != nil:
		return []string{exit.Err.Error()}
	}
	return []string{exit.Error()}
}

// Exec runs real processes. Each gets exactly its command's environment,
// PWD aside, and never the terminal: stdin is empty, both output streams
// are captured, and it runs in a session of its own, with no controlling
// terminal, so a child that opens /dev/tty to prompt fails at once rather
// than stopping until it's killed. The binary is found on terrace's own
// PATH.
type Exec struct{}

// interruptGrace is how long a whole run has to end once its context ends
// and it's interrupted, and what it leaves once it exits has to end once
// terminated, before they're killed.
const interruptGrace = 5 * time.Second

// Run runs cmd and returns what it printed. A run that exits non-zero is an
// *ExitError, with what it printed kept in the Result. It runs as Stream
// runs it, in a process group of its own, but with interruptGrace for
// Grace.
func (x Exec) Run(ctx context.Context, cmd Command) (Result, error) {
	var stdout, stderr bytes.Buffer
	_, err := x.run(ctx, cmd, pipes{stdout: &stdout, stderr: &stderr}, hooks{}, interruptGrace)
	return Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}, err
}
