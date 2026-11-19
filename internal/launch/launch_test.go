package launch_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/engine"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
)

// 4.1.5, 4.1.9: the run's process is terrace's own hidden command, run in
// the root with terrace's own environment, handed the run's lease and what
// opens its records, its stderr in the run's folder.
func TestLaunchDetachesTheRunsProcess(t *testing.T) {
	w := newWorld(t)

	st := w.launch(config.VerbApply, prodVPC)

	if len(w.detach.asked) != 1 {
		t.Fatalf("Launch() detached %d processes, want 1", len(w.detach.asked))
	}
	got := w.detach.asked[0]
	run := w.run(st.Code)
	want := runner.Command{
		Dir:  w.root,
		Env:  w.environ,
		Name: "/usr/local/bin/terrace",
		Args: []string{launch.ProcessCommand, string(st.Code), w.state, "github.com/acme/infra", ".", "1h0m0s"},
	}
	if got.Command.String() != want.String() || got.Command.Dir != want.Dir || !slices.Equal(got.Command.Env, want.Env) {
		t.Errorf("Launch() detached %+v, want %+v", got.Command, want)
	}
	if w.detach.stderr != filepath.Join(run.Dir(), "stderr") {
		t.Errorf("the process's stderr = %s, want the run's folder's", w.detach.stderr)
	}
	lease, err := os.Stat(filepath.Join(run.Dir(), "live.lock"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Files) != 1 || !os.SameFile(w.detach.leaseFile, lease) {
		t.Errorf("the process was handed %d files, the first %v, want the run's lease alone", len(got.Files), w.detach.leaseFile)
	}
	if st.State != seam.StatePlanning || st.Verb != config.VerbApply {
		t.Errorf("Launch() = %s %s, want an apply planning", st.Verb, st.State)
	}
}

// 4.1.5: the run's process holds the lease once it has started, and the
// command that started it keeps no copy: the run lives while the process
// does, and is gone once it isn't (4.6.6).
func TestLaunchHandsTheLeaseToTheRunsProcess(t *testing.T) {
	w := newWorld(t)
	st := w.launch(config.VerbApply, prodVPC)
	run := w.run(st.Code)

	if held, err := run.State(t.Context()); err != nil || held.State != seam.StatePlanning {
		t.Fatalf("State() while the process holds the lease = %s, %v, want planning", held.State, err)
	}
	w.detach.release()

	gone, err := run.State(t.Context())
	if err != nil || gone.State != seam.StateFailed || gone.Finished == nil || gone.Finished.StoppedWhile != seam.StatePlanning {
		t.Errorf("State() once the process has gone = %s, %v, want failed, stopped while planning", gone.State, err)
	}
}

// 4.6.6: a process that can't start leaves a run no process holds, which
// the next command that reads it closes as failed.
func TestLaunchOfAProcessThatCantStartLeavesARunThatFails(t *testing.T) {
	w := newWorld(t)
	w.detach.err = runner.ErrNotStarted
	w.tg.SetDiscovery(discovered(prodVPC), nil)

	_, err := w.launcher().Launch(t.Context(), start.Input{Verb: config.VerbApply, Target: prodVPC.String(), Cwd: w.root, By: seam.ByAgent})

	failed, ok := errors.AsType[*launch.RunError](err)
	if !ok || !errors.Is(err, runner.ErrNotStarted) || failed.Started {
		t.Fatalf("Launch() error = %v, want a *launch.RunError of the runner's, its process not started", err)
	}
	if failed.Run.Code == "" || failed.Run.State != seam.StateFailed || failed.Run.Finished.StoppedWhile != seam.StatePlanning {
		t.Errorf("the error's run = %s %s, want the run, failed, stopped while planning", failed.Run.Code, failed.Run.State)
	}
	runs, err := w.store().List(t.Context())
	if err != nil || len(runs) != 1 || runs[0].State != seam.StateFailed {
		t.Errorf("the records hold %+v, %v, want one run, failed", runs, err)
	}
}

// Once the run is recorded, its process starts whatever becomes of the
// command's context: an interrupt between the two can't leave a recorded
// run with no process.
func TestLaunchStartsARecordedRunsProcessPastItsContext(t *testing.T) {
	w := newWorld(t)

	w.launch(config.VerbPlan, stagingVPC)

	if !w.detach.uncancellable {
		t.Error("the detach was handed a context that can be cancelled")
	}
}

// 4.1.2: a refused run starts no process.
func TestLaunchOfARefusedRunStartsNoProcess(t *testing.T) {
	w := newWorld(t)
	w.tg.SetDiscovery(discovered(prodVPC), nil)

	_, err := w.launcher().Launch(t.Context(), start.Input{Verb: config.VerbDestroy, Target: prodVPC.String(), Cwd: w.root, By: seam.ByAgent})

	if _, ok := errors.AsType[*config.NeverError](err); !ok || len(w.detach.asked) != 0 {
		t.Errorf("Launch(destroy where it's never allowed) = %v, detached %d, want a *config.NeverError and nothing detached", err, len(w.detach.asked))
	}
}

// The run's process opens the run it was launched for, takes its lease
// up, reads what it runs with, and has the engine take it to its close: a
// run cancelled before its process starts closes at once.
func TestProcessRunsTheLaunchedRunToItsClose(t *testing.T) {
	w := newWorld(t)
	st := w.launch(config.VerbApply, prodVPC)
	if _, err := w.run(st.Code).Cancel(t.Context(), seam.ByYou, seam.ViaCancel); err != nil {
		t.Fatal(err)
	}
	o, err := launch.ParseOpening(w.detach.asked[0].Command.Args[1:])
	if err != nil {
		t.Fatalf("ParseOpening() error = %v", err)
	}
	p := launch.Process{Engine: engine.Engine{Terragrunt: w.tg, Logins: w.cloud}, Host: here}

	if err := p.Run(t.Context(), o, w.detach.lease); err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	closed, err := w.run(st.Code).State(t.Context())
	if err != nil || closed.State != seam.StateCancelled || closed.Finished == nil {
		t.Errorf("the run once its process returned = %s, %v, want it closed cancelled", closed.State, err)
	}
}

// A run's process can't take up a run it doesn't hold the lease of.
func TestProcessRefusesARunWhoseLeaseItWasntHanded(t *testing.T) {
	w := newWorld(t)
	st := w.launch(config.VerbApply, prodVPC)
	o, err := launch.ParseOpening(w.detach.asked[0].Command.Args[1:])
	if err != nil {
		t.Fatal(err)
	}
	stray := openStray(t)
	p := launch.Process{Engine: engine.Engine{Terragrunt: w.tg, Logins: w.cloud}, Host: here}

	if err := p.Run(t.Context(), o, stray); err == nil {
		t.Errorf("Run(%s) with another file = nil, want an error", st.Code)
	}
}

// The run's process reads its opening back as it was written, a sub-path
// that reads as a flag included.
func TestParseOpeningReadsBackWhatALaunchWrote(t *testing.T) {
	for _, sub := range []string{".", "-infra", "--", "--help", "estates/-east"} {
		t.Run(sub, func(t *testing.T) {
			w := newWorld(t)
			st := w.launch(config.VerbPlan, stagingVPC)
			args := w.detach.asked[0].Command.Args[1:]
			args[3] = sub

			o, err := launch.ParseOpening(args)

			if err != nil || o.Code != st.Code || o.Dir != w.state || o.Identity.Sub.String() != sub || o.LongestPlanExpiry != time.Hour {
				t.Errorf("ParseOpening(%q) = %+v, %v", args, o, err)
			}
		})
	}
}

func TestParseOpeningRefusesArgumentsThatDontRead(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"too few", []string{"k7f2", "/state"}},
		{"a code of another form", []string{"k7f1", "/state", "github.com/acme/infra", ".", "1h0m0s"}},
		{"a sub-path that isn't one", []string{"k7f2", "/state", "github.com/acme/infra", "../infra", "1h0m0s"}},
		{"an expiry that isn't one", []string{"k7f2", "/state", "github.com/acme/infra", ".", "an hour"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := launch.ParseOpening(tt.args); err == nil {
				t.Errorf("ParseOpening(%q) = nil error, want one", tt.args)
			}
		})
	}
}

// Every run's input is kept in its record from its start.
func TestLaunchKeepsTheRunsInputInItsRecord(t *testing.T) {
	w := newWorld(t)

	st := w.launch(config.VerbPlan, stagingVPC)

	if _, err := w.run(st.Code).Input(); err != nil {
		t.Errorf("Input() error = %v, want the run's input kept", err)
	}
}
