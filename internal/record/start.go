package record

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/seam"
)

// Start starts a run (4.1.1, 4.2.7). Under the repo's lock, so two runs that
// start at once can't both pass, it closes the runs whose process has gone,
// prunes the records past keeping, refuses the run where another is in its
// way, gives it a code no kept run has, and writes its record with started
// as its first event, its Code and Host filled in. The run's lease comes
// back held, for the caller to hand to the run's process.
//
// A refused run gets no code and no record (4.1.2): its error is an
// *OverlapError naming the run in its way.
func (s *Store) Start(started seam.RunStarted, facts Facts) (*Run, *Lease, error) {
	release, err := s.lockRepo()
	if err != nil {
		return nil, nil, err
	}
	defer release()
	kept, err := s.sweep()
	if err != nil {
		return nil, nil, err
	}
	if other, ok := Overlap(kept, started.Verb, unitPaths(started.Units)); ok {
		return nil, nil, s.overlap(other)
	}
	taken := make(map[string]bool, len(kept))
	for _, k := range kept {
		taken[k.Code] = true
	}
	code, err := s.allocate(taken)
	if err != nil {
		return nil, nil, err
	}
	started.Code, started.Host = code, s.host
	return s.create(started, facts)
}

// overlap is the error that refuses a run in other's way, naming other's
// host where it isn't this one.
func (s *Store) overlap(other RunState) *OverlapError {
	e := &OverlapError{Run: other}
	if other.Host.Name != s.host.Name {
		e.Host = other.Host.Name
	}
	return e
}

// create writes a new run's record: its lease taken first, so no reader that
// finds its start finds it dead.
func (s *Store) create(started seam.RunStarted, facts Facts) (*Run, *Lease, error) {
	r := s.run(started.Code)
	if err := os.Mkdir(r.path(), dirMode); err != nil {
		return nil, nil, fmt.Errorf("start run %s: %w", r.code, err)
	}
	err := os.Chmod(r.path(), dirMode)
	var lease *Lease
	if err == nil {
		lease, err = r.takeLease()
	}
	if err == nil {
		err = r.writeStart(started, facts)
		if err != nil {
			err = errors.Join(err, lease.Close())
		}
	}
	if err != nil {
		return nil, nil, fmt.Errorf("start run %s: %w", r.code, errors.Join(err, os.RemoveAll(r.path())))
	}
	return r, lease, nil
}

func (r *Run) writeStart(started seam.RunStarted, facts Facts) error {
	b, err := json.Marshal(facts)
	if err != nil {
		return err
	}
	if err := writeFile(r.path(factsFile), b); err != nil {
		return err
	}
	_, err = r.transactWith(os.O_CREATE, func(t *tx) error {
		_, err := t.record(started)
		return err
	})
	return err
}

// sweep is every kept run as it stands, the runs whose process has gone
// closed as failed. It deletes the plan files of every ended run, and the
// records past keeping, never a live one's (10.3.3, 10.3.4), and any a start
// that died left half made. The caller holds the repo's lock, so no start
// is under way.
func (s *Store) sweep() ([]RunState, error) {
	codes, err := s.codes()
	if err != nil {
		return nil, err
	}
	var kept []RunState
	for _, code := range codes {
		r := s.run(code)
		st, err := r.State()
		if isNotFound(err) || (err == nil && st.State == "") {
			if err := r.prune(); err != nil {
				return nil, err
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if !st.State.Ended() {
			kept = append(kept, st)
			continue
		}
		if err := r.dropPlans(); err != nil {
			return nil, fmt.Errorf("drop the plan files of run %s: %w", code, err)
		}
		if s.now().Sub(st.StartedAt) > retention {
			if err := r.prune(); err != nil {
				return nil, err
			}
			continue
		}
		kept = append(kept, st)
	}
	return kept, nil
}

// prune deletes the run's record, under its lock where it has an events
// file, so no event is half written as it goes.
func (r *Run) prune() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	j, err := openJournal(r.path(eventsFile), 0)
	switch {
	case err == nil:
		defer func() { _ = j.close() }() // the file is deleted; nothing written is kept
	case errors.Is(err, fs.ErrNotExist):
	default:
		return fmt.Errorf("prune run %s: %w", r.code, err)
	}
	if err := os.RemoveAll(r.path()); err != nil {
		return fmt.Errorf("prune run %s: %w", r.code, err)
	}
	return nil
}

// List is the repo's kept runs, newest first, each as it stands; a run whose
// process has gone is closed as failed first.
func (s *Store) List() ([]RunState, error) {
	runs, err := s.states("")
	if err != nil {
		return nil, err
	}
	slices.SortFunc(runs, func(a, b RunState) int {
		if c := b.StartedAt.Compare(a.StartedAt); c != 0 {
			return c
		}
		return strings.Compare(a.Code, b.Code)
	})
	return runs, nil
}

// states is every kept run but skip's, as it stands. A run pruned as it's
// read is passed over.
func (s *Store) states(skip string) ([]RunState, error) {
	codes, err := s.codes()
	if err != nil {
		return nil, err
	}
	var runs []RunState
	for _, code := range codes {
		if code == skip {
			continue
		}
		st, err := s.run(code).State()
		if isNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if st.State != "" {
			runs = append(runs, st)
		}
	}
	return runs, nil
}

// codes are the codes of the runs the repo's folder holds.
func (s *Store) codes() ([]string, error) {
	entries, err := os.ReadDir(s.path(runsDir))
	if err != nil {
		return nil, err
	}
	var codes []string
	for _, e := range entries {
		if e.IsDir() && validCode(e.Name()) {
			codes = append(codes, e.Name())
		}
	}
	return codes, nil
}
