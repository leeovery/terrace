package record

import (
	"context"
	"errors"
	"fmt"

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
// expired one is the caller's. Where the click lands but what follows its
// write fails, the error is a *RecordedError: it took.
func (r *Run) Approve(ctx context.Context, q seam.Question, by seam.By, via seam.Via) (RunState, error) {
	if err := answerer(answerKindApprove, by, via); err != nil {
		return RunState{}, err
	}
	release, err := r.store.lockRepo(ctx)
	if err != nil {
		return RunState{}, err
	}
	defer release()
	return r.land(ctx, answer{kind: answerKindApprove, q: q, by: by, via: via})
}

// Reject lands a no on question q: the click or a plan's offer. Only a
// person rejects: from the agent, its error is ErrAgentReject (5.2.4). On a
// run that doesn't ask q now, its sign-in under way included, as the yes
// that took it there won, its error is a *NotWaitingError (4.4.8); a person
// stops that by cancelling.
func (r *Run) Reject(ctx context.Context, q seam.Question, by seam.By, via seam.Via) (RunState, error) {
	if err := answerer(answerKindReject, by, via); err != nil {
		return RunState{}, err
	}
	if by == seam.ByAgent {
		return RunState{}, ErrAgentReject
	}
	return r.land(ctx, answer{kind: answerKindReject, q: q, by: by, via: via})
}

// Cancel lands a cancel on a live run. A run that waits on a person ends at
// once (4.8.3); a running one is cancelling, and its process lets the units
// that are running finish and starts no more (4.8.2). On a run that has ended
// or is already cancelling, its error is a *NotWaitingError.
func (r *Run) Cancel(ctx context.Context, by seam.By, via seam.Via) (RunState, error) {
	if err := answerer(answerKindCancel, by, via); err != nil {
		return RunState{}, err
	}
	return r.land(ctx, answer{kind: answerKindCancel, by: by, via: via})
}

// Expire ends a run whose plan has expired while it asked question q, or
// held its click (4.4.4, 4.4.7). The run's process calls it when its plan
// expires; whoever looks at the run after the expiry records it first, so
// where q is already recorded expired, Expire is the run as it stands, with
// no error.
func (r *Run) Expire(ctx context.Context, q seam.Question) (RunState, error) {
	return r.land(ctx, answer{kind: answerKindExpire, q: q})
}

// SignIn lands the delete sign-in, done by user, on a run that waits for
// it, which goes on to apply (5.5). On a run that doesn't wait for it, its
// error is a *NotWaitingError.
func (r *Run) SignIn(ctx context.Context, user string) (RunState, error) {
	return r.land(ctx, answer{kind: answerKindSignIn, user: user})
}

// answerer refuses an answer by no one or from nowhere.
func answerer(kind answerKind, by seam.By, via seam.Via) error {
	if _, err := seam.ParseBy(string(by)); err != nil {
		return fmt.Errorf("answer: %w", err)
	}
	if _, err := seam.ParseVia(string(via)); err != nil {
		return fmt.Errorf("answer: %w", err)
	}
	if via == seam.ViaCancel && kind != answerKindCancel {
		return fmt.Errorf("answer: %w", ErrViaCancel)
	}
	return nil
}

// ErrViaCancel is returned, wrapped, for an answer said to come from
// terrace cancel that isn't a cancel.
var ErrViaCancel = errors.New("only a cancel comes through terrace cancel")

// land records a on the run, or refuses it, against the run's state under
// its lock (4.4.8): the first answer wins, and a later one is told what
// happened. A run whose process has gone is closed first, and a question
// past its plan's expiry has expired, whoever looks first, so both land
// before the answer is checked, and again before it's recorded, as checking
// an offer takes a while. Where either is recorded but what follows fails,
// its *RecordedError comes back beside the answer's own outcome, never in
// place of it.
func (r *Run) land(ctx context.Context, a answer) (RunState, error) {
	return r.transact(ctx, func(t *tx) error {
		if t.v.st.State == "" {
			return r.unreadable(ErrNoStart)
		}
		var after aftermath
		if err := t.settle(&after, r.store.now()); err != nil {
			return err
		}
		ev, err := r.check(ctx, a, t.v.st)
		now := r.store.now()
		if err == nil && t.v.st.lapsed(now) {
			if err := t.settle(&after, now); err != nil {
				return errors.Join(err, after.err())
			}
			ev, err = a.decide(t.v.st)
		}
		if err == nil && ev != nil {
			_, err = t.record(ev, now)
		}
		return errors.Join(err, after.err())
	})
}

// check is what a lands as on a run in st, or why it's refused.
func (r *Run) check(ctx context.Context, a answer, st RunState) (seam.Event, error) {
	ev, err := a.decide(st)
	if err != nil || a.kind != answerKindApprove || st.State != seam.StatePlanned {
		return ev, err
	}
	if err := r.store.offerClear(ctx, r.code, st); err != nil {
		return nil, err
	}
	return ev, nil
}

// decide is what a lands as on a run in st, nil where it's landed already,
// as an expiry may have, or a *NotWaitingError where the run's state
// refuses it.
func (a answer) decide(st RunState) (seam.Event, error) {
	asked := !a.q.IsZero() && a.q == st.Question
	switch a.kind {
	case answerKindApprove:
		if asked && st.AwaitsApproval() {
			return seam.Answered{Question: a.q, Answer: seam.AnswerApproved, By: a.by, Via: a.via}, nil
		}
	case answerKindReject:
		if asked && st.AwaitsApproval() {
			return seam.Answered{Question: a.q, Answer: seam.AnswerRejected, By: a.by, Via: a.via}, nil
		}
	case answerKindExpire:
		if asked && st.expires() {
			return seam.Answered{Question: a.q, Answer: seam.AnswerExpired}, nil
		}
		if answered := st.AnswerTo(a.q); answered != nil && answered.Answered.Answer == seam.AnswerExpired {
			return nil, nil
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
	return nil, &NotWaitingError{Run: st.Clone(), Asked: a.q, Answered: st.AnswerTo(a.q)}
}

// offerClear refuses the taking of a plan's offer where another run holds
// its units: taken, the offer is an apply, which must hold them (4.2.5).
// code is the plan's own; the caller holds the repo's lock.
func (s *Store) offerClear(ctx context.Context, code seam.Code, st RunState) error {
	others, err := s.states(ctx, code)
	if err != nil {
		return err
	}
	if other, ok := Overlap(others, config.VerbApply, st.UnitPaths()); ok {
		return &OverlapError{Run: other}
	}
	return nil
}
