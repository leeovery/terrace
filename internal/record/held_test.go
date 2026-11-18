package record_test

import (
	"errors"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// login is the apply profile's login command a held click gives.
const login = "aws sso login --profile acme-prod"

func holds(q seam.Question) seam.ClickHeld { return seam.ClickHeld{Question: q, Login: login} }

// heldRun starts an apply of api on s whose click, on q1, has landed, then
// is held, the apply profile's login having expired (4.4.7).
func heldRun(t *testing.T, s *record.Store) *record.Run {
	t.Helper()
	run := waitingRun(t, s, seam.NeedClick, api)
	approve(t, run, q1)
	appendAll(t, run, holds(q1))
	return run
}

// 4.4.7: a click held for the login leaves the run waiting again, its click
// landed, holding its units and changing them, so neither an apply nor a
// plan of them starts.
func TestAHeldClickWaitsHoldingItsUnits(t *testing.T) {
	s := openStore(t, newClock())
	run := heldRun(t, s)

	st := stateOf(t, run)

	if st.State != seam.StateWaiting || st.Held == nil || st.Held.Login != login || !st.Holds() || !st.Changing() ||
		st.AwaitsApproval() || st.AnswerTo(q1) == nil || st.AnswerTo(q1).Answered.Answer != seam.AnswerApproved {
		t.Errorf("a held click's run = %s, held %+v, holding %v, changing %v, awaiting approval %v, "+
			"want it waiting, holding the click and its units, and changing them",
			st.State, st.Held, st.Holds(), st.Changing(), st.AwaitsApproval())
	}
	for _, verb := range []config.Verb{config.VerbApply, config.VerbPlan} {
		if _, _, err := s.Start(t.Context(), started(verb, api), record.Facts{}); !overlaps(err, run) {
			t.Errorf("Start(%s %s) error = %v, want an overlap naming %s", verb, api, err, run.Code())
		}
	}
}

func overlaps(err error, run *record.Run) bool {
	overlap, ok := errors.AsType[*record.OverlapError](err)
	return ok && overlap.Run.Code == run.Code()
}

// 4.4.8: a second click, or a no, on a held click is told it was already
// approved.
func TestAHeldClickIsAlreadyApproved(t *testing.T) {
	answers := map[string]func(*record.Run) (record.RunState, error){
		"Approve": func(r *record.Run) (record.RunState, error) {
			return r.Approve(t.Context(), q1, seam.ByAgent, seam.ViaPrompt)
		},
		"Reject": func(r *record.Run) (record.RunState, error) {
			return r.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal)
		},
	}
	for name, answer := range answers {
		t.Run(name, func(t *testing.T) {
			run := heldRun(t, openStore(t, newClock()))

			_, err := answer(run)

			refusal := notWaiting(t, err)
			if refusal.Answered == nil || refusal.Answered.Answered.Answer != seam.AnswerApproved || refusal.Run.State != seam.StateWaiting {
				t.Errorf("%s() of a held click refused a run %s, answered %+v, want it waiting, approved", name, refusal.Run.State, refusal.Answered)
			}
		})
	}
}

// 4.8.3: a cancel lands on a held click, ending the run at once.
func TestACancelLandsOnAHeldClick(t *testing.T) {
	run := heldRun(t, openStore(t, newClock()))

	st, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal)

	if err != nil || st.State != seam.StateCancelled {
		t.Errorf("Cancel() of a held click = %s, %v, want cancelled", st.State, err)
	}
}

// 4.4.7: once the login is fixed, the held click's apply starts.
func TestAHeldClickAppliesOnceItsLoginIsFixed(t *testing.T) {
	run := heldRun(t, openStore(t, newClock()))

	_, st, err := run.Append(t.Context(), seam.ApplyStarted{Round: 1})

	if err != nil || st.State != seam.StateApplying || st.Held != nil {
		t.Errorf("Append(ApplyStarted) on a held click = %s, held %+v, %v, want it applying, holding nothing", st.State, st.Held, err)
	}
}

// 4.4.4, 4.4.7: a held click lapses with its plan: whoever looks records it
// expired, and the run closes expired.
func TestAHeldClickExpiresWithItsPlan(t *testing.T) {
	clk := newClock()
	run := heldRun(t, openStore(t, clk))
	clk.advance(2 * time.Hour)

	st := stateOf(t, run)

	if st.State != seam.StateExpired || st.Holds() || count(t, run, seam.TypeAnswered) != 2 {
		t.Errorf("a held click past its plan's expiry = %s, holding %v, %d answers, want it expired, its click then its expiry",
			st.State, st.Holds(), count(t, run, seam.TypeAnswered))
	}
	if _, st, err := run.Append(t.Context(), finished(seam.StateExpired)); err != nil || st.Finished == nil {
		t.Errorf("Append(RunFinished expired) = closed %+v, %v, want the close taken", st.Finished, err)
	}
}

// A click is held only where it landed on the question named, and the run
// hasn't started to apply past it; and only a held click's round lets its
// apply start.
func TestAHeldClickIsRefusedWhereNoClickLanded(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(t *testing.T, run *record.Run)
		event   seam.Event
	}{
		{"while it plans", func(*testing.T, *record.Run) {}, holds(q1)},
		{"while it waits for the click", func(t *testing.T, run *record.Run) {
			t.Helper()
			appendAll(t, run, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
		}, holds(q1)},
		{"naming another question", func(t *testing.T, run *record.Run) {
			t.Helper()
			appendAll(t, run, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
			approve(t, run, q1)
		}, holds(q2)},
		{"held already", func(t *testing.T, run *record.Run) {
			t.Helper()
			appendAll(t, run, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
			approve(t, run, q1)
			appendAll(t, run, holds(q1))
		}, holds(q1)},
		{"an apply of another round let go", func(t *testing.T, run *record.Run) {
			t.Helper()
			appendAll(t, run, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
			approve(t, run, q1)
			appendAll(t, run, holds(q1))
		}, seam.ApplyStarted{Round: 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := startRun(t, openStore(t, newClock()), apply(api))
			tt.arrange(t, run)

			_, _, err := run.Append(t.Context(), tt.event)

			if refusal := refused(t, err); refusal.Event != tt.event.Type() {
				t.Errorf("Append(%+v) refused %s, want it", tt.event, refusal.Event)
			}
		})
	}
}
