package record

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/leeovery/terrace/internal/seam"
)

// Run is a kept run's record. A Run is safe for use by several goroutines.
type Run struct {
	store *Store
	code  seam.Code
	// folder is the name of the run's folder in runs/: its code, but while
	// its start makes it.
	folder string
	// mu guards seen, the record as the handle last read it under the run's
	// lock, which its next change reads on from.
	mu   sync.Mutex
	seen view
}

// Run is the kept run with code. Its error is a *NotFoundError where no kept
// run has it.
func (s *Store) Run(code seam.Code) (*Run, error) {
	if _, err := seam.ParseCode(string(code)); err != nil {
		return nil, &NotFoundError{Code: code}
	}
	r := s.run(code)
	if _, err := os.Stat(r.path()); err != nil {
		return nil, r.failed(err)
	}
	return r, nil
}

func (s *Store) run(code seam.Code) *Run { return &Run{store: s, code: code, folder: string(code)} }

// Code is the run's code.
func (r *Run) Code() seam.Code { return r.code }

// Dir is the run's folder.
func (r *Run) Dir() string { return r.path() }

func (s *Store) path(name ...string) string {
	return filepath.Join(append([]string{s.dir}, name...)...)
}

func (r *Run) path(name ...string) string {
	return r.store.path(append([]string{runsDir, r.folder}, name...)...)
}

// Entries are the run's events, in the order they were recorded, but for
// those of the types skip names, which are passed over undecoded, as a
// reader that needs none of a run's output lines passes them.
func (r *Run) Entries(skip ...seam.Type) ([]seam.Entry, error) {
	entries, err := readEntries(r.path(eventsFile), skip...)
	return entries, r.failed(err)
}

// State is the run as it stands. A run whose process has gone without
// closing it is closed first, as failed where it was live (4.6.6), and one
// whose question has outlived its plan has expired (4.4.4), whoever looks
// first. A run whose lease can't be probed is taken as alive, and one that
// can't be closed or expired here stands as read, its Unsettled saying
// why. A run whose record
// can't be read is the state its readable lines fold to, its Unreadable
// saying why: it isn't closed, and it holds its units while its lease is
// held or can't be probed, but for one closed to this user, which holds them
// only while its folder has changed within the longest plan expiry and
// deniedMargin. The error is a
// *NotFoundError for a run that has gone, ctx's where it ends while State
// waits for the run's lock, and a *RecordedError beside the state a close or
// expiry left, where what followed it failed.
func (r *Run) State(ctx context.Context) (RunState, error) {
	st, err := r.read()
	if err != nil || st.State.Ended() && !st.unclosed() {
		return st, err
	}
	gone, probe := r.gone(st)
	if st.readWhole() && (gone || st.lapsed(r.store.now())) {
		settled, err := r.settle(ctx)
		if err == nil || recorded(err) || isNotFound(err) || ctx.Err() != nil {
			return settled, err
		}
		st = unsettled(st, err)
	}
	return r.judged(st, gone, probe), nil
}

// unsettled is st, which couldn't be settled for err: unreadable where a
// line this terrace can't read landed since it was read, and as read for
// anything else, a record it can read but not write to included.
func unsettled(st RunState, err error) RunState {
	if unreadable, ok := errors.AsType[*UnreadableError](err); ok && errors.Is(unreadable, errUnreadLine) {
		st.Unreadable = unreadable
	} else {
		st.Unsettled = err
	}
	return st
}

// judged is the run in st with what its lease says: gone, or held,
// where probe is nil; taken as held where it isn't, probe being its
// Unsettled. A run whose record can't be read holds its units while its
// lease is held, but one closed to this user, its lease too, holds them only
// while its folder has changed within the store's deniedHold.
func (r *Run) judged(st RunState, gone bool, probe error) RunState {
	st.Unsettled = errors.Join(st.Unsettled, probe)
	if st.readWhole() {
		return st
	}
	st.held = !gone
	if errors.Is(probe, fs.ErrPermission) {
		st.held = r.changedWithin(r.store.deniedHold)
	}
	return st
}

// changedWithin reports whether the run's folder last changed within d of
// now, or can't be told not to have.
func (r *Run) changedWithin(d time.Duration) bool {
	info, err := os.Stat(r.path())
	return err != nil || r.store.now().Sub(info.ModTime()) <= d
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
// Unreadable saying why, ErrNoStart where they hold no start, as a folder
// with no events file holds none.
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
	if err != nil {
		st.Unreadable = r.unreadable(err)
	}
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

// settle brings the run up to date under its lock, as State says.
func (r *Run) settle(ctx context.Context) (RunState, error) {
	return r.transact(ctx, func(t *tx) error {
		var after aftermath
		if err := t.settle(&after, r.store.now()); err != nil {
			return err
		}
		return after.err()
	})
}
