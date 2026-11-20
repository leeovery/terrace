// Package runnertest is a fake runner.Runner, seeded by command line, for the
// tests of each binary's adapter.
package runnertest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/leeovery/terrace/internal/runner"
)

// Fake answers each command line with what a test seeded for it, and records
// every command it was asked to run.
type Fake struct {
	mu       sync.Mutex
	answers  map[string]answer
	streamed map[string]Streamed
	ran      []runner.Command
}

type answer struct {
	res runner.Result
	err error
}

// Streamed is what a seeded streamed run does, as the real binary would:
// it starts as Started, writes its files, then its output, then ends.
type Streamed struct {
	// Started are the ids the run hands its OnStart.
	Started runner.Started
	// Files are written whole, by absolute path, before any output, in
	// folders made for them, each readable by its user alone.
	Files map[string][]byte
	// Stdout and Stderr are written in that order: each to its own writer,
	// or, streamed through a file, both to the file.
	Stdout, Stderr []byte
	Ending         runner.Ending
	Err            error
}

// New is a Fake with nothing seeded.
func New() *Fake {
	return &Fake{answers: map[string]answer{}, streamed: map[string]Streamed{}}
}

// Seed answers the command line argv, a command's String, run in dir, with
// res and err.
func (f *Fake) Seed(dir, argv string, res runner.Result, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[key(dir, argv)] = answer{res: res, err: err}
}

// Run answers cmd as seeded. An unseeded command is an error naming it, and
// a context already ended is its error, of a run never started
// (runner.ErrNotStarted), as the real runner's is.
func (f *Fake) Run(ctx context.Context, cmd runner.Command) (runner.Result, error) {
	if err := ctx.Err(); err != nil {
		return runner.Result{}, fmt.Errorf("%s: %w: %w", cmd.Name, runner.ErrNotStarted, err)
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

// SeedStream answers the streamed run of the command line argv, a command's
// String, in dir, with s.
func (f *Fake) SeedStream(dir, argv string, s Streamed) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.streamed[key(dir, argv)] = s
}

// Stream runs cmd as seeded: it hands out.OnStart the seeded ids, writes
// the seeded files, then the seeded stdout to out.Stdout and stderr to
// out.Stderr, and returns the seeded ending and error. An unseeded command
// is an error naming it, and a context already ended is its error, of a
// run never started (runner.ErrNotStarted), as the real runner's is.
func (f *Fake) Stream(ctx context.Context, cmd runner.Command, out runner.Output) (runner.Ending, error) {
	if err := ctx.Err(); err != nil {
		return runner.Ending{}, fmt.Errorf("%s: %w: %w", cmd.Name, runner.ErrNotStarted, err)
	}
	return f.stream(cmd, hooks{out.OnStart, out.OnInterrupt}, out.Stdout, out.Stderr)
}

// hooks are what a run calls as it goes: Output's OnStart and OnInterrupt.
type hooks struct {
	onStart     func(runner.Started)
	onInterrupt func()
}

// StreamFile runs cmd as Stream does, but for the seeded stdout and
// stderr, which it appends to out.File and hands to out.Out, as the real
// runner reads them from the file. As the real runner's: a run given a
// file it can't stream through never starts (runner.ErrUnfollowable and
// runner.ErrNotStarted); a write to the file that fails is the child's,
// which the run never hears of; and an out.Out that fails is handed no
// more, its error a runner.ErrFollowFailed beside the seeded one, the
// seeded ending kept.
func (f *Fake) StreamFile(ctx context.Context, cmd runner.Command, out runner.FileOutput) (runner.Ending, error) {
	if err := ctx.Err(); err != nil {
		return runner.Ending{}, fmt.Errorf("%s: %w: %w", cmd.Name, runner.ErrNotStarted, err)
	}
	if err := runner.Followable(out.File); err != nil {
		return runner.Ending{}, fmt.Errorf("%s: %w: %w", cmd.Name, runner.ErrNotStarted, err)
	}
	logged := &fileTee{file: out.File, out: out.Out}
	ending, err := f.stream(cmd, hooks{out.OnStart, out.OnInterrupt}, logged, logged)
	return ending, errors.Join(err, logged.err)
}

// fileTee is a run's file and what reads it: each write goes to the file,
// its failure the child's, and to out, until out fails, its first error
// kept.
type fileTee struct {
	file *os.File
	out  io.Writer
	err  error
}

func (t *fileTee) Write(p []byte) (int, error) {
	_, _ = t.file.Write(p) // the child's write, whose failure the run never hears of
	if t.out != nil && t.err == nil {
		if _, err := t.out.Write(p); err != nil {
			t.err = fmt.Errorf("%w: hand over the output: %w", runner.ErrFollowFailed, err)
		}
	}
	return len(p), nil
}

// stream records cmd, and runs it as seeded: it hands h's onStart the
// seeded ids, calls h's onInterrupt where the seeded ending was signalled,
// as the real run calls it before it signals, writes the seeded files,
// then the seeded stdout to stdout and stderr to stderr, and returns the
// seeded ending and error.
func (f *Fake) stream(cmd runner.Command, h hooks, stdout, stderr io.Writer) (runner.Ending, error) {
	f.mu.Lock()
	f.ran = append(f.ran, cmd)
	s, ok := f.streamed[key(cmd.Dir, cmd.String())]
	f.mu.Unlock()
	if !ok {
		return runner.Ending{}, fmt.Errorf("runnertest: no stream seeded for %q in %s", cmd.String(), cmd.Dir)
	}
	if h.onStart != nil {
		h.onStart(s.Started)
	}
	if h.onInterrupt != nil && s.Ending.Signalled() {
		h.onInterrupt()
	}
	if err := writeFiles(s.Files); err != nil {
		return runner.Ending{}, err
	}
	if err := errors.Join(write(stdout, s.Stdout), write(stderr, s.Stderr)); err != nil {
		return runner.Ending{}, err
	}
	return s.Ending, s.Err
}

// writeFiles writes files in the order of their paths.
func writeFiles(files map[string][]byte) error {
	for _, path := range slices.Sorted(maps.Keys(files)) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return fmt.Errorf("runnertest: %w", err)
		}
		if err := os.WriteFile(path, files[path], 0o600); err != nil {
			return fmt.Errorf("runnertest: %w", err)
		}
	}
	return nil
}

// write hands output to w, where there's one.
func write(w io.Writer, output []byte) error {
	if w == nil {
		return nil
	}
	_, err := w.Write(output)
	return err
}

// Ran are the commands run, in order.
func (f *Fake) Ran() []runner.Command {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]runner.Command(nil), f.ran...)
}

// Exit is the error of a run that exited with code.
func Exit(code int) error { return &runner.ExitError{Code: code} }

// NotFound is the error of a run of name, a binary not on the PATH, as
// the real runner gives it.
func NotFound(name string) error {
	return fmt.Errorf("%s: %w: %w", name, runner.ErrNotStarted, runner.ErrNotFound)
}

func key(dir, argv string) string { return dir + "\x00" + argv }
