package record

import "github.com/leeovery/terrace/internal/seam"

// answerKind is what an answer asks of a run.
type answerKind int

const (
	answerKindUnknown answerKind = iota
	answerKindApprove
	answerKindReject
	answerKindCancel
	answerKindExpire
)

// answer is a request to a run, checked against the run's state under its
// lock, then recorded or refused.
type answer struct {
	kind answerKind
	by   seam.By
	via  seam.Via
}

// Approve lands the click on a run that waits for it, or takes a plan's
// offer that stands (4.7.9), which makes the plan an apply that holds its
// units: where another run holds them, its error is an *OverlapError. On a
// run that's neither, it approves nothing, and its error is a
// *NotWaitingError with the run as it stands (5.4.6); starting a new run for
// an expired one is the caller's.
func (r *Run) Approve(by seam.By, via seam.Via) (RunState, error) {
	release, err := r.store.lockRepo()
	if err != nil {
		return RunState{}, err
	}
	defer release()
	return r.land(answer{kind: answerKindApprove, by: by, via: via})
}

// Reject lands a no on a run's question: the click, the sign-in or a plan's
// offer. On a run that asks nothing, its error is a *NotWaitingError.
func (r *Run) Reject(by seam.By, via seam.Via) (RunState, error) {
	return r.land(answer{kind: answerKindReject, by: by, via: via})
}

// Cancel lands a cancel on a live run. A run that waits on a person ends at
// once (4.8.3); a running one is cancelling, and its process lets the units
// that are running finish and starts no more (4.8.2). On a run that has ended
// or is already cancelling, its error is a *NotWaitingError.
func (r *Run) Cancel(by seam.By, via seam.Via) (RunState, error) {
	return r.land(answer{kind: answerKindCancel, by: by, via: via})
}

// Expire ends a run whose plan has expired while it asked (4.4.4). The run's
// process calls it when its plan expires; an answer that lands after the
// expiry records it first.
func (r *Run) Expire() (RunState, error) {
	return r.land(answer{kind: answerKindExpire})
}

// land records a on the run, or refuses it, against the run's state under
// its lock (4.4.8): the first answer wins, and a later one is told what
// happened. A question past its plan's expiry has expired, whoever looks
// first, so the expiry lands before the answer is checked.
func (r *Run) land(a answer) (RunState, error) {
	if _, err := r.State(); err != nil {
		return RunState{}, err
	}
	var refused error
	st, err := r.transact(func(t *tx) error {
		if t.st.lapsed(r.store.now()) {
			if err := t.record(seam.Answered{Answer: seam.AnswerExpired}); err != nil {
				return err
			}
			if a.kind == answerKindExpire {
				return nil
			}
		}
		ev, err := r.check(a, t.st)
		if err != nil {
			refused = err
			return nil
		}
		return t.record(ev)
	})
	if err != nil {
		return RunState{}, err
	}
	return st, refused
}

// check is what a lands as on a run in st, or why it's refused.
func (r *Run) check(a answer, st RunState) (seam.Event, error) {
	ev, err := a.decide(st)
	if err != nil || a.kind != answerKindApprove || st.State != seam.StatePlanned {
		return ev, err
	}
	if err := r.store.offerClear(st); err != nil {
		return nil, err
	}
	return ev, nil
}

// decide is what a lands as on a run in st, or a *NotWaitingError where the
// run's state refuses it.
func (a answer) decide(st RunState) (seam.Event, error) {
	switch a.kind {
	case answerKindApprove:
		if st.AwaitsApproval() {
			return seam.Answered{Answer: seam.AnswerApproved, By: a.by, Via: a.via}, nil
		}
	case answerKindReject:
		if st.State.Asking() {
			return seam.Answered{Answer: seam.AnswerRejected, By: a.by, Via: a.via}, nil
		}
	case answerKindCancel:
		if st.Live() && st.State != seam.StateCancelling {
			return seam.CancelRequested{By: a.by, Via: a.via}, nil
		}
	case answerKindExpire:
		if st.State.Asking() {
			return seam.Answered{Answer: seam.AnswerExpired}, nil
		}
	case answerKindUnknown:
	}
	return nil, &NotWaitingError{Run: st}
}

// offerClear refuses the taking of st's offer where another run holds its
// units: taken, the offer is an apply, which must hold them (4.2.5). The
// caller holds the repo's lock.
func (s *Store) offerClear(st RunState) error {
	others, err := s.states(st.Code)
	if err != nil {
		return err
	}
	if other, ok := Overlap(others, seam.VerbApply, st.UnitPaths()); ok {
		return &OverlapError{Run: other}
	}
	return nil
}
