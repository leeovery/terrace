package record

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"

	"github.com/leeovery/terrace/internal/seam"
)

// Run is a kept run's record.
type Run struct {
	store *Store
	code  string
}

// Run is the kept run with code. Its error is a *NotFoundError where no kept
// run has it.
func (s *Store) Run(code string) (*Run, error) {
	r := &Run{store: s, code: code}
	if !validCode(code) {
		return nil, &NotFoundError{Code: code}
	}
	if _, err := os.Stat(r.path(eventsFile)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, &NotFoundError{Code: code}
		}
		return nil, err
	}
	return r, nil
}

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
	return readEntries(r.path(eventsFile))
}

// State is the run as it stands. A live run whose process has gone without
// closing it is closed as failed first (4.6.6).
func (r *Run) State() (RunState, error) {
	entries, err := r.Entries()
	if err != nil {
		return RunState{}, err
	}
	st := Fold(entries)
	if !st.Live() {
		return st, nil
	}
	alive, err := r.alive()
	if err != nil || alive {
		return st, err
	}
	return r.closeDead()
}

// closeDead closes the run as failed, its process gone: its close says so,
// and what the run was doing (4.6.6). Its plan files go, and it holds no
// units.
func (r *Run) closeDead() (RunState, error) {
	return r.transact(func(t *tx) error {
		if !t.st.Live() {
			return nil
		}
		return t.record(seam.RunFinished{
			End:          seam.StateFailed,
			Round:        t.st.Round,
			Rounds:       t.st.Rounds,
			Duration:     r.store.now().Sub(t.st.StartedAt),
			StoppedWhile: t.st.State,
		})
	})
}

// Append records e on the run, under its lock, and is e as recorded. Plan
// files go as e makes them needless (4.5.9, 4.5.10): a unit's earlier rounds'
// once its UnitPlanned is recorded, a unit's once its UnitApplied is, and
// every one once the RunFinished is.
//
// A run's start and its answers aren't appended: Start and the answers
// record them, each checked first.
func (r *Run) Append(e seam.Event) (seam.Entry, error) {
	switch e.(type) {
	case seam.RunStarted, seam.Answered, seam.CancelRequested:
		return seam.Entry{}, fmt.Errorf("append %s to run %s: it's recorded only once checked", e.Type(), r.code)
	}
	entry := seam.Entry{Time: r.store.now(), Event: e}
	j, err := openJournal(r.path(eventsFile))
	if err != nil {
		return seam.Entry{}, err
	}
	defer func() { _ = j.close() }() // the append is written or has failed already
	if err := j.append(entry); err != nil {
		return seam.Entry{}, err
	}
	if err := r.tidyPlans(e); err != nil {
		return seam.Entry{}, err
	}
	return entry, nil
}

// tx is a run's events, read under its lock and folded, for a change that
// turns on the run's state.
type tx struct {
	run *Run
	j   *journal
	st  RunState
}

// record appends ev and folds it in. A run it ends gives up its plan files.
func (t *tx) record(ev seam.Event) error {
	e := seam.Entry{Time: t.run.store.now(), Event: ev}
	if err := t.j.append(e); err != nil {
		return err
	}
	t.st.Apply(e)
	if t.st.State.Ended() {
		return t.run.dropPlans()
	}
	return nil
}

// transact runs fn on the run's state under its lock, and is the state fn
// leaves.
func (r *Run) transact(fn func(*tx) error) (RunState, error) {
	j, err := openJournal(r.path(eventsFile))
	if err != nil {
		return RunState{}, err
	}
	defer func() { _ = j.close() }() // what fn records is written or has failed already
	entries, err := j.entries()
	if err != nil {
		return RunState{}, err
	}
	t := &tx{run: r, j: j, st: Fold(entries)}
	if err := fn(t); err != nil {
		return RunState{}, err
	}
	return t.st, nil
}

// tidyPlans deletes the plan files e makes needless.
func (r *Run) tidyPlans(e seam.Event) error {
	switch ev := e.(type) {
	case seam.UnitPlanned:
		return r.supersede(ev.Round, ev.Unit)
	case seam.UnitApplied:
		return removeFile(r.planPath(ev.Round, ev.Unit))
	case seam.RunFinished:
		return r.dropPlans()
	}
	return nil
}

// supersede deletes the unit's plan files of the rounds before round, now
// its plan for round is saved, and keeps that one to the user alone, however
// the tool wrote it.
func (r *Run) supersede(round int, unit string) error {
	for earlier := 1; earlier < round; earlier++ {
		if err := removeFile(r.planPath(earlier, unit)); err != nil {
			return err
		}
	}
	err := os.Chmod(r.planPath(round, unit), fileMode)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// dropPlans deletes every plan file the run holds.
func (r *Run) dropPlans() error {
	return os.RemoveAll(r.path(plansDir))
}

func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// planPath is where the unit's plan file for round lives. A unit's path
// holds slashes, so it's escaped into one name.
func (r *Run) planPath(round int, unit string) string {
	return r.path(plansDir, strconv.Itoa(round), url.PathEscape(unit)+".tfplan")
}

func (r *Run) planJSONPath(round int, unit string) string {
	return r.path(planJSONDir, strconv.Itoa(round), url.PathEscape(unit)+".json")
}

// PlanFile is the path to save the unit's plan for round to (-out), made
// empty and readable by the user alone (7.5.3); recording the unit's
// UnitPlanned keeps it so, however the tool wrote it.
func (r *Run) PlanFile(round int, unit string) (string, error) {
	p := r.planPath(round, unit)
	if err := ensureDir(filepath.Dir(p)); err != nil {
		return "", fmt.Errorf("make plan file for %s: %w", unit, err)
	}
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, fileMode)
	if err != nil {
		return "", fmt.Errorf("make plan file for %s: %w", unit, err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("make plan file for %s: %w", unit, err)
	}
	return p, nil
}

// SavePlanJSON keeps the unit's plan JSON for round, its sensitive values
// masked by the caller, so show works once the plan files are gone (7.5.2).
func (r *Run) SavePlanJSON(round int, unit string, masked []byte) error {
	p := r.planJSONPath(round, unit)
	if err := ensureDir(filepath.Dir(p)); err != nil {
		return fmt.Errorf("keep plan JSON for %s: %w", unit, err)
	}
	if err := writeFile(p, masked); err != nil {
		return fmt.Errorf("keep plan JSON for %s: %w", unit, err)
	}
	return nil
}

// PlanJSON is the unit's kept plan JSON for round.
func (r *Run) PlanJSON(round int, unit string) ([]byte, error) {
	return os.ReadFile(r.planJSONPath(round, unit))
}

// LogFile opens the run's raw log to append to, to hand to the tools as their
// output: it keeps their bytes as written (10.2.4).
func (r *Run) LogFile() (*os.File, error) {
	return os.OpenFile(r.path(logFile), os.O_WRONLY|os.O_APPEND|os.O_CREATE, fileMode)
}

// ReadLog opens the run's raw log to read.
func (r *Run) ReadLog() (*os.File, error) {
	return os.Open(r.path(logFile))
}

// Facts are what a run's record holds beside its events (10.2.3).
type Facts struct {
	// Tools are the tools the run runs with, and their versions (4.1.8).
	Tools []Tool `json:"tools"`
	// Unset are the names of the variables the clean environment removed;
	// never their values.
	Unset []string `json:"unset,omitempty"`
	// Root is the clone or worktree the run started in.
	Root string `json:"root"`
}

// Tool is a tool a run runs with, such as terragrunt or tofu, and its
// version.
type Tool struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// Facts are the run's facts.
func (r *Run) Facts() (Facts, error) {
	b, err := os.ReadFile(r.path(factsFile))
	if err != nil {
		return Facts{}, err
	}
	var f Facts
	if err := json.Unmarshal(b, &f); err != nil {
		return Facts{}, fmt.Errorf("read %s: %w", r.path(factsFile), err)
	}
	return f, nil
}
