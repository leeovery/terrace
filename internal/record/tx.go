package record

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/leeovery/terrace/internal/seam"
)

// tx is a change to a run, made under its lock against its state.
type tx struct {
	run *Run
	j   *journal
	v   view
}

// transact runs fn on the run's state under its lock, as locked does, and
// is the state fn leaves, with fn's error.
func (r *Run) transact(ctx context.Context, fn func(*tx) error) (RunState, error) {
	t, err := r.locked(ctx, fn)
	if t == nil {
		return RunState{}, err
	}
	return t.v.st.Clone(), err
}

// locked runs fn on the state of the run under its lock, as lockedWith
// does, every change to a run that has started going through it. A record
// with no start this terrace knows takes no change: its error is an
// *UnreadableError, as reading it gives.
func (r *Run) locked(ctx context.Context, fn func(*tx) error) (*tx, error) {
	return r.lockedWith(ctx, 0, func(t *tx) error {
		if t.v.st.State == "" {
			return r.unreadable(ErrNoStart)
		}
		return fn(t)
	})
}

// lockedWith runs fn on the run's state under its lock, opening the events
// file with flag's further modes, and is the change fn made, nil where fn
// never ran. The run's lock serialises its changes, in this process as
// across processes; the handle's mutex guards only its copy of what it last
// read. Where the state folder fails, its error is a *StateError.
func (r *Run) lockedWith(ctx context.Context, flag int, fn func(*tx) error) (t *tx, err error) {
	j, err := openJournal(ctx, r.path(eventsFile), flag)
	if err != nil {
		return nil, r.failed(err)
	}
	defer func() { err = stateFailed(errors.Join(err, j.close())) }()
	if j.pruned() {
		return nil, &NotFoundError{Code: r.code}
	}
	v, err := r.catchUp(j)
	if err != nil {
		return nil, err
	}
	t = &tx{run: r, j: j, v: v}
	err = fn(t)
	r.mu.Lock()
	r.seen = t.v
	r.mu.Unlock()
	return t, err
}

// catchUp is the run's record as it stands, read under its lock. The handle
// reads on from where it last read, where that was this events file; else
// it reads on from the state file's checkpoint, or folds the events file
// whole where it can't trust one, and writes the checkpoint again.
func (r *Run) catchUp(j *journal) (view, error) {
	size, err := j.closeTail()
	if err != nil {
		return view{}, err
	}
	r.mu.Lock()
	seen := r.seen
	r.mu.Unlock()
	if seen.file != nil && os.SameFile(seen.file, j.info) && seen.read <= size {
		// The lines kept are the handle's copy's too: this view's appends
		// go to arrays of its own.
		seen.kept, seen.at = slices.Clip(seen.kept), slices.Clip(seen.at)
		return r.readOn(j, seen)
	}
	v, trusted := loadState(r.path(stateFile), j.f)
	v.file = j.info
	v, err = r.readOn(j, v)
	if err != nil || trusted || v.read == 0 {
		return v, err
	}
	// The checkpoint is a cache: one this can't write, the next writer
	// writes, and until then readers fold the events file whole.
	if j.sync() == nil && writeState(r.path(stateFile), v) == nil {
		v.saved = v.read
	}
	return v, nil
}

// readOn is v with the lines written since folded in, or a run whose
// record can't be read past a line, which can't be changed here.
func (r *Run) readOn(j *journal, v view) (view, error) {
	v, err := readOn(j.f, v)
	if err != nil {
		return view{}, r.failed(err)
	}
	return v, nil
}

// record writes ev, stamped now, and folds in the entry its line reads back
// as, which every reader folds alike. The plan files ev makes needless go
// first, so a run that reads ended holds none, and a crash before its close
// is written leaves the record's own close nothing to delete (4.5.9, 4.5.10,
// 4.6.6). An event the state folds from is put on disk, then the checkpoint
// is written with it; one it doesn't moves the checkpoint on, once on disk,
// where the tail past it has grown long. Where the plan files can't be
// deleted, ev is written all the same; where that or the checkpoint fails
// once ev is written, ev is recorded, and the error is a *RecordedError.
// Where the write of an ending event fails, the run reads as before with
// its plans gone, so a later approval is refused and nothing applies
// unreviewed (decision 61).
func (t *tx) record(ev seam.Event, at time.Time) (seam.Entry, error) {
	b, e, err := seam.EncodeEntry(seam.Entry{Time: at, Event: ev})
	if err != nil {
		return seam.Entry{}, err
	}
	tidied := t.tidyPlans(e)
	line := append(b, '\n')
	if err := t.j.write(line, t.v.read); err != nil {
		return seam.Entry{}, errors.Join(err, tidied)
	}
	if folds(ev.Type()) {
		t.v.keep(line, t.v.read, stateLineFolds, e)
	}
	t.v.read += int64(len(line))
	if err := errors.Join(tidied, t.afterWrite(ev)); err != nil {
		return e, &RecordedError{Entry: e, Run: t.v.st.Clone(), Err: err}
	}
	return e, nil
}

// tidyPlans deletes the plan files e makes needless, judged by the state e
// leaves the run in.
func (t *tx) tidyPlans(e seam.Entry) error {
	next := t.v.st
	if folds(e.Event.Type()) {
		next = next.Clone()
		next.Apply(e)
	}
	if err := t.run.tidyPlans(e.Event, next); err != nil {
		return fmt.Errorf("tidy the plan files of run %s: %w", t.run.code, err)
	}
	return nil
}

// afterWrite checkpoints what follows ev's write: an event the state folds
// from, or a long tail.
func (t *tx) afterWrite(ev seam.Event) error {
	if folds(ev.Type()) || t.v.read-t.v.saved >= checkpointEvery {
		return t.checkpoint()
	}
	return nil
}

// checkpoint puts the events file on disk, then writes the state file from
// t's view, so the checkpoint never names a byte a crash can lose.
func (t *tx) checkpoint() error {
	if err := t.j.sync(); err != nil {
		return err
	}
	if err := writeState(t.run.path(stateFile), t.v); err != nil {
		return err
	}
	t.v.saved = t.v.read
	return nil
}

// Append records e on the run, checked under its lock against the run's
// state, and is e's entry, as readers read it, and the state it leaves. An
// event the state doesn't take is refused with a *RefusedError, as are a
// start, an answer, a cancel and a sign-in, which Start, the answers and
// SignIn record, and the close the record writes itself of a run a cancel
// had landed on whose process has gone. Where e is recorded but what
// follows its write fails, the error is a *RecordedError. Wherever e is
// recorded, its entry is given, whatever error comes with it.
func (r *Run) Append(ctx context.Context, e seam.Event) (seam.Entry, RunState, error) {
	var entry seam.Entry
	st, err := r.transact(ctx, func(t *tx) error {
		var err error
		entry, err = t.append(e)
		return err
	})
	return entry, st, err
}

// Write records e as Append does, without the state it leaves, which the
// run's process writing its tools' output has no need of: each line costs
// no copy of the run's state.
func (r *Run) Write(ctx context.Context, e seam.Event) (seam.Entry, error) {
	var entry seam.Entry
	_, err := r.locked(ctx, func(t *tx) error {
		var err error
		entry, err = t.append(e)
		return err
	})
	return entry, err
}

// append records e where the run's state takes it. A round that has
// outlived its plan by e's time is recorded expired first, so e is refused
// by the expired state, as an apply let go past the expiry must be.
func (t *tx) append(e seam.Event) (seam.Entry, error) {
	now := t.run.store.now()
	var after aftermath
	if err := t.expire(&after, now); err != nil {
		return seam.Entry{}, err
	}
	if checkedElsewhere(e.Type()) || !t.v.st.takes(e) || t.v.st.goneClose(e) {
		return seam.Entry{}, errors.Join(&RefusedError{Event: e.Type(), Run: t.v.st.Clone()}, after.err())
	}
	entry, err := t.record(e, now)
	return entry, errors.Join(err, after.err())
}

// checkedElsewhere reports whether events of type t are recorded only by
// the method that checks them.
func checkedElsewhere(t seam.Type) bool {
	switch t {
	case seam.TypeRunStarted, seam.TypeAnswered, seam.TypeCancelRequested, seam.TypeSignedIn:
		return true
	case seam.TypeUnitStarted, seam.TypeUnitOutput, seam.TypeUnitPlanned, seam.TypeUnitApplied,
		seam.TypeUnitFailed, seam.TypeUnitSkipped, seam.TypeUnitExcluded, seam.TypeProgress,
		seam.TypeSummary, seam.TypeNoteAttached, seam.TypeApprovalWaiting, seam.TypeApplyStarted,
		seam.TypeClickHeld, seam.TypeSignInStarted, seam.TypeRoundFinished, seam.TypeRunFinished:
		return false
	}
	return true
}

// aftermath collects the failures that followed events recorded, which
// don't stop what comes next.
type aftermath []error

// take keeps err where it followed an event recorded, and is err where it
// didn't.
func (a *aftermath) take(err error) error {
	if recorded(err) {
		*a = append(*a, err)
		return nil
	}
	return err
}

func (a aftermath) err() error { return errors.Join(a...) }

// settle brings the run up to date at now before anything else is recorded
// on it, whoever looks first: a run whose process has gone without closing
// it is closed, as goneFinish says (4.6.6), and a round past its plan's
// expiry has expired (4.4.4).
func (t *tx) settle(after *aftermath, now time.Time) error {
	if err := after.take(t.closeIfDead(now)); err != nil {
		return err
	}
	return t.expire(after, now)
}

// expire records the round expired where it has outlived its plan at now.
func (t *tx) expire(after *aftermath, now time.Time) error {
	st := t.v.st
	if !st.lapsed(now) {
		return nil
	}
	_, err := t.record(seam.Answered{Question: st.Question, Answer: seam.AnswerExpired}, now)
	return after.take(err)
}

// closeIfDead closes the run where its process has gone without closing
// it, as goneFinish says, from what its events tell of its units. A lease
// that can't be probed is taken as held, so nothing is closed.
func (t *tx) closeIfDead(now time.Time) error {
	st := t.v.st
	if !st.Live() && !st.unclosed() {
		return nil
	}
	if gone, _ := t.run.gone(st); !gone {
		return nil
	}
	tally := NewTally()
	if st.Live() {
		var err error
		if tally, err = t.tally(); err != nil {
			return err
		}
	}
	_, err := t.record(st.goneFinish(now, tally), now)
	return err
}

// tally is what the run's unit events say of its units, read from its
// events file as far as t has read it.
func (t *tx) tally() (*Tally, error) {
	b, err := readFrom(t.j.f, 0)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", t.j.f.Name(), err)
	}
	return tallyOf(b[:min(int64(len(b)), t.v.read)]), nil
}

// goneFinish is the record's close at now of the run in s, whose process
// has gone without closing it (4.6.6), its unit events taken in tally. A
// live run fails, saying what it was doing, though a cancel had landed, as
// goneClose says, and its close says of its units what tally does: every
// unit of a round whose apply began that nothing settled may have applied,
// so reads unknown (4.8.11), and a plan whose offer wasn't taken has no
// results (3.4.26). A run that ended as it asked, by an answer, an expiry
// or a cancel, closes as it ended then, saying nothing of its units
// (decision 60). Either way its next steps are its end's, of the run as it
// runs again.
func (s RunState) goneFinish(now time.Time, tally *Tally) seam.RunFinished {
	close := seam.RunFinished{End: seam.StateFailed, Round: s.Round, Rounds: s.Rounds, StoppedWhile: s.doing()}
	until := now
	if s.State.Ended() {
		close.End, close.StoppedWhile, until = s.State, "", s.EndedAt
	} else {
		units := s.UnitPaths()
		tally.unheard(units)
		settled := tally.Settle(units, s.Round, close.End)
		close.Totals, close.Unchanged, close.Excluded = settled.Totals, settled.Unchanged, settled.Excluded
		if s.Applies() {
			close.Results = settled.Results
		}
	}
	close.Duration = min(max(until.Sub(s.StartedAt), 0), seam.MaxDuration)
	rerun := s.Rerun()
	close.Next = seam.Steps(rerun, seam.EndKinds(close.End, rerun.Verb)...)
	return close
}
