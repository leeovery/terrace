package record

import (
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
	// Needs and ExpiresAt are the latest round's: what its approval needs, and
	// when its plan expires, zero before it's planned.
	Needs     seam.Need
	ExpiresAt time.Time
	EndedAt   time.Time
	// OfferTaken is whether the run is a plan whose offer was taken, which
	// applies now and holds its units as an apply does (4.2.5).
	OfferTaken bool
	// Summary is the latest round's, nil before one is planned.
	Summary *seam.Summary
	// Answer is the answer to the run's current question, nil until one
	// lands; a new question clears it.
	Answer *Answer
	// Cancel is the cancel that landed on the run, nil where none has.
	Cancel *Cancel
	Notes  []Note
	// Finished is the run's close, nil until it's written.
	Finished *seam.RunFinished
}

// Answer is an answer that landed on a run's question, and when. An expiry's
// time is the plan's expiry, whenever it was recorded.
type Answer struct {
	seam.Answered
	At time.Time
}

// Cancel is a cancel that landed on a run, and when.
type Cancel struct {
	seam.CancelRequested
	At time.Time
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

// Apply folds e into the run's state. An event the run's state doesn't allow
// changes nothing, so the first answer to land wins (4.4.8) even in a record
// written by hand.
func (s *RunState) Apply(e seam.Entry) {
	switch ev := e.Event.(type) {
	case seam.RunStarted:
		s.start(ev, e.Time)
	case seam.Summary:
		s.summarise(ev)
	case seam.ApprovalWaiting:
		s.ask(ev)
	case seam.Answered:
		s.answer(ev, e.Time)
	case seam.CancelRequested:
		s.cancel(ev, e.Time)
	case seam.SignedIn:
		if s.State == seam.StateSigningIn {
			s.State = s.applyState()
		}
	case seam.RoundFinished:
		s.finishRound(ev)
	case seam.RunFinished:
		s.finish(ev, e.Time)
	case seam.NoteAttached:
		s.Notes = append(s.Notes, Note{Text: ev.Text, At: e.Time})
	}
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
// refuses a plan of them (4.2.4).
func (s RunState) Changing() bool { return s.Holds() && s.State.Changing() }

// AwaitsApproval reports whether approve acts on the run: it waits for the
// click, or a plan's offer stands (4.4.6, 4.7.9).
func (s RunState) AwaitsApproval() bool {
	return s.State == seam.StateWaiting || s.State == seam.StatePlanned
}

// UnitPaths are the paths of the run's units.
func (s RunState) UnitPaths() []unit.Path { return unitPaths(s.Units) }

// lapsed reports whether the run's question has outlived its plan at now.
func (s RunState) lapsed(now time.Time) bool {
	return s.State.Asking() && !s.ExpiresAt.IsZero() && !now.Before(s.ExpiresAt)
}

func (s *RunState) start(ev seam.RunStarted, at time.Time) {
	if s.State != "" {
		return
	}
	s.RunStarted = ev
	s.StartedAt = at
	s.Round, s.Rounds = 1, 1
	s.State = seam.StatePlanning
	if ev.Verb != config.VerbPlan && ev.Levels.For(ev.Verb) == config.LevelAllow {
		s.State = s.applyState()
	}
}

func (s *RunState) summarise(ev seam.Summary) {
	if !s.Live() {
		return
	}
	s.Summary = &ev
	s.Round = ev.Round
	s.Rounds = max(s.Rounds, ev.Rounds)
	s.Needs = ev.Needs
	s.ExpiresAt = ev.ExpiresAt
}

func (s *RunState) ask(ev seam.ApprovalWaiting) {
	if s.State != seam.StatePlanning {
		return
	}
	s.Round = ev.Round
	s.Needs = ev.Needs
	s.ExpiresAt = ev.ExpiresAt
	s.Answer = nil
	s.State = seam.StateWaiting
	if s.Verb == config.VerbPlan && !s.OfferTaken {
		s.State = seam.StatePlanned
	}
}

func (s *RunState) answer(ev seam.Answered, at time.Time) {
	switch ev.Answer {
	case seam.AnswerApproved:
		if !s.AwaitsApproval() {
			return
		}
		s.OfferTaken = s.OfferTaken || s.State == seam.StatePlanned
		s.State = s.applyState()
		if s.Needs == seam.NeedClickAndSignin {
			s.State = seam.StateSigningIn
		}
	case seam.AnswerRejected:
		if !s.State.Asking() {
			return
		}
		s.end(seam.StateRejected, at)
	case seam.AnswerExpired:
		if !s.State.Asking() {
			return
		}
		if !s.ExpiresAt.IsZero() {
			at = s.ExpiresAt
		}
		s.end(seam.StateExpired, at)
	default:
		return
	}
	s.Answer = &Answer{Answered: ev, At: at}
}

func (s *RunState) cancel(ev seam.CancelRequested, at time.Time) {
	switch {
	case s.State.Asking():
		s.end(seam.StateCancelled, at)
	case s.Live() && s.State != seam.StateCancelling:
		s.State = seam.StateCancelling
	default:
		return
	}
	s.Cancel = &Cancel{CancelRequested: ev, At: at}
}

func (s *RunState) finishRound(ev seam.RoundFinished) {
	if len(ev.Waiting) == 0 || (s.State != seam.StateApplying && s.State != seam.StateDestroying) {
		return
	}
	s.State = seam.StatePlanning
	s.Round = ev.Round + 1
	s.Rounds = max(s.Rounds, s.Round)
}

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
