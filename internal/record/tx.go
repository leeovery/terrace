package record

import (
	"errors"
	"fmt"
	"slices"

	"github.com/leeovery/terrace/internal/seam"
)

// view is a run's record as a handle last read it under the run's lock: the
// events its state folds from, the state, and how far into the events file
// it read, always to a line's end.
type view struct {
	events []seam.Entry
	st     RunState
	read   int64
}

// tx is a change to a run, made under its lock against its state.
type tx struct {
	run *Run
	j   *journal
	v   view
}

// transact runs fn on the run's state under its lock, and is the state fn
// leaves, with fn's error.
func (r *Run) transact(fn func(*tx) error) (RunState, error) {
	return r.transactWith(0, fn)
}

// transactWith is transact, opening the events file with flag's further
// modes.
func (r *Run) transactWith(flag int, fn func(*tx) error) (st RunState, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, err := openJournal(r.path(eventsFile), flag)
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
		r.seen = view{}
		return RunState{}, err
	}
	t := &tx{run: r, j: j, v: v}
	err = fn(t)
	r.seen = t.v
	return t.v.st, err
}

// catchUp is the run's record as it stands, read under its lock. The handle
// reads on from where it last read; a fresh one reads the state file, or,
// where the events file hasn't caught up with it, the whole events file,
// and writes the state file again from it.
func (r *Run) catchUp(j *journal) (view, error) {
	size, err := j.closeTail()
	if err != nil {
		return view{}, err
	}
	if r.seen.read > 0 && r.seen.read <= size {
		return readOn(j, r.seen)
	}
	end, events, ok, err := readState(r.path(stateFile))
	if err != nil {
		return view{}, err
	}
	if ok && end <= size {
		return view{events: events, st: Fold(events), read: size}, nil
	}
	v, err := readOn(j, view{})
	if err != nil || v.read == 0 {
		return v, err
	}
	return v, writeState(r.path(stateFile), v.read, v.events)
}

// readOn is v with the events written since it was read folded in.
func readOn(j *journal, v view) (view, error) {
	b, err := readFrom(j.f, v.read)
	if err != nil {
		return view{}, err
	}
	entries, n, err := readLines(b)
	if err != nil {
		return view{}, fmt.Errorf("read %s: %w", j.f.Name(), err)
	}
	for _, e := range entries {
		if folds(e.Event) {
			v.events = append(slices.Clip(v.events), e)
		}
		v.st.Apply(e)
	}
	v.read += int64(n)
	return v, nil
}

// record writes ev and folds it in. An event the state folds from goes into
// the state file first, with the length the events file has once ev is
// written. The plan files ev makes needless go after it (4.5.9, 4.5.10,
// 4.6.6); where they can't, ev is recorded all the same, and its entry
// comes back with the error.
func (t *tx) record(ev seam.Event) (seam.Entry, error) {
	e := seam.Entry{Time: t.run.store.now(), Event: ev}
	b, err := seam.MarshalEntry(e)
	if err != nil {
		return seam.Entry{}, err
	}
	line := append(b, '\n')
	end := t.v.read + int64(len(line))
	events := t.v.events
	if folds(ev) {
		events = append(slices.Clip(events), e)
		if err := writeState(t.run.path(stateFile), end, events); err != nil {
			return seam.Entry{}, err
		}
	}
	if err := t.j.write(line); err != nil {
		return seam.Entry{}, err
	}
	if durable(ev) {
		if err := t.j.sync(); err != nil {
			return seam.Entry{}, err
		}
	}
	t.v.events, t.v.read = events, end
	t.v.st.Apply(e)
	if err := t.run.tidyPlans(ev, t.v.st); err != nil {
		return e, fmt.Errorf("tidy the plan files of run %s: %w", t.run.code, err)
	}
	return e, nil
}

// durable reports whether ev is put on disk before it's taken as recorded:
// a run's start, the answers, a cancel, a sign-in and a close.
func durable(ev seam.Event) bool {
	switch ev.Type() {
	case seam.TypeRunStarted, seam.TypeAnswered, seam.TypeCancelRequested, seam.TypeSignedIn,
		seam.TypeRunFinished:
		return true
	case seam.TypeUnitStarted, seam.TypeUnitOutput, seam.TypeUnitPlanned, seam.TypeUnitApplied,
		seam.TypeUnitFailed, seam.TypeUnitSkipped, seam.TypeUnitExcluded, seam.TypeProgress,
		seam.TypeSummary, seam.TypeNoteAttached, seam.TypeApprovalWaiting, seam.TypeApplyStarted,
		seam.TypeSignInStarted, seam.TypeRoundFinished:
		return false
	}
	return false
}

// Append records e on the run, checked under its lock against the run's
// state, and is e's entry and the state it leaves. An event the state
// doesn't take is refused with a *RefusedError, as are a start, an answer,
// a cancel and a sign-in, which Start, the answers and SignIn record. Where
// e is recorded but the plan files it makes needless can't go, its entry
// and state come back with the error.
func (r *Run) Append(e seam.Event) (seam.Entry, RunState, error) {
	var entry seam.Entry
	st, err := r.transact(func(t *tx) error {
		if checkedElsewhere(e.Type()) || !t.v.st.takes(e) {
			return &RefusedError{Event: e.Type(), Run: t.v.st}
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
