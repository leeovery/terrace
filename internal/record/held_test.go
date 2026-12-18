package record_test

import (
	"errors"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// profile is the apply profile whose login a held click waits on.
const profile config.ProfileName = "acme-prod"

func holds(q seam.Question) seam.ClickHeld { return seam.ClickHeld{Question: q, Profile: profile} }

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
// landed, holding its units and changing them, and awaiting no approval.
func TestAHeldClickWaitsHoldingItsUnits(t *testing.T) {
	st := stateOf(t, heldRun(t, openStore(t, newClock())))

	tests := []struct {
		name string
		is   func(record.RunState) bool
	}{
		{"waiting", func(st record.RunState) bool { return st.State == seam.StateWaiting }},
		{"holding the click, naming the profile", func(st record.RunState) bool { return st.Held != nil && st.Held.Profile == profile }},
		{"its click landed", func(st record.RunState) bool {
			return st.AnswerTo(q1) != nil && st.AnswerTo(q1).Answered.Answer == seam.AnswerApproved
		}},
		{"holding its units", record.RunState.Holds},
		{"changing them", record.RunState.Changing},
		{"awaiting no approval", func(st record.RunState) bool { return !st.AwaitsApproval() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !tt.is(st) {
				t.Errorf("a held click's run = %s, held %+v, want it %s", st.State, st.Held, tt.name)
			}
		})
	}
}

// 4.2.3, 4.2.4: a held click's run is in the way of an apply, and of a
// plan, of its units.
func TestAHeldClickIsInTheWayOfItsUnits(t *testing.T) {
	for _, verb := range []config.Verb{config.VerbApply, config.VerbPlan} {
		t.Run(string(verb), func(t *testing.T) {
			s := openStore(t, newClock())
			run := heldRun(t, s)

			_, _, err := s.Start(t.Context(), started(verb, api), record.Facts{}, nil)

			if !overlaps(err, run) {
				t.Errorf("Start(%s %s) error = %v, want an overlap naming %s", verb, api, err, run.Code())
			}
		})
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
			return r.Approve(t.Context(), q1, seam.ByAgent, seam.ViaApprove)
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

// 4.8.3: a cancel lands on a held click, ending the run at once, which
// holds no click once it has ended.
func TestACancelLandsOnAHeldClick(t *testing.T) {
	run := heldRun(t, openStore(t, newClock()))

	st, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal)

	if err != nil || st.State != seam.StateCancelled || st.Held != nil {
		t.Errorf("Cancel() of a held click = %s, held %+v, %v, want cancelled, holding nothing", st.State, st.Held, err)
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
// expired, and the run, holding no click, closes expired.
func TestAHeldClickExpiresWithItsPlan(t *testing.T) {
	clk := newClock()
	run := heldRun(t, openStore(t, clk))
	clk.advance(2 * time.Hour)

	st := stateOf(t, run)

	if st.State != seam.StateExpired || st.Holds() || st.Held != nil || count(t, run, seam.TypeAnswered) != 2 {
		t.Errorf("a held click past its plan's expiry = %s, holding %v, held %+v, %d answers, want it expired, its click then its expiry",
			st.State, st.Holds(), st.Held, count(t, run, seam.TypeAnswered))
	}
	if _, st, err := run.Append(t.Context(), finished(seam.StateExpired)); err != nil || st.Finished == nil {
		t.Errorf("Append(RunFinished expired) = closed %+v, %v, want the close taken", st.Finished, err)
	}
}

// 4.4.4: a round approved but not yet applying lapses with its plan, held or
// not: an apply let go past the expiry is refused by the expiry it records
// first, so an expired plan never applies.
func TestAnApplyLetGoPastItsPlansExpiryIsRefused(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(t *testing.T, run *record.Run)
	}{
		{"its click held", func(t *testing.T, run *record.Run) {
			t.Helper()
			appendAll(t, run, holds(q1))
		}},
		{"its click landed alone", func(*testing.T, *record.Run) {}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clk := newClock()
			run := waitingRun(t, openStore(t, clk), seam.NeedClick, api)
			approve(t, run, q1)
			tt.arrange(t, run)
			clk.advance(2 * time.Hour)

			_, _, err := run.Append(t.Context(), seam.ApplyStarted{Round: 1})

			if refusal := refused(t, err); refusal.Run.State != seam.StateExpired {
				t.Errorf("Append(ApplyStarted) past the expiry refused a run %s, want it expired", refusal.Run.State)
			}
			if st := folded(t, run); st.State != seam.StateExpired || count(t, run, seam.TypeApplyStarted) != 0 {
				t.Errorf("the record folds to %s, %d applies begun, want it expired, none begun", st.State, count(t, run, seam.TypeApplyStarted))
			}
		})
	}
}

// 4.4.7: a click is held only once it has landed on the question named and
// before its apply begins, never once let go or mid-apply, and only for a
// name an AWS config could give a profile, as config's rule says; only a
// held click's round lets its apply begin.
func TestAClickIsHeldOnlyBetweenItsLandingAndItsApply(t *testing.T) {
	asked := []seam.Event{summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick)}
	tests := []struct {
		name    string
		arrange func(t *testing.T, run *record.Run)
		event   seam.Event
	}{
		{"while it plans", func(*testing.T, *record.Run) {}, holds(q1)},
		{"while it waits for the click", func(t *testing.T, run *record.Run) {
			t.Helper()
			appendAll(t, run, asked...)
		}, holds(q1)},
		{"naming another question", func(t *testing.T, run *record.Run) {
			t.Helper()
			appendAll(t, run, asked...)
			approve(t, run, q1)
		}, holds(q2)},
		{"held already", func(t *testing.T, run *record.Run) {
			t.Helper()
			appendAll(t, run, asked...)
			approve(t, run, q1)
			appendAll(t, run, holds(q1))
		}, holds(q1)},
		{"after its let-go", func(t *testing.T, run *record.Run) {
			t.Helper()
			appendAll(t, run, asked...)
			approve(t, run, q1)
			appendAll(t, run, holds(q1), seam.ApplyStarted{Round: 1})
		}, holds(q1)},
		{"mid-apply", func(t *testing.T, run *record.Run) {
			t.Helper()
			appendAll(t, run, asked...)
			approve(t, run, q1)
			appendAll(t, run, seam.ApplyStarted{Round: 1}, seam.UnitStarted{Unit: api, Phase: seam.PhaseApply, Round: 1})
		}, holds(q1)},
		{"an apply of another round let go", func(t *testing.T, run *record.Run) {
			t.Helper()
			appendAll(t, run, asked...)
			approve(t, run, q1)
			appendAll(t, run, holds(q1))
		}, seam.ApplyStarted{Round: 2}},
	}
	for _, bad := range []config.ProfileName{"", " acme-prod", "acme-prod\n", "acme-{prod}"} {
		tests = append(tests, struct {
			name    string
			arrange func(t *testing.T, run *record.Run)
			event   seam.Event
		}{"naming the profile " + string(bad), func(t *testing.T, run *record.Run) {
			t.Helper()
			appendAll(t, run, asked...)
			approve(t, run, q1)
		}, seam.ClickHeld{Question: q1, Profile: bad}})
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

// A held click names any profile a tier can: the record takes what config
// takes, so no profile a run applies with fails its held click.
func TestAClickIsHeldNamingAnyProfileATierCan(t *testing.T) {
	for _, p := range []config.ProfileName{"acme-prod", "acme_prod.admin", "AcmeProd2", "admin@acme-prod", "acme prod"} {
		t.Run(string(p), func(t *testing.T) {
			run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api)
			approve(t, run, q1)

			if _, st, err := run.Append(t.Context(), seam.ClickHeld{Question: q1, Profile: p}); err != nil || st.Held == nil {
				t.Errorf("Append(ClickHeld for %s) = held %+v, %v, want it held", p, st.Held, err)
			}
		})
	}
}

// 4.4.7: an asked round applies nothing until its apply begins, once its
// click lands, the first round or a later one.
func TestAnAskedRoundAppliesNothingBeforeItsApplyStarted(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(t *testing.T, run *record.Run)
		applied seam.UnitStarted
	}{
		{"its first round", func(t *testing.T, run *record.Run) {
			t.Helper()
			approve(t, run, q1)
		}, seam.UnitStarted{Unit: api, Phase: seam.PhaseApply, Round: 1}},
		{"a later round", func(t *testing.T, run *record.Run) {
			t.Helper()
			approve(t, run, q1)
			appendAll(t, run, seam.ApplyStarted{Round: 1}, seam.UnitApplied{Unit: api, Round: 1},
				seam.RoundFinished{Round: 1, Applied: []unit.Path{api}, Waiting: []seam.UnitWait{waits(etl)}},
				summary(2, 2, seam.NeedClick, etl), asks(2, seam.NeedClick))
			approve(t, run, q2)
		}, seam.UnitStarted{Unit: etl, Phase: seam.PhaseApply, Round: 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run := startRun(t, openStore(t, newClock()), apply(api, etl))
			appendAll(t, run, summary(1, 2, seam.NeedClick, api), asks(1, seam.NeedClick))
			tt.arrange(t, run)

			_, _, err := run.Append(t.Context(), tt.applied)

			if refused(t, err).Event != seam.TypeUnitStarted {
				t.Errorf("Append(UnitStarted apply) before ApplyStarted error = %v, want it refused", err)
			}
			appendAll(t, run, seam.ApplyStarted{Round: tt.applied.Round}, tt.applied)
		})
	}
}

// 4.4.7, 5.5: a destroy that needs the sign-in checks the login just before
// it applies, after the sign-in: its click is held only once it's signed
// in, and let go from there.
func TestADestroysClickIsHeldAfterItsSignIn(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), destroy(api))
	appendAll(t, run, summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin))
	approve(t, run, q1)

	if _, _, err := run.Append(t.Context(), holds(q1)); refused(t, err).Run.State != seam.StateSigningIn {
		t.Errorf("Append(ClickHeld) before the sign-in error = %v, want it refused while it signs in", err)
	}
	if _, err := run.SignIn(t.Context(), "acme-prod-delete"); err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, holds(q1), seam.ApplyStarted{Round: 1})
	if st := stateOf(t, run); st.State != seam.StateDestroying || st.Held != nil {
		t.Errorf("the destroy, its click held after the sign-in, then let go = %s, held %+v, want it destroying", st.State, st.Held)
	}
}
