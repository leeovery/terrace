// Package plan reads a unit's plan JSON, as `tofu show -json` writes it, into
// the facts a run's summary is built from: its changes, their flags, the
// outputs it changes, and a copy of the JSON with every sensitive value
// masked. Everything it says comes from what the JSON holds; it never works
// out OpenTofu's plan for itself.
package plan

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// Unit is what a unit's plan holds.
type Unit struct {
	Path unit.Path
	// Changes are the resources the plan changes, in the plan's order.
	Changes []seam.Change
	// Outputs are the outputs the plan changes, by name, sorted. An output
	// change makes the units that depend on the unit wait (4.3.6), and is a
	// change to apply in itself, though it raises no approval.
	Outputs []string
	// Flags are the flags its changes raise (7.3), most serious first.
	Flags []seam.Flag
	// Masked is the plan's JSON for the record, every sensitive value in it
	// reading Masked (7.5.2). It keeps the plan's own form, less the parts
	// whose sensitive values OpenTofu doesn't mark: the variables, the
	// configuration, the checks, an import's generated config, and anything
	// this terrace doesn't know.
	Masked []byte
}

// ErrUnknownFormat is returned, wrapped in an *UnreadableError, for plan
// JSON whose format version isn't one terrace reads: the 1.x OpenTofu
// writes.
var ErrUnknownFormat = errors.New("not plan JSON of format 1")

// UnreadableError is a unit's plan JSON terrace can't read: not JSON, not in
// the form OpenTofu writes, or of a format version it doesn't know.
type UnreadableError struct {
	Unit unit.Path
	Err  error
}

func (e *UnreadableError) Error() string {
	return fmt.Sprintf("read the plan of %s: %v", e.Unit, e.Err)
}

func (e *UnreadableError) Unwrap() error { return e.Err }

// Kind is errkind.KindVersion: the tools wrote what this terrace can't read.
func (e *UnreadableError) Kind() errkind.Kind { return errkind.KindVersion }

// ErrErrored is returned, wrapped, for the plan of a plan that failed:
// OpenTofu writes its plan file even then, with the changes it got to, and
// won't apply it, so terrace never reads it as a plan of the whole.
var ErrErrored = errors.New("the plan failed, and holds only some of its changes")

// Read reads the plan JSON of the unit at path, as `tofu show -json` writes
// it, telling the resources that hold data by holding. Its error matches
// ErrErrored for a plan that failed, and is an *UnreadableError for any it
// can't read.
func Read(path unit.Path, data []byte, holding DataHolding) (Unit, error) {
	u, err := read(path, data, holding)
	switch {
	case err == nil:
		return u, nil
	case errors.Is(err, ErrErrored):
		return Unit{}, fmt.Errorf("read the plan of %s: %w", path, err)
	}
	return Unit{}, &UnreadableError{Unit: path, Err: err}
}

func read(path unit.Path, data []byte, holding DataHolding) (Unit, error) {
	doc := jsontext.Value(slices.Clone(data))
	if err := doc.Compact(); err != nil {
		return Unit{}, err
	}
	var p wirePlan
	if err := json.Unmarshal(doc, &p); err != nil {
		return Unit{}, err
	}
	if !strings.HasPrefix(p.FormatVersion, "1.") {
		return Unit{}, fmt.Errorf("format version %q: %w", p.FormatVersion, ErrUnknownFormat)
	}
	if equal(p.Errored, jsontext.Value("true")) {
		return Unit{}, ErrErrored
	}
	outputChanges, err := changedOutputs(&p)
	if err != nil {
		return Unit{}, err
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
	u := Unit{Path: path, Outputs: outputChanges, Flags: flagsOf(path, resources, holding), Masked: masked}
	for _, r := range resources {
		u.Changes = append(u.Changes, r.change)
	}
	return u, nil
}

// changedOutputs are the names of p's outputs that change, sorted. As
// OpenTofu shows it, an output whose value stays the same changes nothing,
// though its sensitivity does.
func changedOutputs(p *wirePlan) ([]string, error) {
	var names []string
	for _, name := range slices.Sorted(maps.Keys(p.OutputChanges)) {
		c := p.OutputChanges[name]
		if c == nil {
			continue
		}
		actions := actionSet(c.Actions)
		if err := actions.checkOutput(); err != nil {
			return nil, fmt.Errorf("output %s: %w", name, err)
		}
		unknown, err := readMarks(c.AfterUnknown)
		if err != nil {
			return nil, fmt.Errorf("output %s: %w", name, err)
		}
		if actions.is(actionUpdate) && !anyMarked(unknown) && equal(c.Before, c.After) {
			continue
		}
		if actions.changes() {
			names = append(names, name)
		}
	}
	return names, nil
}

// HasChanges reports whether the plan changes anything to apply: a resource
// or an output.
func (u Unit) HasChanges() bool { return len(u.Changes) > 0 || len(u.Outputs) > 0 }

// Deletes reports whether the plan deletes or replaces a resource, which
// raises the approval it needs (5.1.4). A move, a removal from state, a
// clean import and an output's change don't.
func (u Unit) Deletes() bool {
	return slices.ContainsFunc(u.Changes, func(c seam.Change) bool { return c.Kind.Deletes() })
}

// UnitChanges are the unit's changes, as a summary lists them.
func (u Unit) UnitChanges() seam.UnitChanges {
	return seam.UnitChanges{Unit: u.Path, Changes: u.Changes, Outputs: u.Outputs}
}

// Totals count the plan's changes by kind (7.2.2).
func (u Unit) Totals() seam.Totals { return seam.Count(u.Changes) }

// Deletions are the plan's changes that delete a resource, replacements
// first (7.2.3).
func (u Unit) Deletions() []seam.Deletion {
	return seam.Summary{Units: []seam.UnitChanges{u.UnitChanges()}}.Deletions()
}

// Summarize sums up a round's plans, units in run order (7.2): the units
// with changes, to resources or to outputs alone, and those with none, and
// every flag, most serious first, a destroy run's amber destroys folded into
// one (7.3.6). The rest of the summary, its round, times, approval and
// excluded units, is the caller's.
func Summarize(v config.Verb, units []Unit) seam.Summary {
	var s seam.Summary
	for _, u := range units {
		if !u.HasChanges() {
			s.Unchanged = append(s.Unchanged, u.Path)
			continue
		}
		s.Units = append(s.Units, u.UnitChanges())
		s.Flags = append(s.Flags, u.Flags...)
	}
	seam.SortFlags(s.Flags)
	s.Flags = foldDestroys(v, s.Flags)
	return s.Clone()
}
