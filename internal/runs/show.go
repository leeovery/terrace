package runs

import (
	"errors"
	"fmt"
	"slices"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// UnitPlan is a unit's part in the latest round that planned it (7.6.2):
// its changes, each with the attributes that change, the outputs that
// change, and the round's flags on it. Round is 0 where no round has
// planned it yet.
type UnitPlan struct {
	Unit    seam.Unit
	Round   int
	Changes []seam.Change
	Outputs []string
	Flags   []seam.Flag
}

// Resource is one resource in full, in the latest round that planned its
// unit (7.6.3): its change with every attribute, and the round's flags on
// it.
type Resource struct {
	Unit   seam.Unit
	Round  int
	Change seam.Change
	Flags  []seam.Flag
}

// NoSuchError is an argument to show that names neither a unit of the run
// nor a resource any of its units' plans change.
type NoSuchError struct {
	Code seam.Code
	// Unit is the unit the address was looked for in, the zero Path where
	// it was looked for in every unit.
	Unit    unit.Path
	Address string
}

func (e *NoSuchError) Error() string {
	if e.Unit.IsZero() {
		return fmt.Sprintf("run %s has no unit or planned change %q", e.Code, e.Address)
	}
	return fmt.Sprintf("run %s plans no change to %q in %s", e.Code, e.Address, e.Unit)
}

// Kind is errkind.KindUsage.
func (e *NoSuchError) Kind() errkind.Kind { return errkind.KindUsage }

// AmbiguousError is an address more than one of the run's units changes,
// which show refuses, naming the units (7.6.7).
type AmbiguousError struct {
	Code    seam.Code
	Address string
	Units   []Named
}

// Named is a unit, and Arg, what names it to FindUnit: its name, or its
// path where the name finds another unit.
type Named struct {
	seam.Unit
	Arg string
}

func (e *AmbiguousError) Error() string {
	return fmt.Sprintf("run %s changes %q in %d units", e.Code, e.Address, len(e.Units))
}

// Kind is errkind.KindUsage.
func (e *AmbiguousError) Kind() errkind.Kind { return errkind.KindUsage }

// FindUnit is the unit of the run in st that arg names, by its path, as is
// or written from "./", or by the name views show it by, and false where
// none has it (7.6.7). A path comes first: where one unit's name is
// another's path, arg names the unit at that path.
func FindUnit(st record.RunState, arg string) (seam.Unit, bool) {
	path := seam.ArgPath(arg)
	i := slices.IndexFunc(st.Units, func(u seam.Unit) bool { return u.Path.String() == path })
	if i < 0 {
		i = slices.IndexFunc(st.Units, func(u seam.Unit) bool { return u.Name == arg })
	}
	if i < 0 {
		return seam.Unit{}, false
	}
	return st.Units[i], true
}

// named is u with what names it to FindUnit in st as a command's
// argument: its name, but for one that names another unit or reads as a
// flag, its path.
func named(st record.RunState, u seam.Unit) Named {
	if found, _ := FindUnit(st, u.Name); found.Path == u.Path && seam.PathArg(u.Name) == u.Name {
		return Named{Unit: u, Arg: u.Name}
	}
	return Named{Unit: u, Arg: seam.PathArg(u.Path.String())}
}

// PlanOf is u's part in the latest round of run that planned it.
func PlanOf(run *record.Run, u seam.Unit) (UnitPlan, error) {
	summaries, err := summariesOf(run)
	if err != nil {
		return UnitPlan{}, err
	}
	return latest(summaries, u), nil
}

// FindResource is the resource at address in the latest plans of run's
// units, as LocateResource finds it, read in full: the attributes that
// change as the record's facts hold them, the rest as the unit's kept plan
// JSON does, its sensitive values masked when it was kept (7.5.2).
func FindResource(run *record.Run, st record.RunState, in unit.Path, address string) (Resource, error) {
	entries, err := run.Entries()
	if err != nil {
		return Resource{}, err
	}
	r, err := LocateResource(entries, st, in, address)
	if err != nil {
		return Resource{}, err
	}
	return inFull(run, r)
}

// LocateResource is the resource at address in the latest plans, as the
// record's entries hold them, of the units of the run in st, in the unit in
// alone where in isn't the zero Path: its change as the record's facts
// hold it, with the attributes that change. Its current object is taken
// over a deposed one at the same address. An address no plan changes is a
// *NoSuchError, and one more than one unit changes an *AmbiguousError.
func LocateResource(entries []seam.Entry, st record.RunState, in unit.Path, address string) (Resource, error) {
	summaries := summariesIn(entries)
	var found []Resource
	for _, u := range st.Units {
		if !in.IsZero() && u.Path != in {
			continue
		}
		p := latest(summaries, u)
		if c, ok := changeAt(p.Changes, address); ok {
			found = append(found, Resource{Unit: u, Round: p.Round, Change: c, Flags: p.FlagsOn(c)})
		}
	}
	switch len(found) {
	case 0:
		return Resource{}, &NoSuchError{Code: st.Code, Unit: in, Address: address}
	case 1:
		return found[0], nil
	}
	units := make([]Named, len(found))
	for i, r := range found {
		units[i] = named(st, r.Unit)
	}
	return Resource{}, &AmbiguousError{Code: st.Code, Address: address, Units: units}
}

// inFull is r with every attribute its unit's kept plan JSON holds, those
// that change as the record's facts hold them. Where the plan JSON isn't
// kept, it's r as the facts hold it: the attributes that change.
func inFull(run *record.Run, r Resource) (Resource, error) {
	masked, err := run.PlanJSON(r.Round, r.Unit.Path)
	if errors.Is(err, record.ErrNotKept) {
		return r, nil
	}
	if err != nil {
		return Resource{}, err
	}
	full, ok, err := plan.ReadResource(r.Unit.Path, masked, r.Change.Address, r.Change.Deposed)
	if err != nil || !ok {
		return r, err
	}
	for i, a := range full.Attributes {
		if j := slices.IndexFunc(r.Change.Attributes, func(c seam.Attribute) bool { return c.Name == a.Name }); j >= 0 {
			full.Attributes[i] = r.Change.Attributes[j]
		}
	}
	r.Change.Attributes = full.Attributes
	return r, nil
}

// summariesOf are the run's round summaries, newest first.
func summariesOf(run *record.Run) ([]seam.Summary, error) {
	entries, err := run.Entries()
	if err != nil {
		return nil, err
	}
	return summariesIn(entries), nil
}

// summariesIn are the round summaries among entries, newest first.
func summariesIn(entries []seam.Entry) []seam.Summary {
	var out []seam.Summary
	for _, e := range slices.Backward(entries) {
		if s, ok := e.Event.(seam.Summary); ok {
			out = append(out, s)
		}
	}
	return out
}

// latest is u's part in the newest of summaries that planned it.
func latest(summaries []seam.Summary, u seam.Unit) UnitPlan {
	for _, s := range summaries {
		if i := slices.IndexFunc(s.Units, func(c seam.UnitChanges) bool { return c.Unit == u.Path }); i >= 0 {
			return UnitPlan{
				Unit: u, Round: s.Round, Changes: s.Units[i].Changes, Outputs: s.Units[i].Outputs,
				Flags: unitFlags(s.Flags, u.Path),
			}
		}
		if slices.Contains(s.Unchanged, u.Path) {
			return UnitPlan{Unit: u, Round: s.Round, Flags: unitFlags(s.Flags, u.Path)}
		}
	}
	return UnitPlan{Unit: u}
}

// changeAt is the change to the resource at address: its current object's,
// else a deposed one's.
func changeAt(changes []seam.Change, address string) (seam.Change, bool) {
	var deposed *seam.Change
	for i, c := range changes {
		switch {
		case c.Address != address:
		case c.Deposed == "":
			return c, true
		case deposed == nil:
			deposed = &changes[i]
		}
	}
	if deposed == nil {
		return seam.Change{}, false
	}
	return *deposed, true
}

// unitFlags are those of flags on unit u.
func unitFlags(flags []seam.Flag, u unit.Path) []seam.Flag {
	return filterFlags(flags, func(f seam.Flag) bool { return f.Unit == u })
}

// FlagsOn are the unit's flags on the resource c changes.
func (p UnitPlan) FlagsOn(c seam.Change) []seam.Flag {
	return filterFlags(p.Flags, func(f seam.Flag) bool { return f.Address == c.Address && f.Deposed == c.Deposed })
}

// OwnFlags are the unit's flags on the unit itself, not on one of its
// resources.
func (p UnitPlan) OwnFlags() []seam.Flag {
	return filterFlags(p.Flags, func(f seam.Flag) bool { return f.Address == "" })
}

func filterFlags(flags []seam.Flag, keep func(seam.Flag) bool) []seam.Flag {
	var out []seam.Flag
	for _, f := range flags {
		if keep(f) {
			out = append(out, f)
		}
	}
	return out
}
