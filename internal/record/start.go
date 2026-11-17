package record

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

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
func (s *Store) Start(ctx context.Context, started seam.RunStarted, facts Facts) (*Run, *Lease, error) {
	release, err := s.lockRepo(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer release()
	kept, err := s.sweep(ctx)
	if err != nil {
		return nil, nil, err
	}
	if other, ok := Overlap(kept, started.Verb, unitPaths(started.Units)); ok {
		return nil, nil, &OverlapError{Run: other}
	}
	codes, err := s.codes()
	if err != nil {
		return nil, nil, err
	}
	taken := make(map[seam.Code]bool, len(codes))
	for _, c := range codes {
		taken[c] = true
	}
	code, err := s.allocate(taken)
	if err != nil {
		return nil, nil, err
	}
	started.Code, started.Host = code, s.host
	return s.create(ctx, started, facts)
}

// create writes a new run's record: its lease taken first, so no reader that
// finds its start finds it dead.
func (s *Store) create(ctx context.Context, started seam.RunStarted, facts Facts) (*Run, *Lease, error) {
	r := s.run(started.Code)
	if err := os.Mkdir(r.path(), dirMode); err != nil {
		return nil, nil, fmt.Errorf("start run %s: %w", r.code, err)
	}
	err := os.Chmod(r.path(), dirMode)
	if err == nil {
		err = syncDir(s.path(runsDir))
	}
	var lease *Lease
	if err == nil {
		lease, err = r.takeLease()
	}
	if err == nil {
		err = r.writeStart(ctx, started, facts)
		if err != nil {
			err = errors.Join(err, lease.Close())
		}
	}
	if err != nil {
		return nil, nil, fmt.Errorf("start run %s: %w", r.code, errors.Join(err, os.RemoveAll(r.path())))
	}
	return r, lease, nil
}

func (r *Run) writeStart(ctx context.Context, started seam.RunStarted, facts Facts) error {
	b, err := json.Marshal(facts)
	if err != nil {
		return err
	}
	if err := writeFile(r.path(factsFile), b); err != nil {
		return err
	}
	_, err = r.locked(ctx, os.O_CREATE, func(t *tx) error {
		_, err := t.record(started)
		return err
	})
	return err
}

// sweep is every kept run as it stands, the runs whose process has gone
// closed as failed. It deletes the plan files of every ended run, and the
// records past keeping, never a live one's (10.3.3, 10.3.4), and any a start
// that died left half made. A run it can't read it goes on past. The caller
// holds the repo's lock, so no start is under way.
func (s *Store) sweep(ctx context.Context) ([]RunState, error) {
	codes, err := s.codes()
	if err != nil {
		return nil, err
	}
	var kept []RunState
	for _, code := range codes {
		st, keep, err := s.sweepRun(ctx, s.run(code))
		if err != nil {
			return nil, err
		}
		if keep {
			kept = append(kept, st)
		}
	}
	return kept, nil
}

// sweepRun is r as it stands, and whether it's kept. A record a start left
// half made goes, unless a process holds its lease. One that holds nothing,
// ended or unreadable with its lease free, goes once it's past keeping, an
// ended run by its start and an unreadable one by its folder's last change,
// which dropping its plan files makes, so they go after; until then it
// keeps no plan files.
func (s *Store) sweepRun(ctx context.Context, r *Run) (RunState, bool, error) {
	st, err := r.standing(ctx)
	switch {
	case err != nil:
		return RunState{}, false, err
	case errors.Is(st.Unreadable, ErrNoStart) && !st.held:
		return RunState{}, false, r.prune(ctx)
	case st.Holds() || st.Live() && st.Unreadable == nil:
		r.dropTemps(ctx)
		return st, true, nil
	}
	since, err := r.since(st)
	if err != nil {
		return RunState{}, false, err
	}
	if s.now().Sub(since) > retention {
		return RunState{}, false, r.prune(ctx)
	}
	if err := r.dropPlans(); err != nil {
		return RunState{}, false, fmt.Errorf("drop the plan files of run %s: %w", r.code, err)
	}
	r.dropTemps(ctx)
	return st, true, nil
}

// dropTemps deletes the temporary copies of the run's state file that a
// writer which died mid-write left, under the run's lock, so none is a live
// writer's. They're litter: where they can't go, the next sweep tries again.
func (r *Run) dropTemps(ctx context.Context) {
	pattern := r.path(tempPattern(stateFile))
	if temps, _ := filepath.Glob(pattern); len(temps) == 0 {
		return
	}
	j, err := openJournal(ctx, r.path(eventsFile), 0)
	if err != nil {
		return
	}
	defer func() { _ = j.close() }() // open for its lock alone
	temps, _ := filepath.Glob(pattern)
	for _, temp := range temps {
		_ = os.Remove(temp) // litter, as above
	}
}

// since is when the run that holds nothing is aged from: its start, or, for
// one that can't be read, its folder's last change.
func (r *Run) since(st RunState) (time.Time, error) {
	if st.Unreadable == nil {
		return st.StartedAt, nil
	}
	info, err := os.Stat(r.path())
	if err != nil {
		return time.Time{}, err
	}
	return info.ModTime(), nil
}

// prune deletes the run's record, under its lock where it has an events
// file, so no event is half written as it goes.
func (r *Run) prune(ctx context.Context) error {
	j, err := openJournal(ctx, r.path(eventsFile), 0)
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

// List is the repo's kept runs, newest first, each as it stands, as State
// gives it. A run whose record can't be read whole is listed as far as it
// can be, its Unreadable saying why; one with no start this terrace knows
// is listed only where a process holds its lease, as it then holds every
// unit.
func (s *Store) List(ctx context.Context) ([]RunState, error) {
	runs, err := s.states(ctx, "")
	if err != nil {
		return nil, err
	}
	runs = slices.DeleteFunc(runs, func(r RunState) bool { return errors.Is(r.Unreadable, ErrNoStart) && !r.held })
	slices.SortFunc(runs, func(a, b RunState) int {
		if c := b.StartedAt.Compare(a.StartedAt); c != 0 {
			return c
		}
		return strings.Compare(string(a.Code), string(b.Code))
	})
	return runs, nil
}

// states is every kept run but skip's, as it stands, those it can't read
// included. A run pruned as it's read is passed over.
func (s *Store) states(ctx context.Context, skip seam.Code) ([]RunState, error) {
	codes, err := s.codes()
	if err != nil {
		return nil, err
	}
	var runs []RunState
	for _, code := range codes {
		if code == skip {
			continue
		}
		st, err := s.run(code).standing(ctx)
		if isNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		runs = append(runs, st)
	}
	return runs, nil
}

// codes are the codes of the runs the repo's folder holds.
func (s *Store) codes() ([]seam.Code, error) {
	entries, err := os.ReadDir(s.path(runsDir))
	if err != nil {
		return nil, err
	}
	var codes []seam.Code
	for _, e := range entries {
		if code, err := seam.ParseCode(e.Name()); err == nil && e.IsDir() {
			codes = append(codes, code)
		}
	}
	return codes, nil
}
