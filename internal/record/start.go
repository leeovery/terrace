package record

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/seam"
)

// Start starts a run (4.1.1, 4.2.7). Under the repo's lock, so two runs that
// start at once can't both pass, it closes the runs whose process has gone,
// prunes the records past keeping, refuses the run where another is in its
// way, gives it a code no kept run has, and writes its record with started
// as its first event, its Code and Host filled in, beside its facts and
// input: what the run's process runs with, as its starter encodes it, which
// Input gives back, nil for none. The run's lease comes back held, for the
// caller to hand to the run's process.
//
// A refused run gets no code and no record (4.1.2): its error is an
// *OverlapError naming the run in its way. Where the state folder fails, its
// error is a *StateError.
func (s *Store) Start(ctx context.Context, started seam.RunStarted, facts Facts, input []byte) (*Run, *Lease, error) {
	run, lease, err := s.start(ctx, started, kept{facts: facts, input: input})
	return run, lease, stateFailed(err)
}

// kept is what a run's record keeps beside its events from its start.
type kept struct {
	facts Facts
	input []byte
}

func (s *Store) start(ctx context.Context, started seam.RunStarted, beside kept) (*Run, *Lease, error) {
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
	taken, err := s.taken()
	if err != nil {
		return nil, nil, err
	}
	code, err := s.allocate(taken)
	if err != nil {
		return nil, nil, err
	}
	started.Code, started.Host = code, s.host
	return s.create(ctx, started, beside)
}

// create writes a new run's record in a dot folder no reader reads, then
// puts it in place whole, its lease held and its start on disk, so no
// reader ever sees a run half made. The caller holds the repo's lock, so
// nothing else is put in place meanwhile.
func (s *Store) create(ctx context.Context, started seam.RunStarted, beside kept) (*Run, *Lease, error) {
	r := &Run{store: s, code: started.Code, folder: makingPrefix + string(started.Code)}
	lease, err := r.make(ctx, started, beside)
	if err == nil {
		if err = r.place(); err != nil {
			err = errors.Join(err, lease.Close())
		}
	}
	if err != nil {
		return nil, nil, fmt.Errorf("start run %s: %w", r.code, errors.Join(err, os.RemoveAll(r.path())))
	}
	return r, lease, nil
}

// make writes the run's record in its folder: its lease taken first, then
// its facts, its input and its start, on disk.
func (r *Run) make(ctx context.Context, started seam.RunStarted, beside kept) (*Lease, error) {
	if err := os.Mkdir(r.path(), dirMode); err != nil {
		return nil, err
	}
	if err := os.Chmod(r.path(), dirMode); err != nil {
		return nil, err
	}
	lease, err := r.takeLease()
	if err != nil {
		return nil, err
	}
	if err := r.writeStart(ctx, started, beside); err != nil {
		return nil, errors.Join(err, lease.Close())
	}
	return lease, nil
}

// place renames the run's folder to its code and puts the rename on disk.
// Its lease stays held: a lock is the file's, whatever its name. Where the
// rename can't be put on disk, it's undone, so the folder create removes is
// never a run placed: one that can't be undone stays, for a sweep to close.
func (r *Run) place() error {
	making, placed := r.path(), r.store.path(runsDir, string(r.code))
	if err := os.Rename(making, placed); err != nil {
		return err
	}
	if err := syncDir(r.store.path(runsDir)); err != nil {
		return errors.Join(err, os.Rename(placed, making))
	}
	r.folder = string(r.code)
	return nil
}

func (r *Run) writeStart(ctx context.Context, started seam.RunStarted, beside kept) error {
	b, err := json.Marshal(beside.facts)
	if err != nil {
		return err
	}
	if err := writeFile(r.path(factsFile), b); err != nil {
		return err
	}
	if beside.input != nil {
		if err := writeFile(r.path(inputFile), beside.input); err != nil {
			return err
		}
	}
	_, err = r.lockedWith(ctx, os.O_CREATE, func(t *tx) error {
		_, err := t.record(started, r.store.now())
		return err
	})
	return err
}

// sweep is every kept run as it stands, the runs whose process has gone
// without closing them closed. It deletes the plan files of every ended run, the
// records past keeping, never a live one's (10.3.3, 10.3.4), and the folders
// of starts that died before their run was made. A run it can't tidy, it
// keeps as it stands, for the next sweep, and one deleted by hand as it's
// read it passes over: one run never stops a start. The caller holds the
// repo's lock, so no start is under way.
func (s *Store) sweep(ctx context.Context) ([]RunState, error) {
	s.dropMaking()
	codes, err := s.codes()
	if err != nil {
		return nil, err
	}
	var kept []RunState
	for _, code := range codes {
		r := s.run(code)
		st, err := r.standing(ctx)
		switch {
		case isNotFound(err):
			continue
		case err != nil:
			return nil, err
		}
		if r.tidy(ctx, st) {
			kept = append(kept, st)
		}
	}
	return kept, nil
}

// tidy tidies the run in st, and reports whether it's kept. A run that
// holds nothing, ended, or unreadable with its lease free, goes once it's
// past keeping: an ended run by its start, and an unreadable one by its
// folder's last change, which dropping its plan files makes, so they go
// after; until then it keeps no plan files. What can't be done is left for
// the next sweep.
func (r *Run) tidy(ctx context.Context, st RunState) bool {
	if !st.Holds() && (!st.Live() || !st.readWhole()) {
		if since, err := r.since(st); err == nil && r.store.now().Sub(since) > retention && r.prune(ctx) == nil {
			return false
		}
		_ = r.dropPlans() // left for the next sweep, as above
	}
	r.dropTemps(ctx)
	return true
}

// dropMaking deletes the folders of starts that died before their run was
// made: a folder being made whose lease is free, left past makingLeft.
// They're litter: where one can't go, the next sweep tries again.
func (s *Store) dropMaking() {
	entries, err := os.ReadDir(s.path(runsDir))
	if err != nil {
		return
	}
	for _, e := range entries {
		code, made := strings.CutPrefix(e.Name(), makingPrefix)
		if !made || !e.IsDir() {
			continue
		}
		r := &Run{store: s, code: seam.Code(code), folder: e.Name()}
		info, err := os.Stat(r.path())
		if err != nil || s.now().Sub(info.ModTime()) <= makingLeft {
			continue
		}
		if held, err := r.leaseHeld(); err == nil && !held {
			_ = os.RemoveAll(r.path()) // litter, as above
		}
	}
}

// dropTemps deletes the temporary copies of the run's state file that a
// writer which died mid-write left, under the run's lock, so none is a live
// writer's. They're litter: where they can't go, the next sweep tries again.
func (r *Run) dropTemps(ctx context.Context) {
	if len(r.temps()) == 0 {
		return
	}
	j, err := openJournal(ctx, r.path(eventsFile), 0)
	if err != nil {
		return
	}
	defer func() { _ = j.close() }() // open for its lock alone
	for _, temp := range r.temps() {
		_ = os.Remove(temp) // litter, as above
	}
}

// temps are the paths of the temporary copies of the run's state file.
func (r *Run) temps() []string {
	entries, err := os.ReadDir(r.path())
	if err != nil {
		return nil
	}
	var temps []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), tempPrefix(stateFile)) {
			temps = append(temps, r.path(e.Name()))
		}
	}
	return temps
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
// can be, its Unreadable saying why. Where the state folder fails, its error
// is a *StateError.
func (s *Store) List(ctx context.Context) ([]RunState, error) {
	runs, err := s.states(ctx, "")
	if err != nil {
		return nil, stateFailed(err)
	}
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

// taken is every code a folder in runs/ has: a run's, or one being made.
func (s *Store) taken() (map[seam.Code]bool, error) {
	entries, err := os.ReadDir(s.path(runsDir))
	if err != nil {
		return nil, err
	}
	taken := make(map[seam.Code]bool, len(entries))
	for _, e := range entries {
		if code, err := seam.ParseCode(strings.TrimPrefix(e.Name(), makingPrefix)); err == nil {
			taken[code] = true
		}
	}
	return taken, nil
}

// codes are the codes of the runs the repo's folder holds, never one being
// made.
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
