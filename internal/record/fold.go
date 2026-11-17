package record

import (
	"slices"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// RunState is a run as its events leave it (3.4.3, 3.4.4).
type RunState struct {
	seam.RunStarted
	StartedAt time.Time
	State     seam.State
	// Round is the round the run is in, of the Rounds it has so far (4.5.7).
	Round  int
	Rounds int
	// Needs is what the round's approval needs: none from the start in a
	// tier that allows the verb; the plan's need once its Summary is in, and
	// the question's once it's asked (4.5.8). The round's finish clears it.
	Needs seam.Need
	// ExpiresAt is when the round's plan expires, zero before it's planned
	// and once the round is done.
	ExpiresAt time.Time
	EndedAt   time.Time
	// OfferTaken is whether the run is a plan whose offer was taken, which
	// applies now and holds its units as an apply does (4.2.5).
	OfferTaken bool
	// Summary is the latest round's, nil before one is planned.
	Summary *seam.Summary
	// Question is the latest question the run asked, zero before it asks.
	Question seam.Question
	// Answer is the answer to the round's question, nil until one lands; the
	// round's finish clears it.
	Answer *Answer
	// Answers are every answer that landed on the run, in order, each naming
	// the question it answered.
	Answers []Answer
	// Cancel is the cancel that landed on the run, nil where none has.
	Cancel *Cancel
	Notes  []Note
	// Finished is the run's close, nil until it's written.
	Finished *seam.RunFinished
}

// Answer is an answer that landed on one of a run's questions, and when. An
// expiry's time is the plan's expiry, whenever it was recorded.
type Answer struct {
	Answered seam.Answered
	At       time.Time
}

// Cancel is a cancel that landed on a run, when, and what the run was doing
// then.
type Cancel struct {
	Requested seam.CancelRequested
	At        time.Time
	While     seam.State
}

// Note is the agent's note on a run, and when it was attached.
type Note struct {
	Text string
	At   time.Time
}

// Fold is the state entries leave a run in, read in order.
func Fold(entries []seam.Entry) RunState {
	var s RunState
	for _, e := range entries {
		s.Apply(e)
	}
	return s
}

// Apply folds e into the run's state. An event the state doesn't take
// changes nothing, so the first answer to land wins (4.4.8) even in a record
// written by hand.
func (s *RunState) Apply(e seam.Entry) {
	if !s.takes(e.Event) {
		return
	}
	switch ev := e.Event.(type) {
	case seam.RunStarted:
		s.start(ev, e.Time)
	case seam.Summary:
		s.summarise(ev)
	case seam.ApprovalWaiting:
		s.ask(ev)
	case seam.ApplyStarted, seam.SignedIn:
		s.State = s.applyState()
	case seam.Answered:
		s.answer(ev, e.Time)
	case seam.CancelRequested:
		s.cancel(ev, e.Time)
	case seam.RoundFinished:
		s.finishRound(ev)
	case seam.RunFinished:
		s.finish(ev, e.Time)
	case seam.NoteAttached:
		s.Notes = append(slices.Clip(s.Notes), Note{Text: ev.Text, At: e.Time})
	}
}

// takes reports whether a run in s takes e.
func (s RunState) takes(e seam.Event) bool {
	switch ev := e.(type) {
	case seam.RunStarted:
		return s.State == ""
	case seam.NoteAttached:
		return s.State != ""
	case seam.RunFinished:
		return s.State != "" && s.Finished == nil
	case seam.Summary:
		return s.State == seam.StatePlanning && ev.Round == s.Round
	case seam.ApprovalWaiting:
		return s.State == seam.StatePlanning && ev.Round == s.Round
	case seam.ApplyStarted:
		return s.mayApply(ev.Round)
	case seam.Answered:
		return s.answerable(ev)
	case seam.CancelRequested:
		return s.Live() && s.State != seam.StateCancelling
	case seam.SignInStarted, seam.SignedIn:
		return s.State == seam.StateSigningIn
	case seam.RoundFinished:
		return ev.Round == s.Round && (s.applying() || s.State == seam.StateCancelling)
	case seam.UnitStarted, seam.UnitOutput, seam.UnitPlanned, seam.UnitApplied, seam.UnitFailed,
		seam.UnitSkipped, seam.UnitExcluded, seam.Progress:
		return s.running()
	}
	return false
}

// folds reports whether e is an event a run's state folds from: the rest,
// a unit's progress and output and the sign-in under way, leave it as it
// was.
func folds(e seam.Event) bool {
	switch e.Type() {
	case seam.TypeRunStarted, seam.TypeSummary, seam.TypeApprovalWaiting, seam.TypeApplyStarted,
		seam.TypeAnswered, seam.TypeCancelRequested, seam.TypeSignedIn, seam.TypeRoundFinished,
		seam.TypeRunFinished, seam.TypeNoteAttached:
		return true
	case seam.TypeUnitStarted, seam.TypeUnitOutput, seam.TypeUnitPlanned, seam.TypeUnitApplied,
		seam.TypeUnitFailed, seam.TypeUnitSkipped, seam.TypeUnitExcluded, seam.TypeProgress,
		seam.TypeSignInStarted:
		return false
	}
	return false
}

// Live reports whether the run has started and not ended.
func (s RunState) Live() bool { return s.State != "" && !s.State.Ended() }

// Holds reports whether the run holds its units against other applies and
// destroys: an apply or destroy from its start to its end, while it plans,
// waits and applies, and a plan once its offer is taken (4.2.3, 4.2.5).
func (s RunState) Holds() bool {
	return s.Live() && (s.Verb != config.VerbPlan || s.OfferTaken)
}

// Changing reports whether the run is changing the units it holds, which
// refuses a plan of them (4.2.4): applying or destroying them, or cancelling
// where it was applying or destroying when the cancel landed.
func (s RunState) Changing() bool { return s.Holds() && s.doing().Changing() }

// AwaitsApproval reports whether approve acts on the run: it waits for the
// click, or a plan's offer stands (4.4.6, 4.7.9).
func (s RunState) AwaitsApproval() bool {
	return s.State == seam.StateWaiting || s.State == seam.StatePlanned
}

// AnswerTo is the latest answer that landed on question q, nil where none
// did.
func (s RunState) AnswerTo(q seam.Question) *Answer {
	for i := len(s.Answers) - 1; i >= 0; i-- {
		if s.Answers[i].Answered.Question == q {
			return &s.Answers[i]
		}
	}
	return nil
}

// UnitPaths are the paths of the run's units.
func (s RunState) UnitPaths() []unit.Path { return unitPaths(s.Units) }

// doing is what the run is doing: for a cancelling run, what it was doing
// when the cancel landed.
func (s RunState) doing() seam.State {
	if s.State == seam.StateCancelling && s.Cancel != nil {
		return s.Cancel.While
	}
	return s.State
}

// running reports whether units may be planning or applying in the run.
func (s RunState) running() bool {
	return s.State == seam.StatePlanning || s.applying() || s.State == seam.StateCancelling
}

func (s RunState) applying() bool {
	return s.State == seam.StateApplying || s.State == seam.StateDestroying
}

// mayApply reports whether the run may begin round's apply without asking:
// it plans that round, holds its units, and its plan needs nothing.
func (s RunState) mayApply(round int) bool {
	return s.State == seam.StatePlanning && s.Holds() && round == s.Round &&
		s.Summary != nil && s.Summary.Round == round && s.Summary.Needs == seam.NeedNone
}

// answerable reports whether the answer lands: it answers the question the
// run asks, and the run's state takes it.
func (s RunState) answerable(ev seam.Answered) bool {
	if s.Question.IsZero() || ev.Question != s.Question {
		return false
	}
	switch ev.Answer {
	case seam.AnswerApproved:
		return s.AwaitsApproval()
	case seam.AnswerRejected, seam.AnswerExpired:
		return s.State.Asking()
	}
	return false
}

// lapsed reports whether the run's question has outlived its plan at now.
func (s RunState) lapsed(now time.Time) bool {
	return s.State.Asking() && !s.ExpiresAt.IsZero() && !now.Before(s.ExpiresAt)
}

func (s *RunState) start(ev seam.RunStarted, at time.Time) {
	s.RunStarted = ev
	s.StartedAt = at
	s.Round, s.Rounds = 1, 1
	s.State = seam.StatePlanning
	s.Needs = s.tierNeed()
}

// tierNeed is what a round needs before its plan says: none for an apply or
// destroy its tier allows, unknown otherwise.
func (s RunState) tierNeed() seam.Need {
	if s.Verb != config.VerbPlan && s.Levels.For(s.Verb) == config.LevelAllow {
		return seam.NeedNone
	}
	return ""
}

func (s *RunState) summarise(ev seam.Summary) {
	s.Summary = &ev
	s.Rounds = max(s.Rounds, ev.Rounds)
	s.Needs = ev.Needs
	s.ExpiresAt = ev.ExpiresAt
}

func (s *RunState) ask(ev seam.ApprovalWaiting) {
	s.Question = seam.Question{Round: ev.Round, Seq: s.Question.Seq + 1}
	s.Needs = ev.Needs
	s.ExpiresAt = ev.ExpiresAt
	s.Answer = nil
	s.State = seam.StateWaiting
	if s.Verb == config.VerbPlan && !s.OfferTaken {
		s.State = seam.StatePlanned
	}
}

func (s *RunState) answer(ev seam.Answered, at time.Time) {
	a := Answer{Answered: ev, At: at}
	switch ev.Answer {
	case seam.AnswerApproved:
		s.OfferTaken = s.OfferTaken || s.State == seam.StatePlanned
		s.State = s.applyState()
		if s.Needs == seam.NeedClickAndSignin {
			s.State = seam.StateSigningIn
		}
	case seam.AnswerRejected:
		s.end(seam.StateRejected, at)
	case seam.AnswerExpired:
		if !s.ExpiresAt.IsZero() {
			a.At = s.ExpiresAt
		}
		s.end(seam.StateExpired, a.At)
	}
	s.Answer = &a
	s.Answers = append(slices.Clip(s.Answers), a)
}

func (s *RunState) cancel(ev seam.CancelRequested, at time.Time) {
	s.Cancel = &Cancel{Requested: ev, At: at, While: s.State}
	if s.State.Asking() {
		s.end(seam.StateCancelled, at)
		return
	}
	s.State = seam.StateCancelling
}

func (s *RunState) finishRound(ev seam.RoundFinished) {
	s.Answer = nil
	s.Needs = s.tierNeed()
	s.ExpiresAt = time.Time{}
	if len(ev.Waiting) == 0 || !s.applying() {
		return
	}
	s.State = seam.StatePlanning
	s.Round = ev.Round + 1
	s.Rounds = max(s.Rounds, s.Round)
}

// finish closes the run. A close that says no end is a failure.
func (s *RunState) finish(ev seam.RunFinished, at time.Time) {
	s.Finished = &ev
	if !s.Live() {
		return
	}
	end := ev.End
	if !end.Ended() {
		end = seam.StateFailed
	}
	s.end(end, at)
}

func (s *RunState) end(state seam.State, at time.Time) {
	s.State = state
	s.EndedAt = at
}

// applyState is the state of the run while it applies: destroying for a
// destroy, applying otherwise.
func (s RunState) applyState() seam.State {
	if s.Verb == config.VerbDestroy {
		return seam.StateDestroying
	}
	return seam.StateApplying
}

func unitPaths(units []seam.Unit) []unit.Path {
	paths := make([]unit.Path, len(units))
	for i, u := range units {
		paths[i] = u.Path
	}
	return paths
}
