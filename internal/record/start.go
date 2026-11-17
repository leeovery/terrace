package record

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/seam"
)

// Start starts a run (4.1.1, 4.2.7). Under the repo's lock, so two runs that
// start at once can't both pass, it closes the runs whose process has gone,
// prunes the records past keeping, refuses the run where another is in its
// way, gives it a code no kept run has, and writes its record with started
// as its first event, its Code filled in. The run's lease comes back held,
// for the caller to hand to the run's process.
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
		return nil, nil, &OverlapError{Run: other}
	}
	taken := make(map[string]bool, len(kept))
	for _, k := range kept {
		taken[k.Code] = true
	}
	code, err := s.allocate(taken)
	if err != nil {
		return nil, nil, err
	}
	started.Code = code
	return s.create(started, facts)
}

// create writes a new run's record: its lease taken first, so no reader that
// finds its start finds it dead.
func (s *Store) create(started seam.RunStarted, facts Facts) (*Run, *Lease, error) {
	r := &Run{store: s, code: started.Code}
	if err := os.Mkdir(r.path(), dirMode); err != nil {
		return nil, nil, fmt.Errorf("start run %s: %w", r.code, err)
	}
	lease, err := r.takeLease()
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
	j, err := openJournal(r.path(eventsFile))
	if err != nil {
		return err
	}
	defer func() { _ = j.close() }() // the start is written or has failed already
	return j.append(seam.Entry{Time: r.store.now(), Event: started})
}

// sweep is every kept run as it stands, the runs whose process has gone
// closed as failed. It deletes the records past keeping, never a live one's
// (10.3.3, 10.3.4), and any a start that died left half made. The caller
// holds the repo's lock, so no start is under way.
func (s *Store) sweep() ([]RunState, error) {
	codes, err := s.codes()
	if err != nil {
		return nil, err
	}
	var kept []RunState
	for _, code := range codes {
		r := &Run{store: s, code: code}
		st, err := r.State()
		if err != nil {
			return nil, err
		}
		if st.State == "" || (st.State.Ended() && s.now().Sub(st.StartedAt) > retention) {
			if err := os.RemoveAll(r.path()); err != nil {
				return nil, fmt.Errorf("prune run %s: %w", code, err)
			}
			continue
		}
		kept = append(kept, st)
	}
	return kept, nil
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

// states is every kept run but skip's, as it stands.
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
		st, err := (&Run{store: s, code: code}).State()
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
