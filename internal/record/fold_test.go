package record_test

import (
	"testing"
	"time"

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
	roundOne := seam.RoundFinished{Round: 1, Applied: []unit.Path{database},
		Waiting: []seam.UnitWait{{Unit: etl, Reason: seam.WaitReasonMockOutputs, From: []unit.Path{stream}}}}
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
			[]seam.Event{plan(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick)},
			stance{seam.StatePlanned, 1, 1, seam.NeedClick, false, false}},
		{"a plan's offer expires",
			[]seam.Event{plan(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), expired},
			stance{seam.StateExpired, 1, 1, seam.NeedClick, false, false}},
		{"a plan's offer taken applies, holding its units",
			[]seam.Event{plan(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), approved},
			stance{seam.StateApplying, 1, 1, seam.NeedClick, true, true}},
		{"a plan's offer taken goes on to the sign-in",
			[]seam.Event{plan(api), summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin), approved},
			stance{seam.StateSigningIn, 1, 1, seam.NeedClickAndSignin, true, false}},
		{"a plan cancelled while planning holds nothing",
			[]seam.Event{plan(api), cancel},
			stance{seam.StateCancelling, 1, 1, "", false, false}},
		{"an apply holds its units while it plans",
			[]seam.Event{apply(api)},
			stance{seam.StatePlanning, 1, 1, "", true, false}},
		{"an apply waits for the click",
			[]seam.Event{apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick)},
			stance{seam.StateWaiting, 1, 1, seam.NeedClick, true, false}},
		{"an apply approved applies",
			[]seam.Event{apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), approved},
			stance{seam.StateApplying, 1, 1, seam.NeedClick, true, true}},
		{"an apply approved and applied is done",
			[]seam.Event{apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), approved,
				seam.UnitApplied{Unit: api, Round: 1}, seam.RoundFinished{Round: 1, Applied: []unit.Path{api}}, finished(seam.StateDone)},
			stance{seam.StateDone, 1, 1, seam.NeedClick, false, false}},
		{"an apply rejected",
			[]seam.Event{apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), rejected},
			stance{seam.StateRejected, 1, 1, seam.NeedClick, false, false}},
		{"an apply cancelled while it waits ends at once",
			[]seam.Event{apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), cancel},
			stance{seam.StateCancelled, 1, 1, seam.NeedClick, false, false}},
		{"an apply cancelled while it applies is cancelling",
			[]seam.Event{apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), approved, cancel},
			stance{seam.StateCancelling, 1, 1, seam.NeedClick, true, true}},
		{"an apply cancelled while it applies ends once its units finish",
			[]seam.Event{apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), approved, cancel,
				seam.UnitApplied{Unit: api, Round: 1}, finished(seam.StateCancelled)},
			stance{seam.StateCancelled, 1, 1, seam.NeedClick, false, false}},
		{"an apply waiting for the sign-in",
			[]seam.Event{apply(api), summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin), approved},
			stance{seam.StateSigningIn, 1, 1, seam.NeedClickAndSignin, true, false}},
		{"a destroy signed in destroys",
			[]seam.Event{destroy(api), summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin), approved,
				seam.SignInStarted{User: "acme-prod-delete"}, seam.SignedIn{User: "acme-prod-delete"}},
			stance{seam.StateDestroying, 1, 1, seam.NeedClickAndSignin, true, true}},
		{"a round with units waiting plans the next",
			[]seam.Event{apply(database, etl), summary(1, 2, seam.NeedClick, database), asks(1, seam.NeedClick), approved, roundOne},
			stance{seam.StatePlanning, 2, 2, seam.NeedClick, true, false}},
		{"the second round asks again",
			[]seam.Event{apply(database, etl), summary(1, 2, seam.NeedClick, database), asks(1, seam.NeedClick), approved, roundOne,
				summary(2, 2, seam.NeedClick, etl), asks(2, seam.NeedClick)},
			stance{seam.StateWaiting, 2, 2, seam.NeedClick, true, false}},
		{"two rounds done",
			[]seam.Event{apply(database, etl), summary(1, 2, seam.NeedClick, database), asks(1, seam.NeedClick), approved, roundOne,
				summary(2, 2, seam.NeedClick, etl), asks(2, seam.NeedClick), approved, finished(seam.StateDone)},
			stance{seam.StateDone, 2, 2, seam.NeedClick, false, false}},
		{"a failure",
			[]seam.Event{apply(database, api), summary(1, 1, seam.NeedClick, database), asks(1, seam.NeedClick), approved,
				seam.UnitFailed{Unit: database, Phase: seam.PhaseApply, Round: 1, Applied: 3, Planned: 4},
				seam.UnitSkipped{Unit: api, Round: 1, Needs: database}, finished(seam.StateFailed)},
			stance{seam.StateFailed, 1, 1, seam.NeedClick, false, false}},
		{"an apply in a tier that allows it applies from the start",
			[]seam.Event{allowed(apply(api))},
			stance{seam.StateApplying, 1, 1, "", true, true}},
		{"a destroy in a tier that allows it destroys from the start",
			[]seam.Event{allowed(destroy(api))},
			stance{seam.StateDestroying, 1, 1, "", true, true}},
		{"an approval after a rejection changes nothing",
			[]seam.Event{apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), rejected, approved},
			stance{seam.StateRejected, 1, 1, seam.NeedClick, false, false}},
		{"a close of an unknown end reads as failed",
			[]seam.Event{apply(api), seam.RunFinished{End: seam.StateApplying}},
			stance{seam.StateFailed, 1, 1, "", false, false}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := stanceOf(fold(tt.events...)); got != tt.want {
				t.Errorf("Fold() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestFoldKeepsTheFirstAnswer(t *testing.T) {
	late := seam.Answered{Answer: seam.AnswerRejected, By: seam.ByAgent, Via: seam.ViaApprove}

	st := fold(apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), approved, late)

	want := record.Answer{Answered: approved, At: epoch.Add(3 * time.Minute)}
	if st.Answer == nil || *st.Answer != want {
		t.Errorf("Fold().Answer = %+v, want the first, %+v", st.Answer, want)
	}
}

func TestFoldDatesAnExpiryAtThePlansExpiry(t *testing.T) {
	st := fold(apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick),
		seam.Progress{}, seam.Progress{}, seam.Progress{}, expired)

	expiry := epoch.Add(time.Hour)
	if st.Answer == nil || !st.Answer.At.Equal(expiry) {
		t.Errorf("Fold().Answer = %+v, want expired at %v", st.Answer, expiry)
	}
	if !st.EndedAt.Equal(expiry) {
		t.Errorf("Fold().EndedAt = %v, want the plan's expiry, %v", st.EndedAt, expiry)
	}
}

func TestFoldClearsTheAnswerForANewQuestion(t *testing.T) {
	st := fold(apply(database, etl), summary(1, 2, seam.NeedClick, database), asks(1, seam.NeedClick), approved,
		seam.RoundFinished{Round: 1, Waiting: []seam.UnitWait{{Unit: etl}}}, summary(2, 2, seam.NeedClick, etl), asks(2, seam.NeedClick))

	if st.Answer != nil {
		t.Errorf("Fold().Answer = %+v, want none for round 2's question", st.Answer)
	}
}

func TestFoldRecordsTheCancelAndWhoGaveIt(t *testing.T) {
	st := fold(apply(api), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), cancel)

	want := record.Cancel{CancelRequested: cancel, At: epoch.Add(3 * time.Minute)}
	if st.Cancel == nil || *st.Cancel != want {
		t.Errorf("Fold().Cancel = %+v, want %+v", st.Cancel, want)
	}
	if !st.EndedAt.Equal(want.At) {
		t.Errorf("Fold().EndedAt = %v, want the cancel's time, %v", st.EndedAt, want.At)
	}
}

func TestFoldKeepsEveryNoteInOrder(t *testing.T) {
	st := fold(apply(api), seam.NoteAttached{Text: "first"}, finished(seam.StateDone), seam.NoteAttached{Text: "second"})

	want := []record.Note{{Text: "first", At: epoch.Add(time.Minute)}, {Text: "second", At: epoch.Add(3 * time.Minute)}}
	if len(st.Notes) != len(want) || st.Notes[0] != want[0] || st.Notes[1] != want[1] {
		t.Errorf("Fold().Notes = %+v, want %+v", st.Notes, want)
	}
}

func TestFoldKeepsTheLatestSummaryAndExpiry(t *testing.T) {
	st := fold(apply(api), summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin))

	if st.Summary == nil || st.Summary.Needs != seam.NeedClickAndSignin {
		t.Errorf("Fold().Summary = %+v, want round 1's", st.Summary)
	}
	if want := epoch.Add(time.Hour); !st.ExpiresAt.Equal(want) {
		t.Errorf("Fold().ExpiresAt = %v, want %v", st.ExpiresAt, want)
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
			if got := fold(tt.events...).AwaitsApproval(); got != tt.want {
				t.Errorf("AwaitsApproval() = %v, want %v", got, tt.want)
			}
		})
	}
}
