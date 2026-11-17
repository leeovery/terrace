package record

import (
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
)

// answerKind is what an answer asks of a run.
type answerKind int

const (
	answerKindUnknown answerKind = iota
	answerKindApprove
	answerKindReject
	answerKindCancel
	answerKindExpire
	answerKindSignIn
)

// answer is a request to a run, checked against the run's state under its
// lock, then recorded or refused.
type answer struct {
	kind answerKind
	// q is the question an approve, reject or expiry answers.
	q    seam.Question
	by   seam.By
	via  seam.Via
	user string
}

// Approve lands the click on question q of a run that waits for it, or
// takes a plan's offer that stands (4.7.9), which makes the plan an apply
// that holds its units: where another run holds them, its error is an
// *OverlapError. On a run that's neither, or that asks another question
// now, it approves nothing, and its error is a *NotWaitingError with the run
// as it stands and how q was answered (5.4.6); starting a new run for an
// expired one is the caller's.
func (r *Run) Approve(q seam.Question, by seam.By, via seam.Via) (RunState, error) {
	release, err := r.store.lockRepo()
	if err != nil {
		return RunState{}, err
	}
	defer release()
	return r.land(answer{kind: answerKindApprove, q: q, by: by, via: via})
}

// Reject lands a no on question q: the click, the sign-in or a plan's
// offer. Only a person rejects: from the agent, its error is ErrAgentReject
// (5.2.4). On a run that doesn't ask q now, its error is a
// *NotWaitingError.
func (r *Run) Reject(q seam.Question, by seam.By, via seam.Via) (RunState, error) {
	if by == seam.ByAgent {
		return RunState{}, ErrAgentReject
	}
	return r.land(answer{kind: answerKindReject, q: q, by: by, via: via})
}

// Cancel lands a cancel on a live run. A run that waits on a person ends at
// once (4.8.3); a running one is cancelling, and its process lets the units
// that are running finish and starts no more (4.8.2). On a run that has ended
// or is already cancelling, its error is a *NotWaitingError.
func (r *Run) Cancel(by seam.By, via seam.Via) (RunState, error) {
	return r.land(answer{kind: answerKindCancel, by: by, via: via})
}

// Expire ends a run whose plan has expired while it asked question q
// (4.4.4). The run's process calls it when its plan expires; an answer that
// lands after the expiry records it first.
func (r *Run) Expire(q seam.Question) (RunState, error) {
	return r.land(answer{kind: answerKindExpire, q: q})
}

// SignIn lands the delete sign-in, done by user, on a run that waits for
// it, which goes on to apply (5.5). On a run that doesn't wait for it, its
// error is a *NotWaitingError.
func (r *Run) SignIn(user string) (RunState, error) {
	return r.land(answer{kind: answerKindSignIn, user: user})
}

// land records a on the run, or refuses it, against the run's state under
// its lock (4.4.8): the first answer wins, and a later one is told what
// happened. A run whose process has gone is closed first, and a question
// past its plan's expiry has expired, whoever looks first, so both land
// before the answer is checked.
func (r *Run) land(a answer) (RunState, error) {
	return r.transact(func(t *tx) error {
		if err := t.closeIfDead(); err != nil {
			return err
		}
		if st := t.v.st; st.lapsed(r.store.now()) {
			if _, err := t.record(seam.Answered{Question: st.Question, Answer: seam.AnswerExpired}); err != nil {
				return err
			}
			if a.kind == answerKindExpire && a.q == st.Question {
				return nil
			}
		}
		ev, err := r.check(a, t.v.st)
		if err != nil {
			return err
		}
		_, err = t.record(ev)
		return err
	})
}

// check is what a lands as on a run in st, or why it's refused.
func (r *Run) check(a answer, st RunState) (seam.Event, error) {
	ev, err := a.decide(st)
	if err != nil || a.kind != answerKindApprove || st.State != seam.StatePlanned {
		return ev, err
	}
	if err := r.store.offerClear(r.code, st); err != nil {
		return nil, err
	}
	return ev, nil
}

// decide is what a lands as on a run in st, or a *NotWaitingError where the
// run's state refuses it.
func (a answer) decide(st RunState) (seam.Event, error) {
	asked := !a.q.IsZero() && a.q == st.Question
	switch a.kind {
	case answerKindApprove:
		if asked && st.AwaitsApproval() {
			return seam.Answered{Question: a.q, Answer: seam.AnswerApproved, By: a.by, Via: a.via}, nil
		}
	case answerKindReject:
		if asked && st.State.Asking() {
			return seam.Answered{Question: a.q, Answer: seam.AnswerRejected, By: a.by, Via: a.via}, nil
		}
	case answerKindExpire:
		if asked && st.State.Asking() {
			return seam.Answered{Question: a.q, Answer: seam.AnswerExpired}, nil
		}
	case answerKindCancel:
		if st.Live() && st.State != seam.StateCancelling {
			return seam.CancelRequested{By: a.by, Via: a.via}, nil
		}
	case answerKindSignIn:
		if st.State == seam.StateSigningIn {
			return seam.SignedIn{User: a.user}, nil
		}
	case answerKindUnknown:
	}
	return nil, &NotWaitingError{Run: st, Asked: a.q, Answered: st.AnswerTo(a.q)}
}

// offerClear refuses the taking of a plan's offer where another run holds
// its units: taken, the offer is an apply, which must hold them (4.2.5).
// code is the plan's own; the caller holds the repo's lock.
func (s *Store) offerClear(code string, st RunState) error {
	others, err := s.states(code)
	if err != nil {
		return err
	}
	if other, ok := Overlap(others, config.VerbApply, st.UnitPaths()); ok {
		return s.overlap(other)
	}
	return nil
}
