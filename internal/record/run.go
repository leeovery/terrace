package record

import (
	"os"
	"path/filepath"
	"sync"

	"github.com/leeovery/terrace/internal/seam"
)

// Run is a kept run's record. A Run is safe for use by several goroutines.
type Run struct {
	store *Store
	code  string
	// mu serialises the handle's changes, and guards seen.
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

// State is the run as it stands. A live run on this host whose process has
// gone without closing it is closed as failed first (4.6.6).
func (r *Run) State() (RunState, error) {
	st, err := r.read()
	if err != nil || !st.Live() {
		return st, err
	}
	gone, err := r.gone(st)
	if err != nil || !gone {
		return st, err
	}
	return r.closeDead()
}

// read is the run as its record stands, read without its lock: from its
// state file, where the events file has caught up with it.
func (r *Run) read() (RunState, error) {
	end, events, ok, err := readState(r.path(stateFile))
	if err != nil {
		return RunState{}, err
	}
	if ok {
		info, err := os.Stat(r.path(eventsFile))
		if err != nil {
			return RunState{}, r.notFound(err)
		}
		if end <= info.Size() {
			return Fold(events), nil
		}
	}
	entries, err := r.Entries()
	if err != nil {
		return RunState{}, err
	}
	return Fold(entries), nil
}

// closeDead closes the live run as failed where its process has gone,
// checked again under its lock. Its close is dated when the death was
// noticed, and says what the run was doing (4.6.6).
func (r *Run) closeDead() (RunState, error) {
	return r.transact(func(t *tx) error { return t.closeIfDead() })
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
