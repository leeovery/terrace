package record

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// planJSONFile is the name of a unit's kept plan JSON, in its unit's
// folder, as Terragrunt names the plan JSON it saves.
const planJSONFile = "tfplan.json"

// RoundDir is the folder for round's Terragrunt runs, made readable by the
// user alone, which keeps the plan files they save in it so, whatever mode
// the tools give them (7.5.3). It goes, plan files and all, once the round's
// apply finishes or the run ends (4.5.9, 4.5.10). Where the state folder
// fails, its error is a *StateError.
func (r *Run) RoundDir(round int) (string, error) {
	dir := r.roundDir(round)
	if err := ensureDir(dir); err != nil {
		return "", stateFailed(fmt.Errorf("make round %d's folder: %w", round, err))
	}
	return dir, nil
}

func (r *Run) roundDir(round int) string {
	return r.path(roundsDir, strconv.Itoa(round))
}

// SavePlanJSON keeps the unit's plan JSON for round, its sensitive values
// masked by the caller, so show works once the plan files are gone (7.5.2).
// Where the state folder fails, its error is a *StateError.
func (r *Run) SavePlanJSON(round int, u unit.Path, masked []byte) error {
	p := r.planJSONPath(round, u)
	err := ensureDir(filepath.Dir(p))
	if err == nil {
		err = writeFile(p, masked)
	}
	if err != nil {
		return stateFailed(fmt.Errorf("keep plan JSON for %s: %w", u, err))
	}
	return nil
}

// PlanJSON is the unit's kept plan JSON for round. Where none is kept, its
// error wraps ErrNotKept, and where the state folder fails, it's a
// *StateError.
func (r *Run) PlanJSON(round int, u unit.Path) ([]byte, error) {
	b, err := os.ReadFile(r.planJSONPath(round, u))
	if err != nil {
		return nil, stateFailed(fmt.Errorf("plan JSON of %s in round %d: %w", u, round, notKept(err)))
	}
	return b, nil
}

// planJSONPath is where the unit's plan JSON for round is kept: at the
// unit's path in the round's folder, as Terragrunt lays out its plans.
func (r *Run) planJSONPath(round int, u unit.Path) string {
	return r.path(planJSONDir, strconv.Itoa(round), filepath.FromSlash(u.String()), planJSONFile)
}

// tidyPlans deletes the plan files ev makes needless, which leaves the run
// in st: a round's once its apply finishes, and every one once the run has
// ended.
func (r *Run) tidyPlans(ev seam.Event, st RunState) error {
	if st.State.Ended() {
		return r.dropPlans()
	}
	if ev, ok := ev.(seam.RoundFinished); ok {
		return os.RemoveAll(r.roundDir(ev.Round))
	}
	return nil
}

// dropPlans deletes every round's folder the run holds, plan files and all.
func (r *Run) dropPlans() error {
	return os.RemoveAll(r.path(roundsDir))
}

// notKept translates a file gone missing into ErrNotKept.
func notKept(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotKept
	}
	return err
}
