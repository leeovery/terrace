package record_test

import (
	"slices"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// stance is what a test checks of a folded run.
type stance struct {
	state          seam.State
	round, rounds  int
	needs          seam.Need
	holds, changes bool
}

func stanceOf(s record.RunState) stance {
	return stance{s.State, s.Round, s.Rounds, s.Needs, s.Holds(), s.Changing()}
}

func TestFoldFollowsARunThroughItsLife(t *testing.T) {
	roundOne := seam.RoundFinished{Round: 1, Applied: []unit.Path{database}, Waiting: []seam.UnitWait{waits(etl)}}
	clickPlan := []seam.Event{plan(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick)}
	clickApply := []seam.Event{apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick)}
	twoRounds := []seam.Event{apply(database, etl), summary(1, 2, seam.NeedClick, database), asks(1, seam.NeedClick), approved, roundOne}
	tests := []struct {
		name   string
		events []seam.Event
		want   stance
	}{
		{"a plan planning holds nothing",
			[]seam.Event{plan(api)},
			stance{seam.StatePlanning, 1, 1, "", false, false}},
		{"a plan with no changes is done",
			[]seam.Event{plan(api), seam.UnitPlanned{Unit: api, Round: 1}, seam.Summary{Round: 1, Rounds: 1, Needs: seam.NeedNone},
				finished(seam.StateDone)},
			stance{seam.StateDone, 1, 1, seam.NeedNone, false, false}},
		{"a plan's offer stands, holding nothing",
			clickPlan,
			stance{seam.StatePlanned, 1, 1, seam.NeedClick, false, false}},
		{"a plan's offer expires",
			append(slices.Clone(clickPlan), expired),
			stance{seam.StateExpired, 1, 1, seam.NeedClick, false, false}},
		{"a plan's offer taken applies, holding its units",
			append(slices.Clone(clickPlan), approved),
			stance{seam.StateApplying, 1, 1, seam.NeedClick, true, true}},
		{"a plan's offer taken goes on to the sign-in",
			[]seam.Event{plan(api), summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin), approved},
			stance{seam.StateSigningIn, 1, 1, seam.NeedClickAndSignin, true, false}},
		{"a taken offer's next round asks as an apply does",
			[]seam.Event{plan(database, etl), summary(1, 2, seam.NeedClick, database), asks(1, seam.NeedClick), approved, roundOne,
				summary(2, 2, seam.NeedClick, etl), asks(2, seam.NeedClick)},
			stance{seam.StateWaiting, 2, 2, seam.NeedClick, true, false}},
		{"a plan cancelled while planning holds nothing",
			[]seam.Event{plan(api), cancel},
			stance{seam.StateCancelling, 1, 1, "", false, false}},
		{"an apply holds its units while it plans",
			[]seam.Event{apply(api)},
			stance{seam.StatePlanning, 1, 1, "", true, false}},
		{"an apply cancelled while planning holds its units, changing none",
			[]seam.Event{apply(api), cancel},
			stance{seam.StateCancelling, 1, 1, "", true, false}},
		{"an apply waits for the click",
			clickApply,
			stance{seam.StateWaiting, 1, 1, seam.NeedClick, true, false}},
		{"an apply approved applies",
			append(slices.Clone(clickApply), approved),
			stance{seam.StateApplying, 1, 1, seam.NeedClick, true, true}},
		{"an apply approved and applied is done, keeping the need its round asked at",
			append(slices.Clone(clickApply), approved, seam.UnitApplied{Unit: api, Round: 1},
				seam.RoundFinished{Round: 1, Applied: []unit.Path{api}}, finished(seam.StateDone)),
			stance{seam.StateDone, 1, 1, seam.NeedClick, false, false}},
		{"an apply rejected",
			append(slices.Clone(clickApply), rejected),
			stance{seam.StateRejected, 1, 1, seam.NeedClick, false, false}},
		{"an apply cancelled while it waits ends at once",
			append(slices.Clone(clickApply), cancel),
			stance{seam.StateCancelled, 1, 1, seam.NeedClick, false, false}},
		{"an apply cancelled while it applies is cancelling, still changing",
			append(slices.Clone(clickApply), approved, cancel),
			stance{seam.StateCancelling, 1, 1, seam.NeedClick, true, true}},
		{"an apply cancelled while it applies ends once its units finish",
			append(slices.Clone(clickApply), approved, cancel, seam.UnitApplied{Unit: api, Round: 1}, finished(seam.StateCancelled)),
			stance{seam.StateCancelled, 1, 1, seam.NeedClick, false, false}},
		{"an apply waiting for the sign-in",
			[]seam.Event{apply(api), summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin), approved},
			stance{seam.StateSigningIn, 1, 1, seam.NeedClickAndSignin, true, false}},
		{"a reject during the sign-in ends the run rejected",
			[]seam.Event{apply(api), summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin), approved, rejected},
			stance{seam.StateRejected, 1, 1, seam.NeedClickAndSignin, false, false}},
		{"an apply cancelled while it signs in ends at once",
			[]seam.Event{apply(api), summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin), approved, cancel},
			stance{seam.StateCancelled, 1, 1, seam.NeedClickAndSignin, false, false}},
		{"a destroy signed in destroys",
			[]seam.Event{destroy(api), summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin), approved,
				seam.SignInStarted{User: "acme-prod-delete"}, seam.SignedIn{User: "acme-prod-delete"}},
			stance{seam.StateDestroying, 1, 1, seam.NeedClickAndSignin, true, true}},
		{"a round with units waiting plans the next",
			twoRounds,
			stance{seam.StatePlanning, 2, 2, "", true, false}},
		{"the second round asks again",
			append(slices.Clone(twoRounds), summary(2, 2, seam.NeedClick, etl), asks(2, seam.NeedClick)),
			stance{seam.StateWaiting, 2, 2, seam.NeedClick, true, false}},
		{"two rounds done",
			append(slices.Clone(twoRounds), summary(2, 2, seam.NeedClick, etl), asks(2, seam.NeedClick),
				answered(seam.AnswerApproved, q2), finished(seam.StateDone)),
			stance{seam.StateDone, 2, 2, seam.NeedClick, false, false}},
		{"a run its process closes in the second round, before its plan, keeps the need the first asked at",
			append(slices.Clone(twoRounds), seam.RunFinished{End: seam.StateFailed, Round: 2, Rounds: 2}),
			stance{seam.StateFailed, 2, 2, seam.NeedClick, false, false}},
		{"a run the record closes in the second round, before its plan, keeps the need the first asked at",
			append(slices.Clone(twoRounds), seam.RunFinished{End: seam.StateFailed, Round: 2, Rounds: 2, StoppedWhile: seam.StatePlanning}),
			stance{seam.StateFailed, 2, 2, seam.NeedClick, false, false}},
		{"a run whose second round needs nothing closes needing what the first asked for",
			append(slices.Clone(twoRounds), summary(2, 2, seam.NeedNone, etl), seam.ApplyStarted{Round: 2},
				seam.RoundFinished{Round: 2, Applied: []unit.Path{etl}}, seam.RunFinished{End: seam.StateDone, Round: 2, Rounds: 2}),
			stance{seam.StateDone, 2, 2, seam.NeedClick, false, false}},
		{"a second round that needs nothing applies when it starts to",
			append(slices.Clone(twoRounds), summary(2, 2, seam.NeedNone, etl), seam.ApplyStarted{Round: 2}),
			stance{seam.StateApplying, 2, 2, seam.NeedNone, true, true}},
		{"a failure",
			[]seam.Event{apply(database, api), summary(1, 1, seam.NeedClick, database), asks(1, seam.NeedClick), approved,
				seam.UnitFailed{Unit: database, Phase: seam.PhaseApply, Round: 1, Applied: 3, Planned: 4},
				seam.UnitSkipped{Unit: api, Round: 1, Needs: database}, finished(seam.StateFailed)},
			stance{seam.StateFailed, 1, 1, seam.NeedClick, false, false}},
		{"an apply in a tier that allows it plans first, needing nothing",
			[]seam.Event{allowed(apply(api))},
			stance{seam.StatePlanning, 1, 1, seam.NeedNone, true, false}},
		{"4.S20 an apply in a tier that allows it applies when it starts to, with no summary",
			[]seam.Event{allowed(apply(api)), seam.ApplyStarted{Round: 1}},
			stance{seam.StateApplying, 1, 1, seam.NeedNone, true, true}},
		{"a destroy in a tier that allows it destroys when it starts to, with no summary",
			[]seam.Event{allowed(destroy(api)), seam.ApplyStarted{Round: 1}},
			stance{seam.StateDestroying, 1, 1, seam.NeedNone, true, true}},
		{"an apply in a tier that allows it is done",
			[]seam.Event{allowed(apply(api)), seam.ApplyStarted{Round: 1}, seam.UnitApplied{Unit: api, Round: 1},
				seam.RoundFinished{Round: 1, Applied: []unit.Path{api}}, finished(seam.StateDone)},
			stance{seam.StateDone, 1, 1, seam.NeedNone, false, false}},
		{"an apply in a tier that asks can't start to apply before its plan",
			[]seam.Event{apply(api), seam.ApplyStarted{Round: 1}},
			stance{seam.StatePlanning, 1, 1, "", true, false}},
		{"a taken offer's next round in a tier that allows apply needs nothing",
			[]seam.Event{allowed(plan(database, etl)), summary(1, 2, seam.NeedClick, database), asks(1, seam.NeedClick), approved,
				seam.RoundFinished{Round: 1, Applied: []unit.Path{database}, Waiting: []seam.UnitWait{waits(etl)}}},
			stance{seam.StatePlanning, 2, 2, seam.NeedNone, true, false}},
		{"an apply cancelled while it applies changes nothing once its round finishes, keeping its need",
			append(slices.Clone(clickApply), approved, cancel, seam.UnitApplied{Unit: api, Round: 1},
				seam.RoundFinished{Round: 1, Applied: []unit.Path{api}}),
			stance{seam.StateCancelling, 1, 1, seam.NeedClick, true, false}},
		{"an apply whose plan needs the click can't start to apply unasked",
			[]seam.Event{apply(api), summary(1, 1, seam.NeedClick, api), seam.ApplyStarted{Round: 1}},
			stance{seam.StatePlanning, 1, 1, seam.NeedClick, true, false}},
		{"a plan can't start to apply",
			[]seam.Event{plan(api), summary(1, 1, seam.NeedNone, api), seam.ApplyStarted{Round: 1}},
			stance{seam.StatePlanning, 1, 1, seam.NeedNone, false, false}},
		{"an approval after a rejection changes nothing",
			append(slices.Clone(clickApply), rejected, approved),
			stance{seam.StateRejected, 1, 1, seam.NeedClick, false, false}},
		{"an approval of a question the run never asked changes nothing",
			append(slices.Clone(clickApply), answered(seam.AnswerApproved, q2)),
			stance{seam.StateWaiting, 1, 1, seam.NeedClick, true, false}},
		{"a close of an end a run can't close with changes nothing",
			[]seam.Event{apply(api), seam.RunFinished{End: seam.StateApplying}},
			stance{seam.StatePlanning, 1, 1, "", true, false}},
		{"a live run's close can't say it was rejected",
			[]seam.Event{apply(api), finished(seam.StateRejected)},
			stance{seam.StatePlanning, 1, 1, "", true, false}},
		{"a close can't say cancelled before a cancel lands",
			[]seam.Event{apply(api), finished(seam.StateCancelled)},
			stance{seam.StatePlanning, 1, 1, "", true, false}},
		{"a close can't say done while the run asks",
			append(slices.Clone(clickApply), finished(seam.StateDone)),
			stance{seam.StateWaiting, 1, 1, seam.NeedClick, true, false}},
		{"a close can say failed while the run asks",
			append(slices.Clone(clickApply), finished(seam.StateFailed)),
			stance{seam.StateFailed, 1, 1, seam.NeedClick, false, false}},
		{"a cancelling run's close says cancelled",
			append(slices.Clone(clickApply), approved, cancel, finished(seam.StateCancelled)),
			stance{seam.StateCancelled, 1, 1, seam.NeedClick, false, false}},
		{"a cancelling run's close can't say done",
			append(slices.Clone(clickApply), approved, cancel, finished(seam.StateDone)),
			stance{seam.StateCancelling, 1, 1, seam.NeedClick, true, true}},
		{"a cancelling run's close can't say failed",
			append(slices.Clone(clickApply), approved, cancel, finished(seam.StateFailed)),
			stance{seam.StateCancelling, 1, 1, seam.NeedClick, true, true}},
		{"a cancelling run's close can't say done though its process stopped",
			append(slices.Clone(clickApply), approved, cancel, seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, StoppedWhile: seam.StateApplying}),
			stance{seam.StateCancelling, 1, 1, seam.NeedClick, true, true}},
		{"a cancelling run whose process has gone closes failed, saying what it was doing",
			append(slices.Clone(clickApply), approved, cancel, seam.RunFinished{End: seam.StateFailed, Round: 1, Rounds: 1, StoppedWhile: seam.StateApplying}),
			stance{seam.StateFailed, 1, 1, seam.NeedClick, false, false}},
		{"a live run's close can't say done though its process stopped",
			append(slices.Clone(clickApply), approved, seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, StoppedWhile: seam.StateApplying}),
			stance{seam.StateApplying, 1, 1, seam.NeedClick, true, true}},
		{"a cancelling run's close can't say cancelled though its process stopped",
			append(slices.Clone(clickApply), approved, cancel, seam.RunFinished{End: seam.StateCancelled, Round: 1, Rounds: 1, StoppedWhile: seam.StateApplying}),
			stance{seam.StateCancelling, 1, 1, seam.NeedClick, true, true}},
		{"an ended run's close can't say how it ended though its process stopped",
			append(slices.Clone(clickApply), rejected, seam.RunFinished{End: seam.StateRejected, Round: 1, Rounds: 1, StoppedWhile: seam.StateWaiting}),
			stance{seam.StateRejected, 1, 1, seam.NeedClick, false, false}},
		{"a live run's close says failed, saying what it was doing as its process stopped",
			append(slices.Clone(clickApply), approved, seam.RunFinished{End: seam.StateFailed, Round: 1, Rounds: 1, StoppedWhile: seam.StateApplying}),
			stance{seam.StateFailed, 1, 1, seam.NeedClick, false, false}},
		{"an ended run's close says how it ended",
			append(slices.Clone(clickApply), rejected, finished(seam.StateRejected)),
			stance{seam.StateRejected, 1, 1, seam.NeedClick, false, false}},
		{"an apply-phase unit event while the run plans changes nothing",
			[]seam.Event{apply(api), seam.UnitStarted{Unit: api, Phase: seam.PhaseApply, Round: 1}},
			stance{seam.StatePlanning, 1, 1, "", true, false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stanceOf(fold(t, tt.events...)); got != tt.want {
				t.Errorf("Fold() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// An ended run's close that says another end than the run's is refused, so
// a record written by hand can't recast how a run ended.
func TestFoldTakesAnEndedRunsCloseOnlyWhereItSaysHowItEnded(t *testing.T) {
	st := fold(t, apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), rejected, finished(seam.StateDone))

	if st.Finished != nil || st.State != seam.StateRejected {
		t.Errorf("Fold() = %s closed %+v, want rejected, the close saying done refused", st.State, st.Finished)
	}
}

func TestFoldKeepsTheFirstAnswer(t *testing.T) {
	late := answered(seam.AnswerRejected, q1)

	st := fold(t, apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), approved, late)

	want := record.Answer{Answered: approved, At: epoch.Add(3 * time.Minute)}
	if st.Answer == nil || *st.Answer != want {
		t.Errorf("Fold().Answer = %+v, want the first, %+v", st.Answer, want)
	}
}

func TestFoldTakesTheFirstClose(t *testing.T) {
	first := seam.RunFinished{End: seam.StateFailed, Round: 1, Rounds: 1, StoppedWhile: seam.StatePlanning}

	st := fold(t, apply(api), first, finished(seam.StateDone))

	if st.Finished == nil || st.Finished.End != seam.StateFailed || st.Finished.StoppedWhile != seam.StatePlanning {
		t.Errorf("Fold().Finished = %+v, want the first close, %+v", st.Finished, first)
	}
}

func TestFoldDatesAnExpiryAtThePlansExpiry(t *testing.T) {
	st := fold(t, apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick),
		seam.NoteAttached{Text: "later"}, seam.NoteAttached{Text: "later still"}, expired)

	expiry := epoch.Add(time.Hour)
	if st.Answer == nil || !st.Answer.At.Equal(expiry) {
		t.Errorf("Fold().Answer = %+v, want expired at %v", st.Answer, expiry)
	}
	if !st.EndedAt.Equal(expiry) {
		t.Errorf("Fold().EndedAt = %v, want the plan's expiry, %v", st.EndedAt, expiry)
	}
}

// A round's finish clears its answer, need and expiry; the run keeps every
// answer, each naming its question.
func TestFoldKeepsAnswersPerRound(t *testing.T) {
	second := answered(seam.AnswerApproved, q2)

	st := fold(t, apply(database, etl), summary(1, 2, seam.NeedClick, database), asks(1, seam.NeedClick), approved,
		seam.RoundFinished{Round: 1, Waiting: []seam.UnitWait{waits(etl)}})

	if st.Answer != nil || st.Needs != "" || !st.ExpiresAt.IsZero() {
		t.Errorf("Fold() after round 1 = answer %+v, needs %q, expiry %v, want each cleared", st.Answer, st.Needs, st.ExpiresAt)
	}

	st = fold(t, apply(database, etl), summary(1, 2, seam.NeedClick, database), asks(1, seam.NeedClick), approved,
		seam.RoundFinished{Round: 1, Waiting: []seam.UnitWait{waits(etl)}}, summary(2, 2, seam.NeedClick, etl),
		asks(2, seam.NeedClick), second)

	var got []seam.Answered
	for _, a := range st.Answers {
		got = append(got, a.Answered)
	}
	if want := []seam.Answered{approved, second}; !slices.Equal(got, want) {
		t.Errorf("Fold().Answers = %+v, want each round's, %+v", got, want)
	}
	if st.Question != q2 {
		t.Errorf("Fold().Question = %+v, want round 2's, %+v", st.Question, q2)
	}
}

func TestFoldRecordsTheCancelWhoGaveItAndWhatTheRunWasDoing(t *testing.T) {
	st := fold(t, apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), cancel)

	want := record.Cancel{Requested: cancel, At: epoch.Add(3 * time.Minute), While: seam.StateWaiting}
	if st.Cancel == nil || *st.Cancel != want {
		t.Errorf("Fold().Cancel = %+v, want %+v", st.Cancel, want)
	}
	if !st.EndedAt.Equal(want.At) {
		t.Errorf("Fold().EndedAt = %v, want the cancel's time, %v", st.EndedAt, want.At)
	}
}

func TestFoldKeepsEveryNoteInOrder(t *testing.T) {
	st := fold(t, apply(api), seam.NoteAttached{Text: "first"}, finished(seam.StateDone), seam.NoteAttached{Text: "second"})

	want := []record.Note{{Text: "first", At: epoch.Add(time.Minute)}, {Text: "second", At: epoch.Add(3 * time.Minute)}}
	if !slices.Equal(st.Notes, want) {
		t.Errorf("Fold().Notes = %+v, want %+v", st.Notes, want)
	}
}

func TestFoldKeepsTheLatestSummaryAndExpiry(t *testing.T) {
	st := fold(t, apply(api), summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin))

	if st.Summary == nil || st.Summary.Needs != seam.NeedClickAndSignin {
		t.Errorf("Fold().Summary = %+v, want round 1's", st.Summary)
	}
	if want := epoch.Add(time.Hour); !st.ExpiresAt.Equal(want) {
		t.Errorf("Fold().ExpiresAt = %v, want %v", st.ExpiresAt, want)
	}
}

// 4.5.8: the question asks what it asks, which may be less than its plan
// needs; the run waits on the question's.
func TestFoldTakesTheQuestionsNeedOverThePlans(t *testing.T) {
	st := fold(t, apply(api), summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClick), approved)

	if st.State != seam.StateApplying {
		t.Errorf("Fold() of a sign-in plan asking the click alone, approved = %s, want applying", st.State)
	}
}

// 4.2.5, 4.8.4: an apply and a destroy apply, and a plan does once its
// offer is taken, as it runs again: an apply.
func TestARunAppliesAsItRunsAgain(t *testing.T) {
	tests := []struct {
		name   string
		events []seam.Event
		want   bool
	}{
		{"an apply", []seam.Event{apply(api)}, true},
		{"a destroy", []seam.Event{destroy(api)}, true},
		{"a plan", []seam.Event{plan(api)}, false},
		{"a plan's offer standing", []seam.Event{plan(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick)}, false},
		{"a plan's offer taken", []seam.Event{plan(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), approved}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := fold(t, tt.events...)
			if got, again := st.Applies(), st.Rerun().Verb; got != tt.want || got != (again != config.VerbPlan) {
				t.Errorf("Applies() = %v, running again as %s; want %v, as it runs again", got, again, tt.want)
			}
		})
	}
}

func TestOnlyAWaitingRunOrAStandingOfferAwaitsApproval(t *testing.T) {
	tests := []struct {
		name   string
		events []seam.Event
		want   bool
	}{
		{"waiting for the click", []seam.Event{apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick)}, true},
		{"a plan's offer", []seam.Event{plan(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick)}, true},
		{"planning", []seam.Event{apply(api)}, false},
		{"waiting for the sign-in",
			[]seam.Event{apply(api), summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin), approved}, false},
		{"expired", []seam.Event{apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), expired}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fold(t, tt.events...).AwaitsApproval(); got != tt.want {
				t.Errorf("AwaitsApproval() = %v, want %v", got, tt.want)
			}
		})
	}
}

// A question's delete sign-in is told given once it's in, and not before.
func TestFoldKeepsWhetherTheQuestionsDeleteSigninWasGiven(t *testing.T) {
	asked := []seam.Event{apply(api), summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin), approved}
	if st := fold(t, asked...); st.SignedIn {
		t.Errorf("before the delete sign-in, SignedIn = true, want false")
	}
	if st := fold(t, append(asked, seam.SignInStarted{User: "acme-prod-delete"}, seam.SignedIn{User: "acme-prod-delete"})...); !st.SignedIn {
		t.Errorf("once the delete sign-in is in, SignedIn = false, want true")
	}
}

// 87.6: an expired run's round reads how far it had come, the same
// wherever it's told: a plan's offer not taken; a round not approved; or
// approved, waiting for the delete sign-in where it needed one not given,
// or else not applied.
func TestFoldTellsHowFarAnExpiredRoundHadCome(t *testing.T) {
	signIn := []seam.Event{apply(api), summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin), approved}
	tests := []struct {
		name   string
		events []seam.Event
		want   seam.Lapse
	}{
		{"a plan's offer not taken", []seam.Event{plan(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), expired}, seam.LapsePlan},
		{"a plan's offer taken, its apply not begun",
			[]seam.Event{plan(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), approved, expired}, seam.LapseApproved},
		{"not approved", []seam.Event{apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), expired}, seam.LapseUnapproved},
		{"approved, not applied",
			[]seam.Event{apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), approved, expired}, seam.LapseApproved},
		{"waiting for the delete sign-in", append(slices.Clone(signIn), expired), seam.LapseSigningIn},
		{"its delete sign-in given, not applied",
			append(slices.Clone(signIn), seam.SignInStarted{User: "acme-prod-delete"}, seam.SignedIn{User: "acme-prod-delete"}, expired),
			seam.LapseApproved},
		{"approved, held for the apply login",
			[]seam.Event{apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), approved,
				seam.ClickHeld{Question: q1, Profile: "acme-prod-apply"}, expired}, seam.LapseApproved},
		{"a later round, after an earlier one's approval",
			[]seam.Event{apply(database, etl), summary(1, 2, seam.NeedClick, database), asks(1, seam.NeedClick), approved,
				seam.RoundFinished{Round: 1, Waiting: []seam.UnitWait{waits(etl)}}, summary(2, 2, seam.NeedClick, etl),
				asks(2, seam.NeedClick), answered(seam.AnswerExpired, q2)}, seam.LapseUnapproved},
		{"a destroy, waiting for the delete sign-in",
			[]seam.Event{destroy(api), summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin), approved, expired},
			seam.LapseSigningIn},
		{"a destroy not approved",
			[]seam.Event{destroy(api), summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin), expired},
			seam.LapseUnapproved},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := fold(t, tt.events...)
			if st.State != seam.StateExpired {
				t.Fatalf("Fold() = %s, want expired", st.State)
			}
			if got := st.Lapse(); got != tt.want {
				t.Errorf("Lapse() = %d, want %d", got, tt.want)
			}
		})
	}
}
