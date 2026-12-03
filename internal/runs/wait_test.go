package runs_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
)

// notYet fails the test where done has given its result.
func notYet(t *testing.T, done <-chan result, what string) {
	t.Helper()
	synctest.Wait()
	select {
	case r := <-done:
		t.Fatalf("%s returned %s, %v; want it still waiting", what, r.st.State, r.err)
	default:
	}
}

// 9.2.1, 3.5.5: wait returns when the run needs approval.
func TestWaitReturnsAtTheRunsQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startRun(t, openStore(t, &clock{now: epoch}), started(config.VerbApply))
		done := background(func() (record.RunState, error) { return runs.Wait(t.Context(), run) })
		notYet(t, done, "Wait() while planning")

		appendAll(t, run, planned(seam.NeedClick), asks(seam.NeedClick))

		if r := <-done; r.err != nil || r.st.State != seam.StateWaiting || r.st.Summary == nil {
			t.Errorf("Wait() = %s, %v, want waiting, with its summary", r.st.State, r.err)
		}
	})
}

// 9.2.3: wait never returns at the question the run is already at; it
// returns at the run's end.
func TestWaitBlocksAtTheQuestionTheRunIsAlreadyAt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := waiting(t, openStore(t, &clock{now: epoch}), config.VerbApply, seam.NeedClick)
		done := background(func() (record.RunState, error) { return runs.Wait(t.Context(), run) })
		notYet(t, done, "Wait() at the run's question")

		if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		appendAll(t, run, seam.ApplyStarted{Round: 1})
		notYet(t, done, "Wait() while applying")
		appendAll(t, run, seam.RoundFinished{Round: 1}, finished(seam.StateDone))

		if r := <-done; r.err != nil || r.st.State != seam.StateDone || r.st.Finished == nil {
			t.Errorf("Wait() = %s, %v, want done, with its close", r.st.State, r.err)
		}
	})
}

// 9.2.4: wait doesn't return for the sign-in, which only the person gives.
func TestWaitDoesntReturnForTheSignIn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := waiting(t, openStore(t, &clock{now: epoch}), config.VerbApply, seam.NeedClickAndSignin)
		if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		done := background(func() (record.RunState, error) { return runs.Wait(t.Context(), run) })
		notYet(t, done, "Wait() at the sign-in")

		if _, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		appendAll(t, run, finished(seam.StateCancelled))

		if r := <-done; r.err != nil || r.st.State != seam.StateCancelled {
			t.Errorf("Wait() = %s, %v, want cancelled", r.st.State, r.err)
		}
	})
}

// 9.2.7: for a plan, wait returns when planning ends, its offer standing;
// on a plan whose offer already stands, it blocks.
func TestWaitReturnsAPlanWhenItsOfferStands(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startRun(t, openStore(t, &clock{now: epoch}), started(config.VerbPlan))
		done := background(func() (record.RunState, error) { return runs.Wait(t.Context(), run) })
		appendAll(t, run, planned(seam.NeedClick), asks(seam.NeedClick))

		if r := <-done; r.err != nil || r.st.State != seam.StatePlanned {
			t.Fatalf("Wait() = %s, %v, want planned", r.st.State, r.err)
		}
		again := background(func() (record.RunState, error) { return runs.Wait(t.Context(), run) })
		notYet(t, again, "Wait() on a plan whose offer stands")
	})
}

// 4.4.7: a click held for the apply profile's login waits on the person's
// login, not their click, and wait doesn't return for it.
func TestWaitDoesntReturnForAHeldClick(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startRun(t, openStore(t, &clock{now: epoch}), started(config.VerbApply), planned(seam.NeedClick), asks(seam.NeedClick))
		done := background(func() (record.RunState, error) { return runs.Wait(t.Context(), run) })
		if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		appendAll(t, run, seam.ClickHeld{Question: q1, Profile: "acme-prod-apply"})
		notYet(t, done, "Wait() at a held click")

		appendAll(t, run, seam.ApplyStarted{Round: 1}, seam.RoundFinished{Round: 1}, finished(seam.StateDone))

		if r := <-done; r.err != nil || r.st.State != seam.StateDone {
			t.Errorf("Wait() = %s, %v, want done", r.st.State, r.err)
		}
	})
}

// A run whose record holds no start this terrace knows can't be followed:
// wait and cancel refuse it at once, as the record's being unreadable.
func TestWaitAndCancelRefuseARecordWithNoStartTheyKnow(t *testing.T) {
	calls := map[string]func(context.Context, *record.Run) (record.RunState, error){
		"Wait": runs.Wait,
		"Cancel": func(ctx context.Context, r *record.Run) (record.RunState, error) {
			return runs.Cancel(ctx, r, seam.ByAgent, nil)
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			run := startRun(t, openStore(t, &clock{now: epoch}), started(config.VerbApply))
			later := `{"type":"RunBegun","time":"2026-11-17T14:00:00Z","payload":{}}` + "\n"
			if err := os.WriteFile(filepath.Join(run.Dir(), "events.jsonl"), []byte(later), 0o600); err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(filepath.Join(run.Dir(), "state.jsonl")) // a checkpoint gone or never written alike

			_, err := call(t.Context(), run)

			if e, ok := errors.AsType[*record.UnreadableError](err); !ok || e.Code != run.Code() {
				t.Errorf("%s() error = %v, want the record's *record.UnreadableError", name, err)
			}
		})
	}
}

// 9.2.5: on a run that has ended, wait returns at once.
func TestWaitReturnsAtOnceForARunThatHasEnded(t *testing.T) {
	s := openStore(t, &clock{now: epoch})
	run := startRun(t, s, started(config.VerbApply), planned(seam.NeedNone), finished(seam.StateFailed))

	st, err := runs.Wait(t.Context(), run)

	if err != nil || st.State != seam.StateFailed {
		t.Errorf("Wait() = %s, %v, want failed", st.State, err)
	}
}

// An answer ends a run before its process closes it: wait returns with the
// close, its next steps and results, once the process writes it.
func TestWaitReturnsARunEndedByAnAnswerWithItsClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := waiting(t, openStore(t, &clock{now: epoch}), config.VerbApply, seam.NeedClick)
		if _, err := run.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		done := background(func() (record.RunState, error) { return runs.Wait(t.Context(), run) })
		notYet(t, done, "Wait() before the close")

		appendAll(t, run, finished(seam.StateRejected))

		if r := <-done; r.err != nil || r.st.State != seam.StateRejected || r.st.Finished == nil {
			t.Errorf("Wait() = %s, %v, want rejected, with its close", r.st.State, r.err)
		}
	})
}

// A run ended whose process, alive, never closes it returns once the grace
// for its close has passed, as it stands.
func TestWaitReturnsARunNeverClosedAfterItsGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := waiting(t, openStore(t, &clock{now: epoch}), config.VerbApply, seam.NeedClick)
		if _, err := run.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		begun := time.Now()

		st, err := runs.Wait(t.Context(), run)

		if err != nil || st.State != seam.StateRejected || st.Finished != nil {
			t.Errorf("Wait() = %s, %v, want rejected, unclosed", st.State, err)
		}
		if waited := time.Since(begun); waited < 5*time.Second || waited > 6*time.Second {
			t.Errorf("Wait() waited %v for the close, want 5s", waited)
		}
	})
}

// 4.6.6: a run ended whose process has gone without closing it is closed as
// it ended, so wait returns at once with its close.
func TestWaitReturnsARunEndedWhoseProcessWentClosedAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run, lease, err := openStore(t, &clock{now: epoch}).Start(t.Context(), started(config.VerbApply), record.Facts{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		appendAll(t, run, planned(seam.NeedClick), asks(seam.NeedClick))
		if _, err := run.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		if err := lease.Close(); err != nil {
			t.Fatal(err)
		}
		begun := time.Now()

		st, err := runs.Wait(t.Context(), run)

		if err != nil || st.State != seam.StateRejected || st.Finished == nil || st.Finished.End != seam.StateRejected {
			t.Errorf("Wait() = %s, closed %+v, %v; want rejected, with its close", st.State, st.Finished, err)
		}
		if waited := time.Since(begun); waited != 0 {
			t.Errorf("Wait() waited %v, want none", waited)
		}
	})
}

// 4.8.3: a cancel ends a run that waits on a person at once, and cancel
// returns its close.
func TestCancelEndsAWaitingRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := waiting(t, openStore(t, &clock{now: epoch}), config.VerbApply, seam.NeedClick)
		done := background(func() (record.RunState, error) { return runs.Cancel(t.Context(), run, seam.ByAgent, nil) })
		notYet(t, done, "Cancel() before the close")

		appendAll(t, run, finished(seam.StateCancelled))

		r := <-done
		if r.err != nil || r.st.State != seam.StateCancelled || r.st.Finished == nil {
			t.Fatalf("Cancel() = %s, %v, want cancelled, with its close", r.st.State, r.err)
		}
		if c := r.st.Cancel; c == nil || c.Requested.By != seam.ByAgent || c.Requested.Via != seam.ViaCancel {
			t.Errorf("Cancel() recorded %+v, want the agent's, through cancel", c)
		}
	})
}

// 4.8.2: cancel waits while a running run's units finish, and returns its
// close.
func TestCancelWaitsForARunningRunToClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := applying(t, openStore(t, &clock{now: epoch}))
		done := background(func() (record.RunState, error) { return runs.Cancel(t.Context(), run, seam.ByYou, nil) })
		notYet(t, done, "Cancel() while the run's units finish")

		appendAll(t, run, seam.RoundFinished{Round: 1}, finished(seam.StateCancelled))

		if r := <-done; r.err != nil || r.st.State != seam.StateCancelled {
			t.Errorf("Cancel() = %s, %v, want cancelled", r.st.State, r.err)
		}
	})
}

// Decision 85: as cancel waits, it tells how many of the run's units
// still run, once its record is caught up and as that changes.
func TestCancelTellsHowManyUnitsStillRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := applying(t, openStore(t, &clock{now: epoch}))
		appendAll(t, run, seam.Progress{Phase: seam.PhaseApply, Round: 1, Total: 4, Running: 3}, seam.Progress{Phase: seam.PhaseApply, Round: 1, Total: 4, Running: 2})
		var (
			mu   sync.Mutex
			told []progress.Report
		)
		tell := func(r progress.Report) {
			mu.Lock()
			defer mu.Unlock()
			told = append(told, r)
		}
		done := background(func() (record.RunState, error) { return runs.Cancel(t.Context(), run, seam.ByYou, tell) })
		notYet(t, done, "Cancel() while the run's units finish")

		appendAll(t, run, seam.Progress{Phase: seam.PhaseApply, Round: 1, Done: 1, Total: 4, Running: 1}, seam.RoundFinished{Round: 1}, finished(seam.StateCancelled))

		if r := <-done; r.err != nil || r.st.State != seam.StateCancelled {
			t.Fatalf("Cancel() = %s, %v, want cancelled", r.st.State, r.err)
		}
		want := []progress.Report{{Part: runs.PartFinishing, Count: 2}, {Part: runs.PartFinishing, Count: 1}}
		if !slices.Equal(told, want) {
			t.Errorf("Cancel() told %+v, want %+v", told, want)
		}
	})
}

// A run already cancelling is followed to its close.
func TestCancelOfARunAlreadyCancellingWaitsForItsClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := applying(t, openStore(t, &clock{now: epoch}))
		if _, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		done := background(func() (record.RunState, error) { return runs.Cancel(t.Context(), run, seam.ByAgent, nil) })
		notYet(t, done, "Cancel() of a run cancelling")

		appendAll(t, run, seam.RoundFinished{Round: 1}, finished(seam.StateCancelled))

		if r := <-done; r.err != nil || r.st.State != seam.StateCancelled {
			t.Errorf("Cancel() = %s, %v, want cancelled", r.st.State, r.err)
		}
	})
}

func TestCancelOfARunThatHasEndedIsRefused(t *testing.T) {
	run := startRun(t, openStore(t, &clock{now: epoch}), started(config.VerbApply), planned(seam.NeedNone), finished(seam.StateDone))

	_, err := runs.Cancel(t.Context(), run, seam.ByAgent, nil)

	if e, ok := errors.AsType[*record.NotWaitingError](err); !ok || e.Run.State != seam.StateDone {
		t.Errorf("Cancel(a run done) error = %v, want a *record.NotWaitingError naming it done", err)
	}
}

// 3.1.12: runs lists the runs started today, in the clock's zone, newest
// first.
func TestTodayListsTheRunsStartedToday(t *testing.T) {
	zone := time.FixedZone("UTC-5", -5*60*60)
	clk := &clock{}
	s := openStore(t, clk)
	var codes []seam.Code
	for _, at := range []time.Time{
		time.Date(2026, 11, 16, 23, 59, 0, 0, zone),
		time.Date(2026, 11, 17, 0, 0, 0, 0, zone),
		time.Date(2026, 11, 17, 21, 0, 0, 0, zone),
		time.Date(2026, 11, 18, 0, 0, 0, 0, zone),
	} {
		clk.set(at)
		codes = append(codes, startRun(t, s, started(config.VerbPlan)).Code())
	}

	all, err := s.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := runs.Today(all, time.Date(2026, 11, 17, 12, 0, 0, 0, zone))

	if len(got) != 2 || got[0].Code != codes[2] || got[1].Code != codes[1] {
		t.Errorf("Today() = %v, want %s then %s", got, codes[2], codes[1])
	}
}

// 10.3.5: a run whose record can't be read may hold units whenever it
// started, and is listed with today's.
func TestTodayListsAnUnreadableRunWhenever(t *testing.T) {
	clk := &clock{now: epoch.AddDate(0, 0, -3)}
	s := openStore(t, clk)
	run := startRun(t, s, started(config.VerbApply))
	f, err := os.OpenFile(filepath.Join(run.Dir(), "events.jsonl"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"type":"CancelRequested","time":"2026-11-14T14:05:00Z","payload":{"by":"someone","via":"terminal"}}` + "\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	all, err := s.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got := runs.Today(all, epoch)

	if len(got) != 1 || got[0].Code != run.Code() || got[0].Unreadable == nil {
		t.Errorf("Today() = %v, want the unreadable run", got)
	}
}
