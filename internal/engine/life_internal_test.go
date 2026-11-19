package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// A close that finds its run ended by another process, as by a person's
// no while the engine failed, closes as the record ended it, beside the
// engine's error: an ended run is never left without its close.
func TestCloseTakesTheEndTheRecordGaveTheRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := rejectedRun(t)
		st, err := run.State(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		l := &life{run: run, st: st, round: 1, rounds: 1, unchanged: map[unit.Path]bool{}}
		lost := errors.New("the record went unreadable")

		err = l.close(t.Context(), seam.StateFailed, lost)

		if !errors.Is(err, lost) {
			t.Errorf("close() error = %v, want the engine's", err)
		}
		if st, _ := run.State(t.Context()); st.Finished == nil || st.Finished.End != seam.StateRejected {
			t.Errorf("the run's close = %+v, want rejected", st.Finished)
		}
	})
}

// A close recorded as the run ends elsewhere, as by a person's no landing
// after the close read the record, takes the end the record came to; one
// another process wrote already stands, and gives no error.
func TestARecordedCloseTakesTheEndAnotherProcessGaveTheRun(t *testing.T) {
	tests := []struct {
		name   string
		closed bool
	}{
		{"ended by a person's no", false},
		{"closed already", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := rejectedRun(t)
				if tt.closed {
					if _, _, err := run.Append(t.Context(), seam.RunFinished{End: seam.StateRejected}); err != nil {
						t.Fatal(err)
					}
				}
				l := &life{run: run, round: 1, rounds: 1, unchanged: map[unit.Path]bool{}}

				err := l.recordClose(t.Context(), seam.StateFailed)

				if st, _ := run.State(t.Context()); err != nil || st.Finished == nil || st.Finished.End != seam.StateRejected {
					t.Errorf("recordClose() = %v, the run's close %+v, want it closed rejected, no error", err, st.Finished)
				}
			})
		})
	}
}

// 4.6.6: a run whose process stops mid-apply writes its close on a context
// of its own once its own has ended, waiting a moment for a record another
// process holds, and gives its context's error beside it.
func TestAStoppingRunsCloseOutlivesItsContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startedRun(t)
		st, err := run.State(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		l := &life{run: run, st: st, round: 1, rounds: 1, unchanged: map[unit.Path]bool{}, stopping: true}
		ctx, stop := context.WithCancel(t.Context())
		stop()
		held, err := os.OpenFile(filepath.Join(run.Dir(), "events.jsonl"), os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
			t.Fatal(err)
		}
		go func() {
			time.Sleep(time.Second)
			_ = held.Close() // closing the file lets the lock go
		}()

		err = l.close(ctx, "", context.Canceled)

		if !errors.Is(err, context.Canceled) {
			t.Errorf("close() error = %v, want the context's", err)
		}
		if st, _ := run.State(t.Context()); st.Finished == nil || st.Finished.End != seam.StateFailed {
			t.Errorf("the run's close = %+v, want failed", st.Finished)
		}
	})
}

// 4.8.2: a cancel that has landed by the time Terragrunt is to start, which
// the run's process has yet to see, starts nothing.
func TestTerragruntStartsNothingOnceACancelHasLanded(t *testing.T) {
	run := startedRun(t)
	if _, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	unseen := &watch{changed: make(chan struct{}, 1), cancelled: make(chan struct{})}
	l := &life{run: run, watch: unseen}
	started := false

	ran, err := l.terragrunt(t.Context(), call{phase: seam.PhaseApply, round: 1}, func(context.Context, terragrunt.RunInput) (terragrunt.Outcome, error) {
		started = true
		return terragrunt.Outcome{}, nil
	})

	if err != nil || started || !ran.cancelled {
		t.Errorf("terragrunt() = cancelled %t, %v, started: %t, want it cancelled, nothing started", ran.cancelled, err, started)
	}
}

// rejectedRun is a run a person has rejected, its close unwritten.
func rejectedRun(t *testing.T) *record.Run {
	t.Helper()
	run := startedRun(t)
	_, st, err := run.Append(t.Context(), seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run.Reject(t.Context(), st.Question, seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	return run
}

// startedRun is an apply of api/database, freshly started.
func startedRun(t *testing.T) *record.Run {
	t.Helper()
	store, err := record.Open(record.Config{
		Dir:               t.TempDir(),
		Identity:          repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()},
		Host:              seam.Host{Name: "build-01", Boot: "8b3c6a1e-2f4d-4e5a-9c7b-1d2e3f4a5b6c"},
		LongestPlanExpiry: config.DefaultPlanExpiry,
	})
	if err != nil {
		t.Fatal(err)
	}
	database, err := unit.ParsePath("acme-prod/production/api/database")
	if err != nil {
		t.Fatal(err)
	}
	run, lease, err := store.Start(t.Context(), seam.RunStarted{
		Verb: config.VerbApply, Target: database, By: seam.ByAgent, Tier: "production",
		Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelHuman},
		Units:  []seam.Unit{{Path: database, Name: database.String()}}, Count: 1,
	}, record.Facts{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	return run
}
