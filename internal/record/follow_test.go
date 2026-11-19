package record_test

import (
	"context"
	"os"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// caughtUp stands, among the types a follower gathers, for its word that it
// has caught up.
const caughtUp seam.Type = "(caught up)"

// follower follows run in the background, gathering the types of the events
// it's given, until stop.
type follower struct {
	mu    sync.Mutex
	types []seam.Type
	stop  func()
}

func follow(t *testing.T, run *record.Run) *follower {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	f := &follower{}
	var wg sync.WaitGroup
	wg.Go(func() {
		for followed, err := range run.Follow(ctx) {
			if err != nil {
				t.Errorf("Follow() error = %v", err)
				return
			}
			typ := caughtUp
			if !followed.CaughtUp {
				typ = followed.Entry.Event.Type()
			}
			f.mu.Lock()
			f.types = append(f.types, typ)
			f.mu.Unlock()
		}
	})
	f.stop = func() {
		cancel()
		wg.Wait()
	}
	return f
}

func (f *follower) seen() []seam.Type {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.types)
}

// 4.S16: a view replays every line settled so far, says it has caught up,
// then follows.
func TestFollowReplaysTheSettledLinesThenFollows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startRun(t, openStore(t, newClock()), apply(api))
		appendAll(t, run, seam.UnitStarted{Unit: api, Phase: seam.PhasePlan, Round: 1})
		f := follow(t, run)
		defer f.stop()

		synctest.Wait()
		replayed := f.seen()
		appendAll(t, run, seam.UnitOutput{Unit: api, Line: "Refreshing state..."})
		synctest.Sleep(time.Second)

		if want := []seam.Type{seam.TypeRunStarted, seam.TypeUnitStarted, caughtUp}; !slices.Equal(replayed, want) {
			t.Errorf("Follow() replayed %v, want %v", replayed, want)
		}
		want := []seam.Type{seam.TypeRunStarted, seam.TypeUnitStarted, caughtUp, seam.TypeUnitOutput}
		if got := f.seen(); !slices.Equal(got, want) {
			t.Errorf("Follow() gave %v, want %v", got, want)
		}
	})
}

// 10.S1: a run started from one worktree is listed and followed from
// another's store of the same repo.
func TestAnotherWorktreeListsAndFollowsARun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		stateDir, clk := t.TempDir(), newClock()
		run := startRun(t, openStoreIn(t, stateDir, clk), apply(api))
		main := openStoreIn(t, stateDir, clk)

		runs, err := main.List(t.Context())
		if err != nil || len(runs) != 1 || runs[0].Code != run.Code() {
			t.Fatalf("List() from another worktree = %v, %v, want %s", runs, err, run.Code())
		}
		theirs, err := main.Run(run.Code())
		if err != nil {
			t.Fatal(err)
		}
		f := follow(t, theirs)
		defer f.stop()
		synctest.Wait()
		appendAll(t, run, seam.UnitStarted{Unit: api, Phase: seam.PhasePlan, Round: 1})
		synctest.Sleep(time.Second)

		if got, want := f.seen(), []seam.Type{seam.TypeRunStarted, caughtUp, seam.TypeUnitStarted}; !slices.Equal(got, want) {
			t.Errorf("Follow() from another worktree gave %v, want %v", got, want)
		}
	})
}

func TestFollowWaitsForALinesNewline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startRun(t, openStore(t, newClock()), apply(api))
		f := follow(t, run)
		defer f.stop()
		synctest.Wait()

		writeRaw(t, eventsFile(run), `{"type":"NoteAttached","time":"2026-11-17T14:01:00Z",`)
		synctest.Sleep(time.Second)
		half := f.seen()
		writeRaw(t, eventsFile(run), `"payload":{"text":"whole"}}`+"\n")
		synctest.Sleep(time.Second)

		if want := []seam.Type{seam.TypeRunStarted, caughtUp}; !slices.Equal(half, want) {
			t.Errorf("Follow() with a line half written gave %v, want %v", half, want)
		}
		if got, want := f.seen(), []seam.Type{seam.TypeRunStarted, caughtUp, seam.TypeNoteAttached}; !slices.Equal(got, want) {
			t.Errorf("Follow() once the line ended gave %v, want %v", got, want)
		}
	})
}

func TestFollowPassesOverATornLineAndReadsOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startRun(t, openStore(t, newClock()), apply(api))
		f := follow(t, run)
		defer f.stop()
		writeRaw(t, eventsFile(run), tornLine)
		synctest.Sleep(time.Second)

		appendAll(t, run, seam.NoteAttached{Text: "written after the tear"})
		synctest.Sleep(time.Second)

		if got, want := f.seen(), []seam.Type{seam.TypeRunStarted, caughtUp, seam.TypeNoteAttached}; !slices.Equal(got, want) {
			t.Errorf("Follow() over a torn line gave %v, want %v", got, want)
		}
	})
}

// 4.6.6: a follower of a live run checks its process is still there, and
// sees the run closed as failed once it's gone.
func TestAFollowerSeesARunClosedOnceItsProcessGoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run, lease, err := openStore(t, newClock()).Start(t.Context(), apply(api), record.Facts{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		f := follow(t, run)
		defer f.stop()
		synctest.Wait()

		if err := lease.Close(); err != nil {
			t.Fatal(err)
		}
		synctest.Sleep(2 * time.Second)

		if got, want := f.seen(), []seam.Type{seam.TypeRunStarted, caughtUp, seam.TypeRunFinished}; !slices.Equal(got, want) {
			t.Errorf("Follow() of a run whose process went gave %v, want %v", got, want)
		}
	})
}

// 4.6.6: a follower of a run an answer ended checks its process is still
// there, and sees the run closed as it ended once it's gone without closing
// it.
func TestAFollowerSeesARunEndedByAnAnswerClosedOnceItsProcessGoes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run, lease, err := openStore(t, newClock()).Start(t.Context(), apply(api), record.Facts{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		appendAll(t, run, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
		if _, err := run.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		f := follow(t, run)
		defer f.stop()
		synctest.Wait()

		if err := lease.Close(); err != nil {
			t.Fatal(err)
		}
		synctest.Sleep(2 * time.Second)

		if got := f.seen(); !slices.Equal(got[max(len(got)-2, 0):], []seam.Type{caughtUp, seam.TypeRunFinished}) {
			t.Errorf("Follow() of a rejected run whose process went gave %v, want its close after it caught up", got)
		}
	})
}

// A follower that closes a dead run goes on where the close took but what
// followed it failed: the close is the run's, and the follower sees it.
func TestAFollowerGoesOnPastADeadRunsCloseWhoseAftermathFailed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run, lease, err := openStore(t, newClock()).Start(t.Context(), apply(api), record.Facts{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		stuckPlan(t, run, api)
		f := follow(t, run)
		defer f.stop()
		synctest.Wait()

		if err := lease.Close(); err != nil {
			t.Fatal(err)
		}
		synctest.Sleep(2 * time.Second)

		if got, want := f.seen(), []seam.Type{seam.TypeRunStarted, caughtUp, seam.TypeRunFinished}; !slices.Equal(got, want) {
			t.Errorf("Follow() of a run whose process went, its plan file stuck, gave %v, want %v", got, want)
		}
	})
}

// 4.S16: a later terrace's Progress, whose phase this one doesn't know,
// never stops a view; the line is passed over.
func TestFollowPassesOverALaterTerracesProgress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startRun(t, openStore(t, newClock()), apply(api))
		writeRaw(t, eventsFile(run), `{"type":"Progress","time":"2026-11-17T14:01:00Z","payload":{"phase":"refresh"}}`+"\n")
		f := follow(t, run)
		defer f.stop()
		synctest.Wait()

		appendAll(t, run, seam.NoteAttached{Text: "after it"})
		synctest.Sleep(time.Second)

		if got, want := f.seen(), []seam.Type{seam.TypeRunStarted, caughtUp, seam.TypeNoteAttached}; !slices.Equal(got, want) {
			t.Errorf("Follow() past a later Progress gave %v, want %v", got, want)
		}
	})
}

// 4.6.6: a follower of a run whose lease can't be probed takes its process
// as alive, and goes on following.
func TestAFollowerGoesOnPastALeaseItCantProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run, lease, err := openStore(t, newClock()).Start(t.Context(), apply(api), record.Facts{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := lease.Close(); err != nil {
			t.Fatal(err)
		}
		unprobeable(t, run)
		f := follow(t, run)
		defer f.stop()
		synctest.Wait()

		synctest.Sleep(2 * time.Second)
		appendAll(t, run, seam.NoteAttached{Text: "after the liveness check"})
		synctest.Sleep(time.Second)

		if got, want := f.seen(), []seam.Type{seam.TypeRunStarted, caughtUp, seam.TypeNoteAttached}; !slices.Equal(got, want) {
			t.Errorf("Follow() of a run whose lease can't be probed gave %v, want %v", got, want)
		}
	})
}

// A follower of a run deleted by hand ends, saying the run has gone.
func TestAFollowerEndsWhenItsRunIsDeleted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run, lease, err := openStore(t, newClock()).Start(t.Context(), apply(api), record.Facts{}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = lease.Close() }()
		var errs []error
		done := make(chan struct{})
		go func() {
			defer close(done)
			for _, err := range run.Follow(t.Context()) {
				if err != nil {
					errs = append(errs, err)
				}
			}
		}()
		synctest.Wait()

		if err := os.RemoveAll(run.Dir()); err != nil {
			t.Fatal(err)
		}
		synctest.Sleep(2 * time.Second)

		select {
		case <-done:
		default:
			t.Fatal("Follow() still running after its run was deleted")
		}
		if len(errs) != 1 || !notFound(errs[0]) {
			t.Errorf("Follow() of a run deleted gave errors %v, want its *NotFoundError", errs)
		}
	})
}

func TestFollowEndsWithItsContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startRun(t, openStore(t, newClock()), apply(api))
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			defer close(done)
			for _, err := range run.Follow(ctx) {
				if err != nil {
					t.Errorf("Follow() error = %v", err)
				}
			}
		}()
		synctest.Wait()

		cancel()
		synctest.Wait()

		select {
		case <-done:
		default:
			t.Error("Follow() still running after its context ended")
		}
	})
}
