package record

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// PlanFile is the path to save the unit's plan for round to (-out), made
// empty and readable by the user alone (7.5.3); recording the unit's
// UnitPlanned keeps it so, however the tool wrote it. Where the state folder
// fails, its error is a *StateError.
func (r *Run) PlanFile(round int, u unit.Path) (string, error) {
	p := r.planPath(round, u)
	if err := makePlanFile(p); err != nil {
		return "", stateFailed(fmt.Errorf("make plan file for %s: %w", u, err))
	}
	return p, nil
}

func makePlanFile(p string) error {
	if err := ensureDir(filepath.Dir(p)); err != nil {
		return err
	}
	f, err := openFile(p, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return err
	}
	return f.Close()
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

// planPath is where the unit's plan file for round lives, named for a hash
// of the unit's path: a path holds slashes, may pass a name's longest, and
// may differ from another only in case, which a folder that ignores case
// would take as one name.
func (r *Run) planPath(round int, u unit.Path) string {
	return r.path(plansDir, strconv.Itoa(round), planName(u)+".tfplan")
}

func (r *Run) planJSONPath(round int, u unit.Path) string {
	return r.path(planJSONDir, strconv.Itoa(round), planName(u)+".json")
}

func planName(u unit.Path) string {
	sum := sha256.Sum256([]byte(u.String()))
	return hex.EncodeToString(sum[:8])
}

// tidyPlans deletes the plan files ev makes needless, which leaves the run
// in st: a unit's earlier rounds' once its UnitPlanned is recorded, a unit's
// once its UnitApplied is, and every one once the run has ended.
func (r *Run) tidyPlans(ev seam.Event, st RunState) error {
	if st.State.Ended() {
		return r.dropPlans()
	}
	switch ev := ev.(type) {
	case seam.UnitPlanned:
		return r.supersede(ev.Round, ev.Unit)
	case seam.UnitApplied:
		return removeFile(r.planPath(ev.Round, ev.Unit))
	}
	return nil
}

// supersede deletes the unit's plan files of the rounds before round, now
// its plan for round is saved, and keeps that one to the user alone, however
// the tool wrote it.
func (r *Run) supersede(round int, u unit.Path) error {
	for earlier := 1; earlier < round; earlier++ {
		if err := removeFile(r.planPath(earlier, u)); err != nil {
			return err
		}
	}
	err := os.Chmod(r.planPath(round, u), fileMode)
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

// notKept translates a file gone missing into ErrNotKept.
func notKept(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return ErrNotKept
	}
	return err
}
