package plan

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"slices"

	"github.com/leeovery/terrace/internal/seam"
)

// resource is a resource's change, read, with the facts its flags need
// beside it.
type resource struct {
	change seam.Change
	typ    string
	// drifted is whether OpenTofu found the resource changed outside it, and
	// the change puts back what changed (7.3.7).
	drifted bool
}

// readResources reads the resources p changes, in the plan's order, with
// their attributes masked by m.
func readResources(p *wirePlan, m *masker) ([]resource, error) {
	drift, err := readDrift(p.ResourceDrift)
	if err != nil {
		return nil, err
	}
	var out []resource
	for _, rc := range p.ResourceChanges {
		r, ok, err := readResource(rc, m, drift)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", describe(rc), err)
		}
		if ok {
			out = append(out, r)
		}
	}
	return out, nil
}

// describe names rc's object as OpenTofu does: its address, and its deposed
// key where it has one.
func describe(rc wireResourceChange) string {
	if rc.Deposed != "" {
		return fmt.Sprintf("%s (deposed object %s)", rc.Address, rc.Deposed)
	}
	return rc.Address
}

// changeKind is the kind of change rc makes, and false for none: a data
// source, whatever OpenTofu does with it, as it changes nothing to apply,
// or a no-op that neither imports nor moves. An import or a
// move beside another action reads as that action. A set of actions this
// terrace doesn't know is an error, so a delete is never missed.
func changeKind(rc wireResourceChange) (seam.ChangeKind, bool, error) {
	if rc.Mode == modeData {
		return "", false, nil
	}
	kind, ok, err := actionSet(rc.Change.Actions).resourceKind()
	switch {
	case err != nil || ok:
		return kind, ok, err
	case rc.Change.Importing != nil:
		return seam.ChangeKindImport, true, nil
	case moved(rc):
		return seam.ChangeKindMove, true, nil
	}
	return "", false, nil
}

func moved(rc wireResourceChange) bool {
	return rc.PreviousAddress != "" && rc.PreviousAddress != rc.Address
}

func readResource(rc wireResourceChange, m *masker, drift map[string]driftRecord) (resource, bool, error) {
	kind, ok, err := changeKind(rc)
	if err != nil || !ok {
		return resource{}, false, err
	}
	c := seam.Change{
		Kind: kind, Address: rc.Address, Deposed: rc.Deposed, Imports: rc.Change.Importing != nil,
		Why: seam.ActionReason(rc.ActionReason),
	}
	if moved(rc) {
		c.From = rc.PreviousAddress
	}
	r := resource{typ: rc.Type}
	if kind != seam.ChangeKindForget {
		s, err := readSides(rc.Change, m)
		if err != nil {
			return resource{}, false, err
		}
		if c.Attributes, err = s.attributes(rc.Change.ReplacePaths); err != nil {
			return resource{}, false, err
		}
		if d, ok := drift[rc.Address]; ok && rc.Deposed == "" {
			r.drifted = s.markDrift(c.Attributes, d)
		}
	}
	r.change = c
	return r, true, nil
}

// sides are a change's before and after by attribute: raw, to tell what
// changes, and masked, to show it, the after with what's known only after
// apply filled in. The marks are beside them.
type sides struct {
	before, after             map[string]jsontext.Value
	maskedBefore, maskedAfter map[string]jsontext.Value
	beforeSensitive           marks
	afterSensitive            marks
	unknown                   marks
}

func readSides(c wireChange, m *masker) (sides, error) {
	var s sides
	var err error
	if s.beforeSensitive, err = readMarks(c.BeforeSensitive); err != nil {
		return s, err
	}
	if s.afterSensitive, err = readMarks(c.AfterSensitive); err != nil {
		return s, err
	}
	if s.unknown, err = readMarks(c.AfterUnknown); err != nil {
		return s, err
	}
	if s.before, err = fields(c.Before); err != nil {
		return s, err
	}
	if s.after, err = fields(c.After); err != nil {
		return s, err
	}
	maskedBefore, _, err := m.mask(c.Before, side{s.beforeSensitive, s.afterSensitive, scopeParts}, placeholderOf(maskedToken))
	if err != nil {
		return s, err
	}
	maskedAfter, _, err := m.mask(c.After, side{s.afterSensitive, s.beforeSensitive, scopeParts}, placeholderOf(maskedToken))
	if err != nil {
		return s, err
	}
	if maskedAfter, err = fillUnknown(maskedAfter, s.unknown); err != nil {
		return s, err
	}
	if s.maskedBefore, err = fields(maskedBefore); err != nil {
		return s, err
	}
	s.maskedAfter, err = fields(maskedAfter)
	return s, err
}

// attributes are the attributes the change changes, by name: those whose
// value or marks differ before and after, or that are known only after
// apply, each forcing the replacement where replacePaths starts at it.
func (s sides) attributes(replacePaths jsontext.Value) ([]seam.Attribute, error) {
	forced, err := forcingReplacement(replacePaths)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, side := range []map[string]jsontext.Value{s.before, s.after} {
		for name := range side {
			names[name] = true
		}
	}
	if obj, ok := s.unknown.(map[string]any); ok {
		for name := range obj {
			names[name] = true
		}
	}
	var out []seam.Attribute
	for _, name := range slices.Sorted(maps.Keys(names)) {
		unknown := child(s.unknown, name)
		if !anyMarked(unknown) && equal(s.before[name], s.after[name]) &&
			sameMarks(member(s.beforeSensitive, name), member(s.afterSensitive, name)) {
			continue
		}
		out = append(out, s.attribute(name, unknown, forced))
	}
	return out, nil
}

// attribute is the attribute name, forcing the replacement where forced
// names it. It's sensitive where either side's marks hide it whole, or
// don't fit it, and then has neither value, as OpenTofu shows a value made
// sensitive, or no longer sensitive, as sensitive both sides. It's known
// only after apply where unknown marks it whole, or, sensitive, any of it:
// hidden, a part of it is the whole. A side hidden only as equal to what
// OpenTofu hides elsewhere reads Masked, and the other side still shows.
func (s sides) attribute(name string, unknown marks, forced map[string]bool) seam.Attribute {
	a := seam.Attribute{Name: name}
	before, after := member(s.beforeSensitive, name), member(s.afterSensitive, name)
	a.Sensitive = hidesWhole(s.before[name], before, after) || hidesWhole(s.after[name], after, before)
	a.KnownAfterApply = unknown == true || a.Sensitive && anyMarked(unknown)
	if !a.Sensitive {
		a.Before = s.maskedBefore[name]
		if !a.KnownAfterApply {
			a.After = s.maskedAfter[name]
		}
	}
	if forced[name] {
		a.Why = seam.AttributeWhyForcesReplacement
	}
	return a
}

// member is the marks mk holds for a side's attribute name: all of it where
// mk marks the side whole or can't be followed into its members.
func member(mk marks, name string) marks {
	if obj, ok := mk.(map[string]any); ok {
		return obj[name]
	}
	if !anyMarked(mk) {
		return nil
	}
	return true
}

// hidesWhole reports whether a side's value v is hidden whole: its own
// marks or the other side's mark it, or its own don't fit it.
func hidesWhole(v jsontext.Value, own, other marks) bool {
	if own == true || other == true {
		return true
	}
	if isNull(v) {
		return false
	}
	return !fits(jsonKind(v), own, elementCount(v))
}

// forcingReplacement are the attributes whose paths OpenTofu says force the
// replacement, by the name each path starts at.
func forcingReplacement(raw jsontext.Value) (map[string]bool, error) {
	if isNull(raw) {
		return nil, nil
	}
	var paths [][]any
	if err := json.Unmarshal(raw, &paths); err != nil {
		return nil, fmt.Errorf("replace_paths: %w", err)
	}
	forced := map[string]bool{}
	for _, path := range paths {
		if len(path) > 0 {
			if name, ok := path[0].(string); ok {
				forced[name] = true
			}
		}
	}
	return forced, nil
}

// driftRecord is what OpenTofu found changed outside it in a resource: the
// attributes that changed, and what they hold now.
type driftRecord struct {
	changed map[string]bool
	after   map[string]jsontext.Value
}

// readDrift reads the drift of each resource's current object, by address.
// A deposed object's drift has no change of the resource to put it back.
func readDrift(drift []wireResourceChange) (map[string]driftRecord, error) {
	out := map[string]driftRecord{}
	for _, rc := range drift {
		if rc.Mode == modeData || rc.Deposed != "" {
			continue
		}
		before, err := fields(rc.Change.Before)
		if err != nil {
			return nil, fmt.Errorf("%s's drift: %w", rc.Address, err)
		}
		after, err := fields(rc.Change.After)
		if err != nil {
			return nil, fmt.Errorf("%s's drift: %w", rc.Address, err)
		}
		d := driftRecord{changed: map[string]bool{}, after: after}
		for _, side := range []map[string]jsontext.Value{before, after} {
			for name := range side {
				if !equal(before[name], after[name]) {
					d.changed[name] = true
				}
			}
		}
		if len(d.changed) > 0 {
			out[rc.Address] = d
		}
	}
	return out, nil
}

// markDrift marks each attribute the change puts back from its drift d, and
// reports whether there's any: one that drifted, and that the change sets,
// known, to other than what it drifted to. A change that destroys the
// resource puts nothing back. An attribute that forces the replacement
// keeps that reason.
func (s sides) markDrift(attrs []seam.Attribute, d driftRecord) bool {
	if s.after == nil {
		return false
	}
	found := false
	for i := range attrs {
		name := attrs[i].Name
		if !d.changed[name] || anyMarked(child(s.unknown, name)) || equal(s.after[name], d.after[name]) {
			continue
		}
		found = true
		if attrs[i].Why == "" {
			attrs[i].Why = seam.AttributeWhyDrift
		}
	}
	return found
}
