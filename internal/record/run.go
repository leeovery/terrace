package record

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/leeovery/terrace/internal/seam"
)

// Run is a kept run's record. A Run is safe for use by several goroutines.
type Run struct {
	store *Store
	code  seam.Code
	// mu guards seen, the record as the handle last read it under the run's
	// lock, which its next change reads on from.
	mu   sync.Mutex
	seen view
}

// Run is the kept run with code. Its error is a *NotFoundError where no kept
// run has it.
func (s *Store) Run(code seam.Code) (*Run, error) {
	r := s.run(code)
	if _, err := seam.ParseCode(string(code)); err != nil {
		return nil, &NotFoundError{Code: code}
	}
	if _, err := os.Stat(r.path(eventsFile)); err != nil {
		return nil, r.notFound(err)
	}
	return r, nil
}

func (s *Store) run(code seam.Code) *Run { return &Run{store: s, code: code} }

// Code is the run's code.
func (r *Run) Code() seam.Code { return r.code }

// Dir is the run's folder.
func (r *Run) Dir() string { return r.path() }

func (s *Store) path(name ...string) string {
	return filepath.Join(append([]string{s.dir}, name...)...)
}

func (r *Run) path(name ...string) string {
	return r.store.path(append([]string{runsDir, string(r.code)}, name...)...)
}

// Entries are the run's events, in the order they were recorded.
func (r *Run) Entries() ([]seam.Entry, error) {
	entries, err := readEntries(r.path(eventsFile))
	return entries, r.notFound(err)
}

// State is the run as it stands. A live run whose process has gone without
// closing it is closed as failed first (4.6.6), and one whose question has
// outlived its plan has expired (4.4.4), whoever looks first. A run this
// can't read whole, probe or write to is the state its readable lines fold
// to, its Unreadable saying why, ErrNoStart where it holds no start this
// terrace knows: it holds its units while its lease is held or can't be
// probed, and it isn't closed. The error is a *NotFoundError for a run that
// has gone, ctx's where it ends while State waits for the run's lock, and a
// *RecordedError beside the state a close or expiry left, where what
// followed it failed.
func (r *Run) State(ctx context.Context) (RunState, error) {
	st, err := r.read()
	if err != nil || st.State.Ended() {
		return st, err
	}
	gone, probe := r.gone(st)
	if st.Unreadable == nil && probe == nil && (gone || st.lapsed(r.store.now())) {
		settled, err := r.settle(ctx)
		if err == nil || recorded(err) || isNotFound(err) || ctx.Err() != nil {
			return settled, err
		}
		st.Unreadable = err
	}
	st.Unreadable = errors.Join(st.Unreadable, probe)
	st.held = st.Unreadable != nil && !gone
	return st, nil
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

// read is the run as its record stands, read without its lock: its state
// file's checkpoint, where the events file bears it out, then the lines
// written since. The run's folder gone is a *NotFoundError; anything else
// that stops the read leaves the state its readable lines fold to, with
// Unreadable saying why, ErrNoStart where they hold no start, as an events
// file not made yet holds none.
func (r *Run) read() (RunState, error) {
	st, err := r.readEvents()
	if errors.Is(err, fs.ErrNotExist) {
		if _, gone := os.Stat(r.path()); errors.Is(gone, fs.ErrNotExist) {
			return RunState{}, &NotFoundError{Code: r.code}
		}
		err = nil
	}
	if err == nil && st.State == "" {
		err = ErrNoStart
	}
	if st.Code == "" {
		st.Code = r.code
	}
	st.Unreadable = err
	return st, nil
}

func (r *Run) readEvents() (RunState, error) {
	f, err := os.Open(r.path(eventsFile))
	if err != nil {
		return RunState{}, err
	}
	defer func() { _ = f.Close() }() // read only
	v, _ := loadState(r.path(stateFile), f)
	v, err = readOn(f, v)
	return v.st, err
}

// stale reports whether the live run in st is out of date: its question
// past its plan's expiry, or its process gone.
func (r *Run) stale(st RunState) (bool, error) {
	if st.lapsed(r.store.now()) {
		return true, nil
	}
	return r.gone(st)
}

// settle brings the run up to date under its lock, as State says.
func (r *Run) settle(ctx context.Context) (RunState, error) {
	return r.transact(ctx, func(t *tx) error {
		var after aftermath
		if _, err := t.settle(&after); err != nil {
			return err
		}
		return after.err()
	})
}
