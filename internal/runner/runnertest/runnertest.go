// Package runnertest is a fake runner.Runner, seeded by command line, for the
// tests of each binary's adapter.
package runnertest

import (
	"context"
	"fmt"
	"sync"

	"github.com/leeovery/terrace/internal/runner"
)

// Fake answers each command line with what a test seeded for it, and records
// every command it was asked to run.
type Fake struct {
	mu      sync.Mutex
	answers map[string]answer
	ran     []runner.Command
}

type answer struct {
	res runner.Result
	err error
}

// New is a Fake with nothing seeded.
func New() *Fake { return &Fake{answers: map[string]answer{}} }

// Seed answers the command line argv, a command's String, run in dir, with
// res and err.
func (f *Fake) Seed(dir, argv string, res runner.Result, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[key(dir, argv)] = answer{res: res, err: err}
}

// Run answers cmd as seeded. An unseeded command is an error naming it, and
// a context already ended is its error.
func (f *Fake) Run(ctx context.Context, cmd runner.Command) (runner.Result, error) {
	if err := ctx.Err(); err != nil {
		return runner.Result{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ran = append(f.ran, cmd)
	a, ok := f.answers[key(cmd.Dir, cmd.String())]
	if !ok {
		return runner.Result{}, fmt.Errorf("runnertest: nothing seeded for %q in %s", cmd.String(), cmd.Dir)
	}
	return a.res, a.err
}

// Ran are the commands run, in order.
func (f *Fake) Ran() []runner.Command {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]runner.Command(nil), f.ran...)
}

// Exit is the error of a run that exited with code.
func Exit(code int) error { return &runner.ExitError{Code: code} }

func key(dir, argv string) string { return dir + "\x00" + argv }
