package record

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/leeovery/terrace/internal/seam"
)

// Run is a kept run's record. A Run is safe for use by several goroutines.
type Run struct {
	store *Store
	code  string
	// mu guards seen, the record as the handle last read it under the run's
	// lock, which its next change reads on from.
	mu   sync.Mutex
	seen view
}

// Run is the kept run with code. Its error is a *NotFoundError where no kept
// run has it.
func (s *Store) Run(code string) (*Run, error) {
	r := s.run(code)
	if !validCode(code) {
		return nil, &NotFoundError{Code: code}
	}
	if _, err := os.Stat(r.path(eventsFile)); err != nil {
		return nil, r.notFound(err)
	}
	return r, nil
}

func (s *Store) run(code string) *Run { return &Run{store: s, code: code} }

// Code is the run's code.
func (r *Run) Code() string { return r.code }

// Dir is the run's folder.
func (r *Run) Dir() string { return r.path() }

func (s *Store) path(name ...string) string {
	return filepath.Join(append([]string{s.dir}, name...)...)
}

func (r *Run) path(name ...string) string {
	return r.store.path(append([]string{runsDir, r.code}, name...)...)
}

// Entries are the run's events, in the order they were recorded.
func (r *Run) Entries() ([]seam.Entry, error) {
	entries, err := readEntries(r.path(eventsFile))
	return entries, r.notFound(err)
}

// State is the run as it stands. A live run whose process has gone without
// closing it is closed as failed first (4.6.6). A run whose record can't be
// read whole is the state its readable lines fold to, its Unreadable saying
// why, and holds its units while its lease is held; it isn't closed, as
// nothing can be written to it here.
func (r *Run) State(ctx context.Context) (RunState, error) {
	st, err := r.read()
	switch {
	case err != nil:
		return RunState{}, err
	case st.Unreadable != nil:
		return r.judgeUnreadable(st)
	case !st.Live():
		return st, nil
	}
	gone, err := r.gone(st)
	if err != nil || !gone {
		return st, err
	}
	closed, err := r.closeDead(ctx)
	if _, unreadable := errors.AsType[*UnreadableError](err); unreadable {
		// A line this terrace can't read landed since the read above: the run
		// is judged as one it can't read.
		if st, err = r.read(); err != nil {
			return RunState{}, err
		}
		return r.judgeUnreadable(st)
	}
	return closed, err
}

// standing is the run as it stands, for a sweep or a list. A dead run's
// close that took, but whose aftermath failed, is the run's state all the
// same: the sweep drops an ended run's plan files itself, and one run's
// failure mustn't stop every start.
func (r *Run) standing(ctx context.Context) (RunState, error) {
	st, err := r.State(ctx)
	if recorded(err) {
		return st, nil
	}
	return st, err
}

// judgeUnreadable is the unreadable run in st, holding its units where its
// lines don't say it ended and its process still holds its lease.
func (r *Run) judgeUnreadable(st RunState) (RunState, error) {
	if st.State.Ended() {
		return st, nil
	}
	gone, err := r.gone(st)
	if err != nil {
		return RunState{}, err
	}
	st.held = !gone
	return st, nil
}

// read is the run as its record stands, read without its lock: its state
// file's checkpoint, where the events file bears it out, then the lines
// written since. The events file gone is a *NotFoundError; anything else
// that stops the read leaves the state its readable lines fold to, with
// Unreadable saying why.
func (r *Run) read() (RunState, error) {
	f, err := os.Open(r.path(eventsFile))
	if err != nil {
		return RunState{}, r.notFound(err)
	}
	defer func() { _ = f.Close() }() // read only
	v, _ := loadState(r.path(stateFile), f)
	v, err = readOn(f, v)
	if v.st.Code == "" {
		v.st.Code = r.code
	}
	v.st.Unreadable = err
	return v.st, nil
}

// closeDead closes the live run as failed where its process has gone,
// checked again under its lock. Its close is dated when the death was
// noticed, and says what the run was doing (4.6.6).
func (r *Run) closeDead(ctx context.Context) (RunState, error) {
	return r.transact(ctx, func(t *tx) error { return t.closeIfDead() })
}

func (t *tx) closeIfDead() error {
	st := t.v.st
	if !st.Live() {
		return nil
	}
	gone, err := t.run.gone(st)
	if err != nil || !gone {
		return err
	}
	_, err = t.record(seam.RunFinished{
		End:          seam.StateFailed,
		Round:        st.Round,
		Rounds:       st.Rounds,
		Duration:     t.run.store.now().Sub(st.StartedAt),
		StoppedWhile: st.doing(),
	})
	return err
}
