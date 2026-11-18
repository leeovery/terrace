// Package plan reads a unit's plan JSON, as `tofu show -json` writes it, into
// the facts a run's summary is built from: its changes, their flags, whether
// it changes an output, and a copy of the JSON with every sensitive value
// masked. Everything it says comes from what the JSON holds; it never works
// out OpenTofu's plan for itself.
package plan

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// Unit is what a unit's plan holds.
type Unit struct {
	Path unit.Path
	// Changes are the resources the plan changes, in the plan's order.
	Changes []seam.Change
	// Flags are the flags its changes raise (7.3), most serious first.
	Flags []seam.Flag
	// OutputsChange is whether the plan changes any of the unit's outputs,
	// which makes the units that depend on it wait (4.3.6).
	OutputsChange bool
	// Masked is the plan's JSON for the record, every sensitive value in it
	// reading Masked (7.5.2). It keeps the plan's own form, less the parts
	// whose sensitive values OpenTofu doesn't mark: the variables, the
	// configuration, the checks, an import's generated config, and anything
	// this terrace doesn't know.
	Masked []byte
}

// ErrUnknownFormat is returned, wrapped, for plan JSON whose format version
// isn't one terrace reads: the 1.x OpenTofu writes.
var ErrUnknownFormat = errors.New("not plan JSON of format 1")

// Read reads the plan JSON of the unit at path, as `tofu show -json` writes
// it, telling the resources that hold data by holding.
func Read(path unit.Path, data []byte, holding DataHolding) (Unit, error) {
	u, err := read(path, data, holding)
	if err != nil {
		return Unit{}, fmt.Errorf("read the plan of %s: %w", path, err)
	}
	return u, nil
}

func read(path unit.Path, data []byte, holding DataHolding) (Unit, error) {
	var p wirePlan
	if err := json.Unmarshal(data, &p); err != nil {
		return Unit{}, err
	}
	if !strings.HasPrefix(p.FormatVersion, "1.") {
		return Unit{}, fmt.Errorf("format version %q: %w", p.FormatVersion, ErrUnknownFormat)
	}
	m, err := newMasker(&p)
	if err != nil {
		return Unit{}, err
	}
	resources, err := readResources(&p, m)
	if err != nil {
		return Unit{}, err
	}
	if err := m.maskPlan(&p); err != nil {
		return Unit{}, err
	}
	masked, err := json.Marshal(&p, json.Deterministic(true))
	if err != nil {
		return Unit{}, err
	}
	u := Unit{Path: path, Flags: flagsOf(path, resources, holding), OutputsChange: outputsChange(&p), Masked: masked}
	for _, r := range resources {
		u.Changes = append(u.Changes, r.change)
	}
	return u, nil
}

// outputsChange reports whether any of p's output changes does anything.
func outputsChange(p *wirePlan) bool {
	for _, c := range p.OutputChanges {
		if c != nil && slices.ContainsFunc(c.Actions, func(a string) bool { return a != actionNoOp }) {
			return true
		}
	}
	return false
}

// Deletes reports whether the plan deletes or replaces a resource, which
// raises the approval it needs (5.1.4). A move, a removal from state and a
// clean import don't.
func (u Unit) Deletes() bool {
	return slices.ContainsFunc(u.Changes, func(c seam.Change) bool { return c.Kind.Deletes() })
}

// UnitChanges are the unit's changes, as a summary lists them.
func (u Unit) UnitChanges() seam.UnitChanges {
	return seam.UnitChanges{Unit: u.Path, Changes: u.Changes}
}

// Totals count the plan's changes by kind (7.2.2).
func (u Unit) Totals() seam.Totals { return seam.Count(u.Changes) }

// Deletions are the plan's changes that delete a resource, replacements
// first (7.2.3).
func (u Unit) Deletions() []seam.Deletion {
	return seam.Summary{Units: []seam.UnitChanges{u.UnitChanges()}}.Deletions()
}

// Summarize sums up a round's plans, units in run order (7.2): the units
// with changes and those without, and every flag, most serious first, a
// destroy run's amber destroys folded into one (7.3.6). The rest of the
// summary, its round, times, approval and excluded units, is the caller's.
func Summarize(v config.Verb, units []Unit) seam.Summary {
	var s seam.Summary
	for _, u := range units {
		if len(u.Changes) == 0 {
			s.Unchanged = append(s.Unchanged, u.Path)
			continue
		}
		s.Units = append(s.Units, u.UnitChanges())
		s.Flags = append(s.Flags, u.Flags...)
	}
	sortFlags(s.Flags)
	s.Flags = foldDestroys(v, s.Flags)
	return s.Clone()
}
