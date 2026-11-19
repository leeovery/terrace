package terragrunt

import (
	"encoding/json/v2"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/unit"
)

// Status is how a unit's run ended, in the words of Terragrunt's report. A
// status Terragrunt adds is kept as written.
type Status string

// The statuses of Terragrunt 1.1.6's report, and four of terrace's own.
const (
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
	// StatusEarlyExit is a unit that didn't run, since a unit it waits on
	// failed: a dependency, or in a destroy or a destroy's plan, which run
	// a unit's dependents first, a dependent.
	StatusEarlyExit Status = "early exit"
	StatusExcluded  Status = "excluded"
	// StatusErrorIgnored is a unit whose run failed with an error its
	// errors block ignores, which Terragrunt reports succeeded: it saved
	// no plan, and applied nothing it can say. Its Cause is the rule
	// that ignored it.
	StatusErrorIgnored Status = "error ignored"
	// StatusNotRun is a unit of a run that ended cleanly the report gives
	// no row for: Terragrunt never said it ran.
	StatusNotRun Status = "not run"
	// StatusUnknown is a unit that may have run, which Terragrunt can't
	// say how ended: one a run that didn't end cleanly gives no row for,
	// or one an interrupted run reports failed for the interrupt alone,
	// which may have applied in the time Terragrunt gives it.
	StatusUnknown Status = "unknown"
	// StatusCancelled is a unit an interrupted run never ran, which
	// Terragrunt reports an early exit since the units it waits on read
	// StatusUnknown, or were themselves cancelled.
	StatusCancelled Status = "cancelled"
)

// Reason is why a unit's run ended as it did, in the words of Terragrunt's
// report. A reason Terragrunt adds is kept as written.
type Reason string

// The reasons of Terragrunt 1.1.6's report.
const (
	ReasonRetrySucceeded Reason = "retry succeeded"
	ReasonErrorIgnored   Reason = "error ignored"
	ReasonRunError       Reason = "run error"
	ReasonExcludeBlock   Reason = "exclude block"
	ReasonAncestorError  Reason = "ancestor error"
)

// Result is how one unit's run ended (spec 4.3.4).
type Result struct {
	Unit   unit.Path
	Status Status
	// Reason is why, where the report gives one.
	Reason Reason
	// Cause is the report's own account: Terragrunt's error for a failed
	// unit; for an early exit, the folder name of the unit it waited on,
	// or in a destroy or its plan, of one of its dependencies. Such a
	// run's report gives a unit it ran and failed as an early exit, with
	// another's reason and cause: read failed, it has neither.
	Cause string
	// Ancestor is, for an early exit, the failed unit it waited on: of
	// the units it waits on, the one that failed; where more than one did,
	// outside a destroy and its plan, the one of those its cause names,
	// where one alone has the name.
	Ancestor       unit.Path
	Started, Ended time.Time
	// Diagnostic are the lines OpenTofu or Terraform wrote to its stderr
	// for the unit, verbatim (spec 7.3.5).
	Diagnostic []string
	// MockFrom are the dependencies whose mock outputs the unit read (spec
	// 4.3.5).
	MockFrom []unit.Path
	// MockOutside are the folders of the dependencies outside the root
	// whose mock outputs the unit read, which no unit Path can name, as
	// Terragrunt names them.
	MockOutside []string
	// Stale reports whether OpenTofu or Terraform refused the unit's
	// saved plan as stale: the state changed after it was planned.
	Stale bool
}

// reportRow is one row of Terragrunt's report file, schema v4.
type reportRow struct {
	Name    string    `json:"Name"`
	Result  Status    `json:"Result"`
	Reason  *Reason   `json:"Reason"`
	Cause   *string   `json:"Cause"`
	Started time.Time `json:"Started"`
	Ended   time.Time `json:"Ended"`
}

// ErrUnreadableReport is returned, wrapped, for a report in a shape
// terrace doesn't know, naming a unit the run didn't run, or naming one
// twice.
var ErrUnreadableReport error = unexpected("terragrunt's report unreadable")

// ErrUnreported is returned, wrapped, for a report that gives no row for
// a unit of the run.
var ErrUnreported error = unexpected("terragrunt's report gives no row for a unit of the run")

// readReport reads the report of a run of units, started in root, into a
// result each: the report's, in its order, then one StatusNotRun for each
// unit it gives no row, with ErrUnreported. Terragrunt names a unit by its
// path from the folder it ran in, and a unit that is that folder by the
// folder's own name. Which unit an early exit waited on is read apart,
// once the run's own reading of its units is done.
func readReport(data []byte, root string, units []Unit) ([]Result, error) {
	var rows []reportRow
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreadableReport, err)
	}
	results := make([]Result, 0, len(units))
	for _, row := range rows {
		u, err := named(row.Name, root, units)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(results, func(r Result) bool { return r.Unit == u }) {
			return nil, fmt.Errorf("%w: it gives %s twice", ErrUnreadableReport, u)
		}
		results = append(results, row.result(u))
	}
	return notRun(results, units)
}

// result is row's result for u: a success with an ignored error is
// StatusErrorIgnored.
func (row reportRow) result(u unit.Path) Result {
	r := Result{Unit: u, Status: row.Result, Started: row.Started, Ended: row.Ended}
	if row.Reason != nil {
		r.Reason = *row.Reason
	}
	if row.Cause != nil {
		r.Cause = *row.Cause
	}
	if r.Status == StatusSucceeded && r.Reason == ReasonErrorIgnored {
		r.Status = StatusErrorIgnored
	}
	return r
}

// notRun is results with a StatusNotRun for each of units results has
// none for, and ErrUnreported where there's one.
func notRun(results []Result, units []Unit) ([]Result, error) {
	var missing []string
	for _, u := range units {
		if !slices.ContainsFunc(results, func(r Result) bool { return r.Unit == u.Path }) {
			results = append(results, Result{Unit: u.Path, Status: StatusNotRun})
			missing = append(missing, u.Path.String())
		}
	}
	if len(missing) > 0 {
		return results, fmt.Errorf("%w: %s", ErrUnreported, strings.Join(missing, ", "))
	}
	return results, nil
}

// named is the run's unit the report names name. The root's unit is named
// by the root's folder name, which a unit of that path from the root is
// named by too: a name that's both is refused, as no row can say which.
func named(name, root string, units []Unit) (unit.Path, error) {
	rel := name
	if filepath.IsAbs(name) {
		r, err := filepath.Rel(root, name)
		if err != nil {
			return unit.Path{}, fmt.Errorf("%w: unit %q: %w", ErrUnreadableReport, name, err)
		}
		rel = r
	}
	in := func(p unit.Path) bool {
		return slices.ContainsFunc(units, func(u Unit) bool { return u.Path == p })
	}
	var match []unit.Path
	if p, err := unit.ParsePath(filepath.ToSlash(rel)); err == nil && in(p) {
		match = append(match, p)
	}
	if in(unit.Root()) && name == filepath.Base(root) {
		match = append(match, unit.Root())
	}
	switch len(match) {
	case 0:
		return unit.Path{}, fmt.Errorf("%w: it names %q, no unit of the run", ErrUnreadableReport, name)
	case 1:
		return match[0], nil
	}
	return unit.Path{}, fmt.Errorf("%w: it names %q, both the root's unit and %s", ErrUnreadableReport, name, match[0])
}

// order is the order a run takes its units in.
type order struct {
	// down reports whether the run takes a unit's dependents before it,
	// as a destroy and a destroy's plan do, not its dependencies.
	down bool
	// waits are, for each unit, the units of the run it waits on.
	waits map[unit.Path][]unit.Path
}

// ancestors names, for each early exit for an ancestor's error, the
// failed unit it waited on: of the units it waits on, the one that
// failed; where more than one did, in a run that takes dependencies
// first, the one of those its cause names by folder name, where one alone
// has the name. A down run's report names a dependency, which it doesn't
// wait on.
func (o order) ancestors(results []Result) []Result {
	failed := map[unit.Path]bool{}
	for _, r := range results {
		failed[r.Unit] = r.Status == StatusFailed
	}
	for i, r := range results {
		if r.Status != StatusEarlyExit || r.Reason != ReasonAncestorError {
			continue
		}
		match := slices.DeleteFunc(slices.Clone(o.waits[r.Unit]), func(p unit.Path) bool { return !failed[p] })
		if len(match) > 1 && !o.down {
			match = slices.DeleteFunc(match, func(p unit.Path) bool { return p.Base() != r.Cause })
		}
		if len(match) == 1 {
			results[i].Ancestor = match[0]
		}
	}
	return results
}

// waitedOnOnly reports whether those of the units early, an early exit,
// waits on that failed or didn't run themselves are all of gone, and
// there's one.
func (o order) waitedOnOnly(early Result, results []Result, gone []unit.Path) bool {
	stopped := []Status{StatusFailed, StatusUnknown, StatusEarlyExit, StatusCancelled}
	found := false
	for _, r := range results {
		if !slices.Contains(o.waits[early.Unit], r.Unit) || !slices.Contains(stopped, r.Status) {
			continue
		}
		if !slices.Contains(gone, r.Unit) {
			return false
		}
		found = true
	}
	return found
}
