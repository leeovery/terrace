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
	// Needs is what the round's approval needs: none from the start where
	// the tier allows the verb; the plan's need once its Summary is in, and
	// the question's once it's asked (4.5.8). Its zero value is not known
	// yet, as before a run's plan in a tier that asks, and between rounds.
	// Once the run ends, it's the need of the last round that asked for
	// one, where one did (3.4.3). It's never written to a record.
	Needs seam.Need
	// ExpiresAt is when the round's plan expires, zero before it's planned
	// and once the round is done.
	ExpiresAt time.Time
	EndedAt   time.Time
	// OfferTaken is whether the run is a plan whose offer was taken, which
	// applies now and holds its units as an apply does (4.2.5).
	OfferTaken bool
	// Summary is the latest round's, nil before one is planned. Every state
	// the run hands out shares it, as a large plan's is large: it's read
	// only, and callers must never change it.
	Summary *seam.Summary
	// Question is the latest question the run asked, zero before it asks.
	Question seam.Question
	// SignInMissing is whether that question asks for a delete sign-in that
	// wasn't set up as the run started, so nothing can approve it (5.1.6).
	SignInMissing bool
	// SignedIn is whether that question's delete sign-in was given, false
	// where it asks for none.
	SignedIn bool
	// Answer is the answer to the round's question, nil until one lands; the
	// round's finish clears it.
	Answer *Answer
	// Answers are every answer that landed on the run, in order, each naming
	// the question it answered.
	Answers []Answer
	// Held is the click held for the apply profile's login, nil where none
	// is and once the run has ended. While it's held, the run waits again,
	// its click landed, and holds and changes its units as an apply does,
	// until its apply starts or its plan expires (4.4.7).
	Held *seam.ClickHeld
	// Cancel is the cancel that landed on the run, nil where none has.
	Cancel *Cancel
	Notes  []Note
	// Finished is the run's close, nil until it's written.
	Finished *seam.RunFinished
	// Unreadable is why the run's record can't be read past the lines the
	// rest of the state folds from, nil for a record read whole: an
	// *UnreadableError, wrapping ErrNoStart where its lines hold no start
	// this terrace knows. Such a run holds its units while its lease is held
	// or can't be probed: all of them where even its start can't be read.
	Unreadable error
	// Unsettled is why the run couldn't be brought up to date here, nil
	// where it was: its lease couldn't be probed, so its process is taken as
	// alive, or its close or expiry couldn't be recorded. A run read whole
	// holds its units as its state says, whatever this says.
	Unsettled error
	// held is whether a run whose record can't be read holds its units.
	held bool
	// begun is whether the round's apply has begun, with its ApplyStarted:
	// a round approved applies nothing before it.
	begun bool
	// asked is the need of the latest round whose plan or question asked
	// for one, which Needs is once the run ends.
	asked seam.Need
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
	// Stopped is whether the round that was running when it landed has
	// finished since, so nothing runs.
	Stopped bool
}

// Note is the agent's note on a run, and when it was attached.
type Note struct {
	Text string
	At   time.Time
}

// Rerun is the run as its next steps run it again: a plan whose offer was
// taken as the apply it became, of what's left (4.8.4).
func (s RunState) Rerun() seam.RunStarted {
	run := s.RunStarted
	if s.OfferTaken {
		run.Verb = config.VerbApply
	}
	return run
}

// Applies reports whether the run applies: an apply, a destroy, or a plan
// whose offer was taken, which applies as an apply does (4.2.5, 4.8.4).
func (s RunState) Applies() bool { return s.Rerun().Verb != config.VerbPlan }

// Fold is the state entries leave a run in, read in order.
func Fold(entries []seam.Entry) RunState {
	var s RunState
	for _, e := range entries {
		s.Apply(e)
	}
	return s
}

// Apply folds e into the run's state, keeping copies of what it holds. An
// event the state doesn't take changes nothing, so the first answer to land
// wins (4.4.8) even in a record written by hand.
func (s *RunState) Apply(e seam.Entry) {
	if change := transition(e); change != nil && s.takes(e.Event) {
		change(s)
	}
}

// transition is how e changes a run's state, nil for an event that leaves
// it as it was. It's the one place that says which events the state folds
// from.
func transition(e seam.Entry) func(*RunState) {
	switch ev := e.Event.(type) {
	case seam.RunStarted:
		return func(s *RunState) { s.start(ev.Clone(), e.Time) }
	case seam.Summary:
		return func(s *RunState) { s.summarise(ev.Clone()) }
	case seam.ApprovalWaiting:
		return func(s *RunState) { s.ask(ev) }
	case seam.ApplyStarted:
		return func(s *RunState) { s.State, s.Held, s.begun = s.ApplyState(), nil, true }
	case seam.SignedIn:
		return func(s *RunState) { s.State, s.SignedIn = s.ApplyState(), true }
	case seam.ClickHeld:
		return func(s *RunState) { s.State, s.Held = seam.StateWaiting, &ev }
	case seam.Answered:
		return func(s *RunState) { s.answer(ev, e.Time) }
	case seam.CancelRequested:
		return func(s *RunState) { s.cancel(ev, e.Time) }
	case seam.RoundFinished:
		return func(s *RunState) { s.finishRound(ev) }
	case seam.RunFinished:
		return func(s *RunState) { s.finish(ev.Clone(), e.Time) }
	case seam.NoteAttached:
		return func(s *RunState) { s.Notes = append(slices.Clip(s.Notes), Note{Text: ev.Text, At: e.Time}) }
	}
	return nil
}

// folds reports whether events of type t are ones a run's state folds from:
// the rest, a unit's progress and output and the sign-in under way, leave it
// as it was. It agrees with transition, which a test holds it to.
func folds(t seam.Type) bool {
	switch t {
	case seam.TypeRunStarted, seam.TypeSummary, seam.TypeApprovalWaiting, seam.TypeApplyStarted,
		seam.TypeAnswered, seam.TypeClickHeld, seam.TypeCancelRequested, seam.TypeSignedIn,
		seam.TypeRoundFinished, seam.TypeRunFinished, seam.TypeNoteAttached:
		return true
	case seam.TypeUnitStarted, seam.TypeUnitOutput, seam.TypeUnitPlanned, seam.TypeUnitApplied,
		seam.TypeUnitFailed, seam.TypeUnitSkipped, seam.TypeUnitExcluded, seam.TypeProgress,
		seam.TypeSignInStarted:
		return false
	}
	return false
}

// takes reports whether a run in s takes e.
func (s RunState) takes(e seam.Event) bool {
	switch ev := e.(type) {
	case seam.RunStarted:
		return s.State == ""
	case seam.NoteAttached:
		return s.State != ""
	case seam.RunFinished:
		return s.closes(ev)
	case seam.Summary:
		return s.State == seam.StatePlanning && ev.Round == s.Round
	case seam.ApprovalWaiting:
		return s.State == seam.StatePlanning && ev.Round == s.Round
	case seam.ApplyStarted:
		return s.mayApply(ev.Round) || (s.approvedUnbegun() || s.clickHeld()) && ev.Round == s.Round
	case seam.Answered:
		return s.answerable(ev)
	case seam.ClickHeld:
		return s.approvedUnbegun() && s.approved(ev.Question) && ev.Profile.Valid()
	case seam.CancelRequested:
		return s.Live() && s.State != seam.StateCancelling
	case seam.SignInStarted, seam.SignedIn:
		return s.State == seam.StateSigningIn
	case seam.RoundFinished:
		return ev.Round == s.Round && (s.applying() || s.State == seam.StateCancelling)
	case seam.UnitStarted:
		return s.runs(ev.Phase, ev.Round)
	case seam.UnitPlanned:
		return s.runs(seam.PhasePlan, ev.Round)
	case seam.UnitApplied:
		return s.runs(seam.PhaseApply, ev.Round)
	case seam.UnitFailed:
		return s.runs(ev.Phase, ev.Round)
	case seam.Progress:
		return s.runs(ev.Phase, ev.Round)
	case seam.UnitSkipped:
		return s.running() && ev.Round == s.Round
	case seam.UnitOutput, seam.UnitExcluded:
		return s.running()
	}
	return false
}

// closes reports whether close closes the run, the first close alone: on a
// live run, done or failed, but never done while it asks, and once a cancel
// has landed, which outranks every other end, cancelled, or the record's
// own close of a run whose process has gone, as goneClose says; on an ended
// run, its own end, whose close follows it. Only a failed close says what
// the run was doing as its process stopped (4.6.6).
func (s RunState) closes(close seam.RunFinished) bool {
	end := close.End
	switch {
	case s.State == "" || s.Finished != nil, close.StoppedWhile != "" && end != seam.StateFailed:
		return false
	case s.State.Ended():
		return end == s.State
	case s.Cancel != nil:
		return end == seam.StateCancelled || s.goneClose(close)
	case end == seam.StateDone:
		return !s.State.Asking()
	}
	return end == seam.StateFailed
}

// goneClose reports whether e is the record's own close of a run a cancel
// had landed on whose process has gone: failed, saying what the run was
// doing, as nobody knows whether the cancel's interrupt reached Terragrunt,
// which may have run on and applied everything (4.6.6). The record alone
// writes it: Append refuses it.
func (s RunState) goneClose(e seam.Event) bool {
	close, ok := e.(seam.RunFinished)
	return ok && s.Cancel != nil && close.End == seam.StateFailed && close.StoppedWhile != ""
}

// runs reports whether a unit may be in phase of round in the run: in the
// round the run is in, applying once its apply has begun, or while it
// cancels, and planning while anything runs.
func (s RunState) runs(phase seam.Phase, round int) bool {
	if round != s.Round {
		return false
	}
	if phase == seam.PhaseApply {
		return s.applying() && s.begun || s.State == seam.StateCancelling
	}
	return s.running()
}

// readWhole reports whether the run's record was read whole.
func (s RunState) readWhole() bool { return s.Unreadable == nil }

// Live reports whether the run has started and not ended.
func (s RunState) Live() bool { return s.State != "" && !s.State.Ended() }

// unclosed reports whether the run, read whole, has ended with no close: an
// answer, an expiry or a cancel ends a run that asks before its process
// closes it.
func (s RunState) unclosed() bool { return s.State.Ended() && s.Finished == nil && s.readWhole() }

// Holds reports whether the run holds its units against other applies and
// destroys: an apply or destroy from its start to its end, while it plans,
// waits and applies, and a plan once its offer is taken (4.2.3, 4.2.5). An
// unreadable run holds them while its lease is held.
func (s RunState) Holds() bool {
	if s.Unreadable != nil {
		return s.held
	}
	return s.Live() && s.Applies()
}

// Changing reports whether the run is changing the units it holds, which
// refuses a plan of them (4.2.4): applying or destroying them, holding a
// click that lets it apply once its login is fixed, or cancelling while the
// round it was applying or destroying runs on. An unreadable run whose start
// can be read may be changing its units while it holds them.
func (s RunState) Changing() bool {
	if s.Unreadable != nil {
		return s.held && s.State != ""
	}
	return s.Holds() && (s.doing().Changing() || s.clickHeld()) && (s.Cancel == nil || !s.Cancel.Stopped)
}

// AwaitsApproval reports whether approve acts on the run: it waits for the
// click, not holding one already landed, or a plan's offer stands (4.4.6,
// 4.4.7, 4.7.9).
func (s RunState) AwaitsApproval() bool {
	return s.State == seam.StateWaiting && !s.clickHeld() || s.State == seam.StatePlanned
}

// clickHeld reports whether the run waits holding a click that landed
// (4.4.7).
func (s RunState) clickHeld() bool { return s.State == seam.StateWaiting && s.Held != nil }

// approvedUnbegun reports whether the round is approved, its click landed,
// or its sign-in where it needs one, and its apply hasn't begun.
func (s RunState) approvedUnbegun() bool { return s.applying() && !s.begun }

// approved reports whether the round's answer is the click on question q.
func (s RunState) approved(q seam.Question) bool {
	return s.Answer != nil && s.Answer.Answered.Answer == seam.AnswerApproved && s.Answer.Answered.Question == q
}

// AnswerTo is the latest answer that landed on question q, nil where none
// did.
func (s RunState) AnswerTo(q seam.Question) *Answer {
	for _, a := range slices.Backward(s.Answers) {
		if a.Answered.Question == q {
			return &a
		}
	}
	return nil
}

// Lapse is how far the run's latest round had come, read once its plan
// has expired: a plan's whose offer wasn't taken; a round unapproved; or
// approved, waiting for the delete sign-in where it needed one not given,
// or else not applied.
func (s RunState) Lapse() seam.Lapse {
	approved := slices.ContainsFunc(s.Answers, func(a Answer) bool {
		return a.Answered.Question == s.Question && a.Answered.Answer == seam.AnswerApproved
	})
	switch {
	case s.Verb == config.VerbPlan && !s.OfferTaken:
		return seam.LapsePlan
	case !approved:
		return seam.LapseUnapproved
	case s.Needs == seam.NeedClickAndSignin && !s.SignedIn:
		return seam.LapseSigningIn
	}
	return seam.LapseApproved
}

// UnitPaths are the paths of the run's units.
func (s RunState) UnitPaths() []unit.Path { return unitPaths(s.Units) }

// Clone is s with slices and pointers of its own, but for its Summary,
// which every clone shares. Every state a Run hands out is one, so a
// caller's changes never reach the copy the Run keeps.
func (s RunState) Clone() RunState {
	s.RunStarted = s.RunStarted.Clone()
	if s.Answer != nil {
		a := *s.Answer
		s.Answer = &a
	}
	s.Answers = slices.Clone(s.Answers)
	if s.Cancel != nil {
		c := *s.Cancel
		s.Cancel = &c
	}
	s.Notes = slices.Clone(s.Notes)
	if s.Finished != nil {
		f := s.Finished.Clone()
		s.Finished = &f
	}
	if s.Held != nil {
		h := *s.Held
		s.Held = &h
	}
	return s
}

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
// it plans that round and holds its units, and the round needs nothing, as
// a tier that allows the verb says from the start, with no plan or summary
// (4.3.3), or as the round's plan says.
func (s RunState) mayApply(round int) bool {
	return s.State == seam.StatePlanning && s.Holds() && round == s.Round && s.Needs == seam.NeedNone
}

// answerable reports whether the answer lands: it answers the question the
// run asks, and the run's state takes it. A no, like a yes, answers the
// click or an offer; once a yes has taken the run on to its sign-in, a no
// still lands, and ends the run rejected (4.4.10).
func (s RunState) answerable(ev seam.Answered) bool {
	if s.Question.IsZero() || ev.Question != s.Question {
		return false
	}
	switch ev.Answer {
	case seam.AnswerApproved:
		return s.AwaitsApproval()
	case seam.AnswerRejected:
		return s.AwaitsApproval() || s.State == seam.StateSigningIn
	case seam.AnswerExpired:
		return s.expires()
	}
	return false
}

// expires reports whether the round lapses with its plan: while it asks, a
// held click's wait included, and once approved, until its apply begins.
func (s RunState) expires() bool { return s.State.Asking() || s.approvedUnbegun() }

// lapsed reports whether the run's round has outlived its plan at now.
func (s RunState) lapsed(now time.Time) bool {
	return s.expires() && !s.ExpiresAt.IsZero() && !now.Before(s.ExpiresAt)
}

func (s *RunState) start(ev seam.RunStarted, at time.Time) {
	s.RunStarted = ev
	s.StartedAt = at
	s.Round, s.Rounds = 1, 1
	s.State = seam.StatePlanning
	s.Needs = s.tierNeed()
}

// tierNeed is what a round needs before its plan says: none for an apply or
// destroy its tier allows, a taken offer's later rounds as an apply's, and
// not known otherwise.
func (s RunState) tierNeed() seam.Need {
	verb := s.Rerun().Verb
	if verb != config.VerbPlan && s.Levels.For(verb) == config.LevelAllow {
		return seam.NeedNone
	}
	return ""
}

func (s *RunState) summarise(ev seam.Summary) {
	s.Summary = &ev
	s.Rounds = max(s.Rounds, ev.Rounds)
	s.Needs = ev.Needs
	s.asks(ev.Needs)
	s.ExpiresAt = ev.ExpiresAt
}

// asks notes need, a round's, where it asks for anything.
func (s *RunState) asks(need seam.Need) {
	if need != seam.NeedNone {
		s.asked = need
	}
}

func (s *RunState) ask(ev seam.ApprovalWaiting) {
	s.Question = seam.Question{Round: ev.Round, Seq: s.Question.Seq + 1}
	s.SignInMissing, s.SignedIn = ev.SignInMissing, false
	s.Needs = ev.Needs
	s.asks(ev.Needs)
	s.ExpiresAt = ev.ExpiresAt
	s.Answer, s.Held = nil, nil
	s.State = seam.StateWaiting
	if !s.Applies() {
		s.State = seam.StatePlanned
	}
}

func (s *RunState) answer(ev seam.Answered, at time.Time) {
	a := Answer{Answered: ev, At: at}
	switch ev.Answer {
	case seam.AnswerApproved:
		s.OfferTaken = s.OfferTaken || s.State == seam.StatePlanned
		s.State = s.ApplyState()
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

// finishRound ends the round: its answer and expiry go, and where units
// wait for the next round, an applying run plans it, whose need its tier
// says until its plan does. A cancelling run's round finished leaves
// nothing running.
func (s *RunState) finishRound(ev seam.RoundFinished) {
	s.Answer, s.begun = nil, false
	s.ExpiresAt = time.Time{}
	switch {
	case s.State == seam.StateCancelling && s.Cancel != nil:
		c := *s.Cancel
		c.Stopped = true
		s.Cancel = &c
	case s.applying() && len(ev.Waiting) > 0:
		s.State = seam.StatePlanning
		s.Round = ev.Round + 1
		s.Rounds = max(s.Rounds, s.Round)
		s.Needs = s.tierNeed()
	}
}

// finish records the run's close, which ends a live run as it says.
func (s *RunState) finish(ev seam.RunFinished, at time.Time) {
	s.Finished = &ev
	if s.Live() {
		s.end(ev.End, at)
	}
}

// end ends the run as state at at, needing what the last round that asked
// for anything asked for, where one did, as a later round that needs
// nothing, or a run that ends between rounds, doesn't say (3.4.3).
func (s *RunState) end(state seam.State, at time.Time) {
	s.State, s.Held = state, nil
	s.EndedAt = at
	if s.asked != "" {
		s.Needs = s.asked
	}
}

// ApplyState is the state of the run while it applies: destroying for a
// destroy, applying otherwise, a plan's offer taken included.
func (s RunState) ApplyState() seam.State {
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
