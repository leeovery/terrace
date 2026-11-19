package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// offered is a plan of api/database whose offer stands, and the life of
// it as its engine last read it.
func offered(t *testing.T) (*record.Run, *life) {
	t.Helper()
	run := startedOf(t, config.VerbPlan)
	_, st, err := run.Append(t.Context(), seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if st.State != seam.StatePlanned {
		t.Fatalf("the plan is %s, want its offer standing", st.State)
	}
	spec := Spec{Units: []terragrunt.Unit{{Path: st.Units[0].Path}}}
	return run, &life{run: run, st: st, spec: spec, round: 1, rounds: 1, unchanged: map[unit.Path]bool{}}
}

// 4.8.4, 4.9.1: a close the record refuses for a run its engine last read
// with its offer standing, the offer since taken and the run cancelled,
// closes as the record holds the run: an apply, each unit in its close,
// not reached, and running it again as an apply.
func TestARefusedCloseTakesTheOfferTheRecordHolds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run, l := offered(t)
		if _, err := run.Approve(t.Context(), l.st.Question, seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		if _, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}

		if err := l.recordClose(t.Context(), seam.StateDone); err != nil {
			t.Fatal(err)
		}

		st, err := run.State(t.Context())
		if err != nil || st.Finished == nil || st.Finished.End != seam.StateCancelled {
			t.Fatalf("the run's close = %+v, %v, want cancelled", st.Finished, err)
		}
		database := st.Units[0].Path
		want := []seam.Result{{Unit: database, Outcome: seam.OutcomeNotReached, Round: 1, Unreached: seam.StateCancelled}}
		if !reflect.DeepEqual(st.Finished.Results, want) {
			t.Errorf("the close's results = %+v, want %+v", st.Finished.Results, want)
		}
		again := seam.Step{Kind: seam.StepKindAgain, Command: "terrace apply " + database.String()}
		if !slices.Contains(st.Finished.Next, again) {
			t.Errorf("the close's next steps = %+v, want %+v", st.Finished.Next, again)
		}
	})
}

// The run the engine last read is one read whole: a record that can't be
// read in full, which gives no error to the run's own process, leaves it
// as it was, so a plan whose offer stands still reads as a plan, and its
// steps as one's.
func TestTheRunTheEngineReadIsOneReadWhole(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run, l := offered(t)
		want := []seam.Step{{Kind: seam.StepKindPlan, Command: "terrace plan " + l.st.Target.String()}}
		events := filepath.Join(run.Dir(), "events.jsonl")
		if err := os.Chmod(events, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(events, 0o600) })

		st, err := l.state(t.Context())

		if err != nil || st.Unreadable == nil {
			t.Fatalf("state() of a record closed to its user = %+v, %v; want it unreadable, with no error", st, err)
		}
		if l.st.Verb != config.VerbPlan || l.isApply() {
			t.Errorf("the run the engine last read is a %q, applying %t; want the plan, as last read whole", l.st.Verb, l.isApply())
		}
		if got := l.next(seam.StateExpired); !slices.Equal(got, want) {
			t.Errorf("next(expired) = %+v, want %+v", got, want)
		}
	})
}

// A refusal that comes with a failed aftermath, as of an expiry recorded
// as the event was refused, stands as a refusal: nothing it was given took,
// and the aftermath is the run's to give.
func TestAKeptRefusalStandsThoughItsAftermathFailed(t *testing.T) {
	l := &life{}
	refused := &record.RefusedError{Event: seam.TypeRunFinished, Run: record.RunState{State: seam.StateExpired}}
	aftermath := &record.RecordedError{Entry: seam.Entry{Event: seam.Answered{Answer: seam.AnswerExpired}}, Err: errors.New("no space left on device")}

	_, err := l.kept(record.RunState{}, errors.Join(refused, aftermath))

	if got, ok := errors.AsType[*record.RefusedError](err); !ok || got != refused {
		t.Errorf("kept() error = %v, want the refusal", err)
	}
	if !errors.Is(l.trouble(), aftermath) {
		t.Errorf("the run's trouble = %v, want the failed aftermath", l.trouble())
	}
}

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

		err = l.close(t.Context(), t.Context(), seam.StateFailed, lost)

		if !errors.Is(err, lost) {
			t.Errorf("close() error = %v, want the engine's", err)
		}
		if st, _ := run.State(t.Context()); st.Finished == nil || st.Finished.End != seam.StateRejected {
			t.Errorf("the run's close = %+v, want rejected", st.Finished)
		}
	})
}

// A close recorded as the run ends elsewhere, as by a person's no or
// cancel landing after the close read the record, takes the end the record
// came to, a cancel outranking the close's own; one another process wrote
// already stands, and gives no error.
func TestARecordedCloseTakesTheEndAnotherProcessGaveTheRun(t *testing.T) {
	closed := func(t *testing.T) *record.Run {
		t.Helper()
		run := rejectedRun(t)
		if _, _, err := run.Append(t.Context(), seam.RunFinished{End: seam.StateRejected}); err != nil {
			t.Fatal(err)
		}
		return run
	}
	cancelled := func(t *testing.T) *record.Run {
		t.Helper()
		run := startedRun(t)
		if _, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		return run
	}
	tests := []struct {
		name  string
		run   func(*testing.T) *record.Run
		close seam.State
		want  seam.State
	}{
		{"ended by a person's no", rejectedRun, seam.StateFailed, seam.StateRejected},
		{"closed already", closed, seam.StateFailed, seam.StateRejected},
		{"cancelled, closing done", cancelled, seam.StateDone, seam.StateCancelled},
		{"cancelled, closing failed", cancelled, seam.StateFailed, seam.StateCancelled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := tt.run(t)
				l := &life{run: run, round: 1, rounds: 1, unchanged: map[unit.Path]bool{}}

				err := l.recordClose(t.Context(), tt.close)

				if st, _ := run.State(t.Context()); err != nil || st.Finished == nil || st.Finished.End != tt.want {
					t.Errorf("recordClose(%s) = %v, the run's close %+v, want it closed %s, no error", tt.close, err, st.Finished, tt.want)
				}
			})
		})
	}
}

// 4.6.6: a run whose process stops once an apply's Terragrunt has been
// started writes its close on the context that outlives its own, waiting a
// moment for a record another process holds, failed, saying what the run
// was doing, and gives its context's error beside it. Before that, it
// writes none, leaving the run for the record to close.
func TestAStoppingRunsCloseOutlivesItsContext(t *testing.T) {
	tests := []struct {
		name         string
		applyStarted bool
	}{
		{"once an apply's Terragrunt has been started", true},
		{"before any has", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := startedRun(t)
				st, err := run.State(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				l := &life{run: run, st: st, round: 1, rounds: 1, unchanged: map[unit.Path]bool{}, applyStarted: tt.applyStarted}
				ctx, stop := context.WithCancel(t.Context())
				out, release := outlive(ctx)
				defer release()
				stop()
				held, let := holdRecord(t, run), make(chan struct{})
				go func() {
					defer close(let)
					time.Sleep(time.Second)
					_ = held.Close() // closing the file lets the lock go
				}()
				defer func() { <-let }()

				err = l.close(ctx, out, "", context.Canceled)

				if !errors.Is(err, context.Canceled) {
					t.Errorf("close() error = %v, want the context's", err)
				}
				st, _ = run.State(t.Context())
				switch {
				case !tt.applyStarted && st.Finished != nil:
					t.Errorf("the run's close = %+v, want none", st.Finished)
				case tt.applyStarted && (st.Finished == nil || st.Finished.End != seam.StateFailed || st.Finished.StoppedWhile != seam.StatePlanning):
					t.Errorf("the run's close = %+v, want failed, stopped while planning", st.Finished)
				}
			})
		})
	}
}

// outliving is a context key of the tests' own.
type outliving struct{}

// The context a stopping run writes on keeps its context's values, and
// outlives it by one grace, or ends as it's let go, a grace begun after
// that ending at once.
func TestOutliveOutlivesItsContextByOneGrace(t *testing.T) {
	t.Run("its context ending", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, stop := context.WithCancel(context.WithValue(t.Context(), outliving{}, "kept"))
			out, release := outlive(ctx)
			defer release()

			stop()
			time.Sleep(stopGrace - time.Nanosecond)
			synctest.Wait()
			alive := out.Err() == nil
			time.Sleep(time.Nanosecond)
			synctest.Wait()

			if !alive || out.Err() == nil || out.Value(outliving{}) != "kept" {
				t.Errorf("out alive %t just before the grace ran out, ended %v after it, its value %v; want alive, then ended, the value kept", alive, out.Err(), out.Value(outliving{}))
			}
		})
	})
	t.Run("let go", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, stop := context.WithCancel(t.Context())
			out, release := outlive(ctx)

			release()
			stop()
			synctest.Wait()

			if out.Err() == nil {
				t.Error("out alive once let go, want it ended")
			}
		})
	})
}

// Decision 56: every result Terragrunt reported is the run's whether or not
// its event could be written, so the close never reads a unit that applied
// as not reached, and a unit sent on to the next round waits for it, which
// the run's rounds count; the writes' errors come back joined.
func TestAnApplysEveryResultIsTheRunsThoughItsEventCantBeWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startedRun(t)
		holdRecord(t, run)
		ctx, stop := context.WithCancel(t.Context())
		stop()
		database, cache, stream := at(t, "acme-prod/production/api/database"), at(t, "acme-prod/production/api/cache"), at(t, "acme-prod/production/data/stream")
		l := &life{run: run, round: 1, rounds: 1, unchanged: map[unit.Path]bool{}}
		reported := ran{tofu: newTofuLines(), outcome: terragrunt.Outcome{Results: []terragrunt.Result{
			{Unit: database, Status: terragrunt.StatusSucceeded},
			{Unit: cache, Status: terragrunt.StatusFailed},
			{Unit: stream, Status: terragrunt.StatusFailed, Stale: true},
		}}}
		r := &round{n: 1, applies: []terragrunt.Unit{{Path: database}, {Path: cache}, {Path: stream}}}

		_, err := l.finishApply(ctx, ctx, r, reported, savedChanges{})

		if !errors.Is(err, context.Canceled) {
			t.Errorf("finishApply() error = %v, want the writes' errors", err)
		}
		if len(l.results) != 2 || l.results[0].Outcome != seam.OutcomeApplied || l.results[1].Outcome != seam.OutcomeFailed {
			t.Errorf("the run's results = %+v, want api/database applied and api/cache failed", l.results)
		}
		if len(l.pending) != 1 || l.pending[0].Unit != stream || l.rounds != 2 {
			t.Errorf("the run waits on %+v in %d rounds, want data/stream waiting for round 2", l.pending, l.rounds)
		}
	})
}

// holdRecord takes run's record's lock, as another terrace process does
// while it writes, and is the file holding it: closing it lets the lock go,
// as the test's end does.
func holdRecord(t *testing.T, run *record.Run) *os.File {
	t.Helper()
	held, err := os.OpenFile(filepath.Join(run.Dir(), "events.jsonl"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	return held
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

	ran, err := l.terragrunt(t.Context(), t.Context(), call{phase: seam.PhaseApply, round: 1}, func(context.Context, terragrunt.RunInput) (terragrunt.Outcome, error) {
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
	return startedOf(t, config.VerbApply)
}

// startedOf is a run of verb over api/database, freshly started, its lease
// held here, as its process holds it.
func startedOf(t *testing.T, verb config.Verb) *record.Run {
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
		Verb: verb, Target: database, By: seam.ByAgent, Tier: "production",
		Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelHuman},
		Units:  []seam.Unit{{Path: database, Name: database.String()}}, Count: 1,
	}, record.Facts{Root: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	return run
}

// An interrupted Terragrunt's error is Run's only for what it says beyond
// the interrupt: its log read short, or its report unreadable. The
// interrupt alone says nothing the run's end doesn't.
func TestBeyondInterruptKeepsWhatTheInterruptDoesntSay(t *testing.T) {
	interrupt := fmt.Errorf("terragrunt run in /acme: %w", context.Canceled)
	short := fmt.Errorf("%w: read the output: %w", runner.ErrFollowFailed, io.ErrUnexpectedEOF)
	unreadable := fmt.Errorf("read terragrunt's report: %w", &terragrunt.FolderError{Err: fs.ErrPermission})
	tests := []struct {
		name string
		err  error
		kept bool
	}{
		{"the interrupt alone", interrupt, false},
		{"its log read short", errors.Join(interrupt, short), true},
		{"its report unreadable", errors.Join(interrupt, unreadable), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := beyondInterrupt(tt.err); (got != nil) != tt.kept {
				t.Errorf("beyondInterrupt(%v) = %v, want it kept: %t", tt.err, got, tt.kept)
			}
		})
	}
}
