package record_test

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// notWaiting is the run err refuses an answer with, failing the test where
// err isn't such a refusal.
func notWaiting(t *testing.T, err error) record.RunState {
	t.Helper()
	refusal, ok := errors.AsType[*record.NotWaitingError](err)
	if !ok {
		t.Fatalf("error = %v, want a *NotWaitingError", err)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindNotWaiting {
		t.Errorf("error's kind = %q, want not_waiting", kind)
	}
	return refusal.Run
}

func plansLeft(t *testing.T, run *record.Run) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(run.Dir(), "plans"))
	return !errors.Is(err, os.ErrNotExist)
}

// withPlan saves a plan file for unit in round 1, as the engine does before
// its UnitPlanned.
func withPlan(t *testing.T, run *record.Run, u unit.Path) {
	t.Helper()
	if _, err := run.PlanFile(1, u); err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, seam.UnitPlanned{Unit: u, Round: 1})
}

func TestApproveLandsTheClick(t *testing.T) {
	run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api)

	st, err := run.Approve(seam.ByYou, seam.ViaPrompt)

	if err != nil {
		t.Fatalf("Approve() error = %v", err)
	}
	want := seam.Answered{Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaPrompt}
	if st.State != seam.StateApplying || st.Answer == nil || st.Answer.Answered != want {
		t.Errorf("Approve() = %s answered %+v, want applying, answered %+v", st.State, st.Answer, want)
	}
}

func TestApproveTakesAPlansOffer(t *testing.T) {
	s := openStore(t, newClock())
	run := startRun(t, s, plan(api))
	appendAll(t, run, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))

	st, err := run.Approve(seam.ByYou, seam.ViaTerminal)

	if err != nil || st.State != seam.StateApplying || !st.Holds() {
		t.Errorf("Approve() of a plan's offer = %s holding %v, %v, want applying, holding its units", st.State, st.Holds(), err)
	}
}

// 4.2.5: taken, an offer is an apply that must hold its units.
func TestTakingAnOfferIsRefusedWhileAnotherRunHoldsItsUnits(t *testing.T) {
	s := openStore(t, newClock())
	offer := startRun(t, s, plan(api))
	appendAll(t, offer, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
	holder := waitingRun(t, s, seam.NeedClick, api)

	_, err := offer.Approve(seam.ByYou, seam.ViaTerminal)

	overlap, ok := errors.AsType[*record.OverlapError](err)
	if !ok || overlap.Run.Code != holder.Code() {
		t.Fatalf("Approve() of the offer error = %v, want an overlap naming %s", err, holder.Code())
	}
	if got := stateOf(t, offer).State; got != seam.StatePlanned {
		t.Errorf("the offer after a refused approve is %s, want it still planned", got)
	}
}

// 5.4.6: approve on a run neither waiting for the click nor holding a plan's
// offer approves nothing, and says what the run is doing or how it ended.
func TestApproveRefusesARunThatIsntWaiting(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(t *testing.T, run *record.Run)
		want    seam.State
	}{
		{name: "planning", arrange: func(*testing.T, *record.Run) {}, want: seam.StatePlanning},
		{name: "waiting for the sign-in", arrange: func(t *testing.T, run *record.Run) {
			appendAll(t, run, summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin))
			if _, err := run.Approve(seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
		}, want: seam.StateSigningIn},
		{name: "done", arrange: func(t *testing.T, run *record.Run) {
			appendAll(t, run, summary(1, 1, seam.NeedNone, api), finished(seam.StateDone))
		}, want: seam.StateDone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := startRun(t, openStore(t, newClock()), apply(api))
			tt.arrange(t, run)

			_, err := run.Approve(seam.ByAgent, seam.ViaPrompt)

			if got := notWaiting(t, err).State; got != tt.want {
				t.Errorf("Approve() refused a run that's %s, want it %s", got, tt.want)
			}
		})
	}
}

// 4.4.8: a later answer is told what happened, as already approved 14:10.
func TestASecondApproveIsToldOfTheFirst(t *testing.T) {
	clk := newClock()
	run := waitingRun(t, openStore(t, clk), seam.NeedClick, api)
	clk.advance(10 * time.Minute)
	if _, err := run.Approve(seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	clk.advance(time.Minute)

	_, err := run.Approve(seam.ByAgent, seam.ViaPrompt)

	st := notWaiting(t, err)
	if st.Answer == nil || st.Answer.Answer != seam.AnswerApproved || !st.Answer.At.Equal(epoch.Add(10*time.Minute)) ||
		st.Answer.By != seam.ByYou {
		t.Errorf("the refusal's answer = %+v, want approved by you at %v", st.Answer, epoch.Add(10*time.Minute))
	}
}

// 4.S9: a Yes given after the plan expired approves nothing; the run has
// expired, at its plan's expiry.
func TestALateApproveFindsTheRunExpired(t *testing.T) {
	clk := newClock()
	run := waitingRun(t, openStore(t, clk), seam.NeedClick, api)
	withPlan(t, run, api)
	clk.advance(61 * time.Minute)

	_, err := run.Approve(seam.ByYou, seam.ViaPrompt)

	st := notWaiting(t, err)
	expiry := epoch.Add(time.Hour)
	if st.State != seam.StateExpired || st.Answer == nil || !st.Answer.At.Equal(expiry) {
		t.Errorf("Approve() after the expiry refused a run %s, answered %+v, want expired at %v", st.State, st.Answer, expiry)
	}
	if got := stateOf(t, run).State; got != seam.StateExpired {
		t.Errorf("the run after a late approve is %s, want the expiry recorded", got)
	}
	if plansLeft(t, run) {
		t.Error("an expired run kept its plan files, want them deleted")
	}
}

func TestRejectEndsTheRun(t *testing.T) {
	run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api)
	withPlan(t, run, api)

	st, err := run.Reject(seam.ByYou, seam.ViaTerminal)

	if err != nil || st.State != seam.StateRejected {
		t.Errorf("Reject() = %s, %v, want rejected", st.State, err)
	}
	if plansLeft(t, run) {
		t.Error("a rejected run kept its plan files, want them deleted")
	}
}

// 4.S15: cancelling a run that waits for approval ends it at once.
func TestCancelEndsAWaitingRunAtOnce(t *testing.T) {
	run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api)
	withPlan(t, run, api)

	st, err := run.Cancel(seam.ByAgent, seam.ViaTerminal)

	if err != nil || st.State != seam.StateCancelled || st.Holds() {
		t.Errorf("Cancel() = %s holding %v, %v, want cancelled, holding nothing", st.State, st.Holds(), err)
	}
	if plansLeft(t, run) {
		t.Error("a cancelled run kept its plan files, want them deleted")
	}
}

// 4.S14: cancelling a run that's applying asks its process to let its
// running units finish; a second cancel is told of the first.
func TestCancelLetsARunningRunFinish(t *testing.T) {
	clk := newClock()
	run := waitingRun(t, openStore(t, clk), seam.NeedClick, api)
	if _, err := run.Approve(seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	clk.advance(17 * time.Minute)

	st, err := run.Cancel(seam.ByYou, seam.ViaTerminal)
	if err != nil || st.State != seam.StateCancelling {
		t.Fatalf("Cancel() = %s, %v, want cancelling", st.State, err)
	}
	_, err = run.Cancel(seam.ByAgent, seam.ViaTerminal)

	refused := notWaiting(t, err)
	if refused.Cancel == nil || !refused.Cancel.At.Equal(epoch.Add(17*time.Minute)) {
		t.Errorf("the second cancel's refusal holds cancel %+v, want the first, at %v", refused.Cancel, epoch.Add(17*time.Minute))
	}
}

func TestCancelRefusesARunThatHasEnded(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	appendAll(t, run, finished(seam.StateDone))

	_, err := run.Cancel(seam.ByYou, seam.ViaTerminal)

	if got := notWaiting(t, err).State; got != seam.StateDone {
		t.Errorf("Cancel() refused a run that's %s, want done", got)
	}
}

func TestExpireEndsARunThatAsks(t *testing.T) {
	run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api)
	withPlan(t, run, api)

	st, err := run.Expire()

	if err != nil || st.State != seam.StateExpired {
		t.Errorf("Expire() = %s, %v, want expired", st.State, err)
	}
	if plansLeft(t, run) {
		t.Error("an expired run kept its plan files, want them deleted")
	}
}

func TestExpireAfterTheExpiryRecordsItOnce(t *testing.T) {
	clk := newClock()
	run := waitingRun(t, openStore(t, clk), seam.NeedClick, api)
	clk.advance(2 * time.Hour)

	if _, err := run.Expire(); err != nil {
		t.Fatalf("Expire() error = %v", err)
	}

	entries, err := run.Entries()
	if err != nil {
		t.Fatal(err)
	}
	var expiries int
	for _, e := range entries {
		if a, ok := e.Event.(seam.Answered); ok && a.Answer == seam.AnswerExpired {
			expiries++
		}
	}
	if expiries != 1 {
		t.Errorf("the record holds %d expiries, want 1", expiries)
	}
}

func TestExpireRefusesARunThatAsksNothing(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))

	_, err := run.Expire()

	if got := notWaiting(t, err).State; got != seam.StatePlanning {
		t.Errorf("Expire() refused a run that's %s, want planning", got)
	}
}

// 4.4.8: two answers can't both land; the first wins, and the other is told
// what happened.
func TestAnswersRacingLetTheFirstWin(t *testing.T) {
	for round := range 5 {
		run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api)
		const answers = 8
		var (
			wg     sync.WaitGroup
			ready  = make(chan struct{})
			states = make([]record.RunState, answers)
			errs   = make([]error, answers)
		)
		for i := range answers {
			wg.Go(func() {
				<-ready
				if i%2 == 0 {
					states[i], errs[i] = run.Approve(seam.ByYou, seam.ViaTerminal)
				} else {
					states[i], errs[i] = run.Reject(seam.ByAgent, seam.ViaApprove)
				}
			})
		}
		close(ready)
		wg.Wait()

		final := stateOf(t, run)
		var landed int
		for i, err := range errs {
			if err == nil {
				landed++
				continue
			}
			refusal, ok := errors.AsType[*record.NotWaitingError](err)
			if !ok || refusal.Run.Answer == nil || *refusal.Run.Answer != *final.Answer {
				t.Errorf("race %d: answer %d's error = %v, want told of the answer that landed, %+v", round, i, err, final.Answer)
			}
		}
		if landed != 1 {
			t.Errorf("race %d: %d answers landed, want exactly one", round, landed)
		}
	}
}

func TestAnAnswerToARunWhoseProcessHasGoneFindsItFailed(t *testing.T) {
	s := openStore(t, newClock())
	run, lease, err := s.Start(apply(api), record.Facts{})
	if err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = run.Approve(seam.ByYou, seam.ViaTerminal)

	if got := notWaiting(t, err).State; got != seam.StateFailed {
		t.Errorf("Approve() refused a run that's %s, want failed, its process gone", got)
	}
}
