// Package launch joins a run's start to its engine in a process of the
// run's own (spec 4.1.5, 4.1.9). In the command that starts a run, it has
// start check and record the run, with what the run's process runs with
// kept in its record from its first event, then starts that process
// detached: terrace's own hidden command, handed the run's lease. In that
// process, it takes the lease up, reads what the run runs with, and has the
// engine take the run to its close.
//
// What the process runs with is the engine's Spec, mapped from the start:
// its units, root, policy and its offer's, accounts, source map,
// parallelism and data-holding types, and whether the delete sign-in is set
// up (5.1.6), which the AWS config says without signing in.
package launch

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/start"
)

// Profiles says what the AWS config holds of a profile, as cloud.Cloud
// does.
type Profiles interface {
	Profile(ctx context.Context, name config.ProfileName) (cloud.Profile, bool, error)
}

// Detacher starts a process detached, as runner.Exec does.
type Detacher interface {
	Detach(ctx context.Context, d runner.Detached) (runner.Started, error)
}

// Launcher starts runs, each in a detached process of terrace's own.
type Launcher struct {
	// Starter checks and records each run. Launch has it encode the run's
	// input as the run's process reads it, whatever its own Input says.
	Starter  start.Starter
	Profiles Profiles
	Detacher Detacher
	// Self is terrace's own binary, which the run's process runs.
	Self string
	// Environ is terrace's own environment, which the run's process gets
	// whole, as Terragrunt's runs start from it (spec 6.2).
	Environ []string
}

// Launch starts in's run and detaches its process, and is the run as it
// stands once that process has started. A refusal is start's, and the run
// gets no code and no record (4.1.2). Once the run is recorded, a failure
// is a *RunError carrying the run: a process that couldn't start has left
// a record whose lease no process holds, which the next command that reads
// it closes as failed (4.6.6); one that started goes on, and must never be
// started again. Once the run is recorded, ctx ending doesn't stop its
// process starting.
func (l Launcher) Launch(ctx context.Context, in start.Input) (record.RunState, error) {
	s := l.Starter
	s.Input = l.input
	started, err := s.Start(ctx, in)
	if err != nil {
		return record.RunState{}, err
	}
	ctx = context.WithoutCancel(ctx)
	detached := l.detach(ctx, started)
	// The run's process holds the lease from here, or none does and the run
	// is gone: this process's copy goes either way.
	closed := started.Lease.Close()
	st, read := runs.State(ctx, started.Run)
	if err := errors.Join(detached, closed, read); err != nil {
		if st.Code == "" {
			st.Code = started.Run.Code()
		}
		return st, &RunError{Run: st, Started: detached == nil, Err: err}
	}
	return st, nil
}

// RunError is a launch that failed once its run was recorded. Run is the
// run as it stands, as far as it could be read; Started says whether its
// process started, so the run goes on.
type RunError struct {
	Run     record.RunState
	Started bool
	Err     error
}

func (e *RunError) Error() string {
	if e.Started {
		return fmt.Sprintf("run %s started, then: %v", e.Run.Code, e.Err)
	}
	return fmt.Sprintf("run %s: its process didn't start: %v", e.Run.Code, e.Err)
}

func (e *RunError) Unwrap() error { return e.Err }

// input encodes what the run's process runs with.
func (l Launcher) input(ctx context.Context, s start.Started) ([]byte, error) {
	spec, err := specOf(ctx, l.Profiles, s)
	if err != nil {
		return nil, err
	}
	return encodeSpec(spec)
}

// detach starts the run's process: terrace's hidden command, in the root,
// with terrace's own environment, the run's lease as its first file after
// stderr, and its stderr in the run's folder.
func (l Launcher) detach(ctx context.Context, s start.Started) error {
	stderr, err := s.Run.StderrFile()
	if err != nil {
		return err
	}
	defer func() { _ = stderr.Close() }() // the process holds its own copy once started
	_, err = l.Detacher.Detach(ctx, runner.Detached{
		Command: runner.Command{
			Dir:  s.Root,
			Env:  l.Environ,
			Name: l.Self,
			Args: append([]string{ProcessCommand}, openingOf(s).args()...),
		},
		Stderr: stderr,
		Files:  []*os.File{s.Lease.File()},
	})
	return err
}
