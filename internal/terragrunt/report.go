package terragrunt

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/leeovery/terrace/internal/unit"
)

// Status is how a unit's run ended, in the words of Terragrunt's report. A
// status Terragrunt adds is kept as written.
type Status string

// The statuses of Terragrunt 1.1.6's report.
const (
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
	// StatusEarlyExit is a unit that didn't run, since a unit it needs
	// failed.
	StatusEarlyExit Status = "early exit"
	StatusExcluded  Status = "excluded"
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
	// unit, the folder name of the failed unit for an early exit.
	Cause string
	// Ancestor is, for an early exit, the failed unit it needed, where the
	// run's dependencies name one.
	Ancestor       unit.Path
	Started, Ended time.Time
	// Diagnostic are the lines OpenTofu or Terraform wrote to its stderr
	// for the unit, verbatim (spec 7.3.5).
	Diagnostic []string
	// MockFrom are the dependencies whose mock outputs the unit read (spec
	// 4.3.5).
	MockFrom []unit.Path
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
// terrace doesn't know, or naming a unit the run didn't run.
var ErrUnreadableReport = errors.New("terragrunt's report unreadable")

// readReport reads the report of a run of units, started in root, into a
// result each, in the report's order. Terragrunt names a unit by its path
// from the folder it ran in, and a unit that is that folder by the
// folder's own name.
func readReport(data []byte, root string, units []Unit) ([]Result, error) {
	var rows []reportRow
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreadableReport, err)
	}
	results := make([]Result, len(rows))
	for i, row := range rows {
		u, err := named(row.Name, root, units)
		if err != nil {
			return nil, err
		}
		results[i] = Result{Unit: u, Status: row.Result, Started: row.Started, Ended: row.Ended}
		if row.Reason != nil {
			results[i].Reason = *row.Reason
		}
		if row.Cause != nil {
			results[i].Cause = *row.Cause
		}
	}
	for i, r := range results {
		if r.Reason == ReasonAncestorError {
			results[i].Ancestor = ancestor(r, results, units)
		}
	}
	return results, nil
}

// named is the run's unit the report names name.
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
	if p, err := unit.ParsePath(filepath.ToSlash(rel)); err == nil && in(p) {
		return p, nil
	}
	if in(unit.Root()) && name == filepath.Base(root) {
		return unit.Root(), nil
	}
	return unit.Path{}, fmt.Errorf("%w: it names %q, no unit of the run", ErrUnreadableReport, name)
}

// ancestor is the failed unit r needed: of the units r depends on,
// directly or through others, the one that failed whose folder name is r's
// cause, which is all the report names it by. It's the zero Path where
// none, or more than one, is.
func ancestor(r Result, results []Result, units []Unit) unit.Path {
	failed := map[unit.Path]bool{}
	for _, res := range results {
		if res.Status == StatusFailed {
			failed[res.Unit] = true
		}
	}
	var match []unit.Path
	for _, dep := range dependsOn(r.Unit, units) {
		if failed[dep] && dep.Base() == r.Cause {
			match = append(match, dep)
		}
	}
	if len(match) != 1 {
		return unit.Path{}
	}
	return match[0]
}

// dependsOn are the units u depends on, directly or through others.
func dependsOn(u unit.Path, units []Unit) []unit.Path {
	deps := map[unit.Path][]unit.Path{}
	for _, x := range units {
		deps[x.Path] = x.Dependencies
	}
	var out []unit.Path
	next := slices.Clone(deps[u])
	for len(next) > 0 {
		d := next[0]
		next = next[1:]
		if slices.Contains(out, d) {
			continue
		}
		out = append(out, d)
		next = append(next, deps[d]...)
	}
	return out
}
