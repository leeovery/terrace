package runs_test

import (
	"errors"
	"os"
	"testing"
	"testing/synctest"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
)

// stuck makes run's folder one its events can be written to but no
// checkpoint can be made in, so each event the state folds from is recorded
// and its aftermath fails: a *record.RecordedError.
func stuck(t *testing.T, run *record.Run) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root makes files whatever its folder's mode")
	}
	if err := os.Chmod(run.Dir(), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(run.Dir(), 0o700) })
}

// gone starts a run in s whose process has gone, so the next read closes
// it as failed. Each is the first in its store, as a start closes the dead
// runs it finds.
func gone(t *testing.T, s *record.Store) *record.Run {
	t.Helper()
	run, lease, err := s.Start(t.Context(), started(config.VerbApply), record.Facts{Root: "/home/acme/infra"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	return run
}

// A close that took is the run's state, though what followed it failed:
// State gives the run closed, where the record gives it beside a
// *record.RecordedError.
func TestStateTakesACloseThatTook(t *testing.T) {
	twin, run := gone(t, openStore(t, &clock{now: epoch})), gone(t, openStore(t, &clock{now: epoch}))
	stuck(t, twin)
	stuck(t, run)
	if _, err := twin.State(t.Context()); !isRecorded(err) {
		t.Fatalf("the record's State() of a stuck run error = %v, want a *record.RecordedError", err)
	}

	st, err := runs.State(t.Context(), run)

	if err != nil || st.State != seam.StateFailed {
		t.Errorf("runs.State() = %s, %v; want failed, no error", st.State, err)
	}
}

// A cancel that took is followed to its end, though what followed its write
// failed.
func TestCancelFollowsACancelThatTook(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		twin := waiting(t, openStore(t, &clock{now: epoch}), config.VerbApply, seam.NeedClick)
		run := waiting(t, openStore(t, &clock{now: epoch}), config.VerbApply, seam.NeedClick)
		stuck(t, twin)
		stuck(t, run)
		if _, err := twin.Cancel(t.Context(), seam.ByAgent, seam.ViaCancel); !isRecorded(err) {
			t.Fatalf("the record's Cancel() of a stuck run error = %v, want a *record.RecordedError", err)
		}

		st, err := runs.Cancel(t.Context(), run, seam.ByAgent, nil)

		if err != nil || st.State != seam.StateCancelled {
			t.Errorf("runs.Cancel() = %s, %v; want cancelled, no error", st.State, err)
		}
	})
}

// A cancel the record refuses stands refused, the run beside it, though a
// close the record settled the run with first came beside the refusal,
// its aftermath failing: the cancel never landed.
func TestCancelRefusedBesideACloseThatTookIsRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run, lease, err := openStore(t, &clock{now: epoch}).Start(t.Context(), started(config.VerbApply), record.Facts{Root: "/home/acme/infra"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		appendAll(t, run, planned(seam.NeedClick), asks(seam.NeedClick))
		if err := lease.Close(); err != nil {
			t.Fatal(err)
		}
		stuck(t, run)

		_, err = runs.Cancel(t.Context(), run, seam.ByAgent, nil)

		refusal, ok := errors.AsType[*record.NotWaitingError](err)
		if !ok || refusal.Run.State != seam.StateFailed {
			t.Errorf("runs.Cancel() of a run closed as it was asked error = %v, want a refusal of the run failed", err)
		}
		if !isRecorded(err) {
			t.Errorf("runs.Cancel() error = %v, want the close's failed aftermath beside the refusal", err)
		}
	})
}

func isRecorded(err error) bool {
	_, ok := errors.AsType[*record.RecordedError](err)
	return ok
}
