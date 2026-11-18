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
	change    seam.Change
	typ       string
	importing bool
	// drifted is whether OpenTofu found the resource changed outside it, and
	// the change puts back what changed (7.3.7).
	drifted bool
}

// readResources reads the resources p changes, in the plan's order, with
// their attributes masked by m.
func readResources(p *wirePlan, m *masker) ([]resource, error) {
	drift, err := driftedAttributes(p.ResourceDrift)
	if err != nil {
		return nil, err
	}
	var out []resource
	for _, rc := range p.ResourceChanges {
		kind, ok := changeKind(rc)
		if !ok {
			continue
		}
		r, err := readResource(rc, kind, m)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", rc.Address, err)
		}
		r.drifted = markDrift(r.change.Attributes, drift[rc.Address])
		out = append(out, r)
	}
	return out, nil
}

// changeKind is the kind of change rc makes, and false for none: a data source's
// read, or a no-op that neither imports nor moves. An action this terrace
// doesn't know reads as a change, or as a delete where it deletes, so it's
// never hidden.
func changeKind(rc wireResourceChange) (seam.ChangeKind, bool) {
	if rc.Mode == modeData {
		return "", false
	}
	has := func(a string) bool { return slices.Contains(rc.Change.Actions, a) }
	switch {
	case has(actionDelete) && has(actionCreate):
		return seam.ChangeKindReplace, true
	case has(actionDelete):
		return seam.ChangeKindDestroy, true
	case has(actionForget):
		return seam.ChangeKindForget, true
	case rc.Change.Importing != nil:
		return seam.ChangeKindImport, true
	case has(actionCreate):
		return seam.ChangeKindAdd, true
	case has(actionUpdate):
		return seam.ChangeKindChange, true
	case moved(rc):
		return seam.ChangeKindMove, true
	}
	if slices.ContainsFunc(rc.Change.Actions, func(a string) bool { return a != actionNoOp && a != actionRead }) {
		return seam.ChangeKindChange, true
	}
	return "", false
}

func moved(rc wireResourceChange) bool {
	return rc.PreviousAddress != "" && rc.PreviousAddress != rc.Address
}

func readResource(rc wireResourceChange, kind seam.ChangeKind, m *masker) (resource, error) {
	c := seam.Change{Kind: kind, Address: rc.Address, Why: seam.ActionReason(rc.ActionReason)}
	if moved(rc) {
		c.From = rc.PreviousAddress
	}
	if kind != seam.ChangeKindForget {
		attrs, err := attributes(rc.Change, m)
		if err != nil {
			return resource{}, err
		}
		c.Attributes = attrs
	}
	return resource{change: c, typ: rc.Type, importing: rc.Change.Importing != nil}, nil
}

// sides are a change's before and after, raw and masked, each by attribute,
// with the marks beside them.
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
	if s.maskedBefore, err = maskedFields(m, c.Before, s.beforeSensitive); err != nil {
		return s, err
	}
	if s.maskedAfter, err = maskedFields(m, c.After, s.afterSensitive); err != nil {
		return s, err
	}
	return s, nil
}

// maskedFields are the object v's members by name, masked by m with mk.
func maskedFields(m *masker, v jsontext.Value, mk marks) (map[string]jsontext.Value, error) {
	masked, err := m.mask(v, mk)
	if err != nil {
		return nil, err
	}
	return fields(masked)
}

// attributes are the attributes c changes, by name: those whose value
// differs before and after, or is known only after apply. Their values are
// masked, and a sensitive one has none.
func attributes(c wireChange, m *masker) ([]seam.Attribute, error) {
	s, err := readSides(c, m)
	if err != nil {
		return nil, err
	}
	forced, err := forcingReplacement(c.ReplacePaths)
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
		if !anyMarked(unknown) && equal(s.before[name], s.after[name]) {
			continue
		}
		out = append(out, s.attribute(name, unknown, forced))
	}
	return out, nil
}

// attribute is the attribute name: known only after apply where unknown
// marks it whole, and forcing the replacement where forced names it. It's
// sensitive where either side is masked whole, and then has neither value.
func (s sides) attribute(name string, unknown marks, forced map[string]bool) seam.Attribute {
	a := seam.Attribute{Name: name, KnownAfterApply: unknown == true}
	before, after := s.maskedBefore[name], s.maskedAfter[name]
	a.Sensitive = child(s.beforeSensitive, name) == true || child(s.afterSensitive, name) == true ||
		equal(before, maskedValue) || equal(after, maskedValue)
	if !a.Sensitive {
		a.Before = before
		if !a.KnownAfterApply {
			a.After = after
		}
	}
	if forced[name] {
		a.Why = seam.AttributeWhyForcesReplacement
	}
	return a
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

// driftedAttributes are the attributes OpenTofu found changed outside it,
// by resource address.
func driftedAttributes(drift []wireResourceChange) (map[string]map[string]bool, error) {
	out := map[string]map[string]bool{}
	for _, rc := range drift {
		if rc.Mode == modeData {
			continue
		}
		before, err := fields(rc.Change.Before)
		if err != nil {
			return nil, err
		}
		after, err := fields(rc.Change.After)
		if err != nil {
			return nil, err
		}
		changed := map[string]bool{}
		for _, side := range []map[string]jsontext.Value{before, after} {
			for name := range side {
				if !equal(before[name], after[name]) {
					changed[name] = true
				}
			}
		}
		if len(changed) > 0 {
			out[rc.Address] = changed
		}
	}
	return out, nil
}

// markDrift marks each attribute the change puts back from its drift, and
// reports whether there's any: a drifted attribute the change leaves alone
// isn't put back. An attribute that forces the replacement keeps that reason.
func markDrift(attrs []seam.Attribute, drifted map[string]bool) bool {
	found := false
	for i := range attrs {
		if !drifted[attrs[i].Name] {
			continue
		}
		found = true
		if attrs[i].Why == "" {
			attrs[i].Why = seam.AttributeWhyDrift
		}
	}
	return found
}
