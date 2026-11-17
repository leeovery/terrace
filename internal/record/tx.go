package record

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/leeovery/terrace/internal/seam"
)

// tx is a change to a run, made under its lock against its state.
type tx struct {
	run *Run
	j   *journal
	v   view
}

// transact runs fn on the run's state under its lock, and is the state fn
// leaves, with fn's error.
func (r *Run) transact(ctx context.Context, fn func(*tx) error) (RunState, error) {
	return r.transactWith(ctx, 0, fn)
}

// transactWith is transact, opening the events file with flag's further
// modes. The run's lock serialises its changes, in this process as across
// processes; the handle's mutex guards only the copy of what it last read.
func (r *Run) transactWith(ctx context.Context, flag int, fn func(*tx) error) (st RunState, err error) {
	j, err := openJournal(ctx, r.path(eventsFile), flag)
	if err != nil {
		return RunState{}, r.notFound(err)
	}
	defer func() { err = errors.Join(err, j.close()) }()
	pruned, err := j.pruned()
	if err != nil {
		return RunState{}, err
	}
	if pruned {
		return RunState{}, &NotFoundError{Code: r.code}
	}
	v, err := r.catchUp(j)
	if err != nil {
		return RunState{}, err
	}
	t := &tx{run: r, j: j, v: v}
	err = fn(t)
	r.mu.Lock()
	r.seen = t.v
	r.mu.Unlock()
	return t.v.st.Clone(), err
}

// catchUp is the run's record as it stands, read under its lock. The handle
// reads on from where it last read; a fresh one reads on from the state
// file's checkpoint, or folds the events file whole where it can't trust
// one, and writes the checkpoint again.
func (r *Run) catchUp(j *journal) (view, error) {
	size, err := j.closeTail()
	if err != nil {
		return view{}, err
	}
	r.mu.Lock()
	seen := r.seen
	r.mu.Unlock()
	if seen.read > 0 && seen.read <= size {
		// The lines kept are the handle's copy's too: this view's appends
		// go to an array of its own.
		seen.kept = slices.Clip(seen.kept)
		return r.readOn(j, seen)
	}
	v, trusted := loadState(r.path(stateFile), j.f)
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
		return view{}, &UnreadableError{Code: r.code, Err: err}
	}
	return v, nil
}

// record writes ev and folds it in. An event the state folds from is put
// on disk, then the checkpoint is written with it; one it doesn't moves the
// checkpoint on, once on disk, where the tail past it has grown long. The
// plan files ev makes needless go last (4.5.9, 4.5.10, 4.6.6). Where any of
// that fails once ev is written, ev is recorded all the same, and the error
// is a *RecordedError.
func (t *tx) record(ev seam.Event) (seam.Entry, error) {
	e := seam.Entry{Time: t.run.store.now(), Event: ev}
	b, err := seam.MarshalEntry(e)
	if err != nil {
		return seam.Entry{}, err
	}
	line := append(b, '\n')
	if err := t.j.write(line); err != nil {
		return seam.Entry{}, err
	}
	if folds(ev.Type()) {
		t.v.keep(line, stateLineFolds, e)
		t.v.last = t.v.read
	}
	t.v.read += int64(len(line))
	if err := t.settle(ev); err != nil {
		return e, &RecordedError{Entry: e, Run: t.v.st.Clone(), Err: err}
	}
	return e, nil
}

// settle does what follows ev's write: checkpoints an event the state folds
// from, or a long tail, and deletes the plan files ev makes needless.
func (t *tx) settle(ev seam.Event) error {
	if folds(ev.Type()) || t.v.read-t.v.saved >= checkpointEvery {
		if err := t.checkpoint(); err != nil {
			return err
		}
	}
	if err := t.run.tidyPlans(ev, t.v.st); err != nil {
		return fmt.Errorf("tidy the plan files of run %s: %w", t.run.code, err)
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
// state, and is e's entry and the state it leaves. An event the state
// doesn't take is refused with a *RefusedError, as are a start, an answer,
// a cancel and a sign-in, which Start, the answers and SignIn record. Where
// e is recorded but what follows its write fails, the error is a
// *RecordedError.
func (r *Run) Append(ctx context.Context, e seam.Event) (seam.Entry, RunState, error) {
	var entry seam.Entry
	st, err := r.transact(ctx, func(t *tx) error {
		if checkedElsewhere(e.Type()) || !t.v.st.takes(e) {
			return &RefusedError{Event: e.Type(), Run: t.v.st.Clone()}
		}
		var err error
		entry, err = t.record(e)
		return err
	})
	return entry, st, err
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
		seam.TypeSignInStarted, seam.TypeRoundFinished, seam.TypeRunFinished:
		return false
	}
	return true
}
