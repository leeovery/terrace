package plan

import (
	"encoding/json/jsontext"
	"fmt"
)

// objectKey names a resource's object: its address, and its deposed key
// where it's one.
type objectKey struct{ address, deposed string }

// sideMarks are a change's effective marks, before and after.
type sideMarks [2]marks

const (
	beforeSide = 0
	afterSide  = 1
)

// planMarks are the effective marks of each change a plan holds, by side.
// A plan holds a change's value more than once, and marks each copy apart,
// so each side's marks are those of every copy of its value: what one copy
// marks, the change marks too.
type planMarks struct {
	resources map[objectKey]sideMarks
	outputs   map[string]sideMarks
	// sides are each resource change's sides, which its marks are decided
	// against.
	sides map[objectKey][2]changeSide
}

// changeSide is a side of a change: its value decoded, and its unknown
// marks, the after's alone.
type changeSide struct {
	value   any
	unknown marks
}

// readPlanMarks reads the effective marks of each change p holds, the
// marks of the copies of its values folded in.
func readPlanMarks(p *wirePlan) (planMarks, error) {
	pm := planMarks{
		resources: map[objectKey]sideMarks{}, outputs: map[string]sideMarks{}, sides: map[objectKey][2]changeSide{},
	}
	for _, rc := range p.ResourceChanges {
		key := objectKey{rc.Address, rc.Deposed}
		s, err := readChangeSides(&rc.Change)
		if err != nil {
			return pm, fmt.Errorf("%s: %w", describe(rc), err)
		}
		pm.sides[key], pm.resources[key] = s.sides, s.marks(objectMarks)
	}
	for name, c := range p.OutputChanges {
		if c == nil {
			continue
		}
		s, err := readChangeSides(c)
		if err != nil {
			return pm, fmt.Errorf("output %s: %w", name, err)
		}
		pm.outputs[name] = s.marks(outputMarks)
	}
	for _, c := range copies(p) {
		if err := pm.fold(c); err != nil {
			return pm, err
		}
	}
	return pm, nil
}

// fold folds the marks of the copies c holds into the side of each change
// they duplicate. An output's prior copy may hold either side, but its
// marks are a flag, which hides the output whole: marking one side true
// hides the other too.
func (pm planMarks) fold(c valuesCopy) error {
	var err error
	eachResource(c.values.RootModule, func(r *wireResource) {
		key := objectKey{r.Address, r.DeposedKey}
		mk, ok := pm.resources[key]
		if err != nil || !ok {
			return
		}
		side := pm.sides[key][c.is]
		var copyMarks marks
		if copyMarks, err = r.marks(side.unknown); err != nil {
			return
		}
		mk[c.is] = objectMarks(side.value, union(mk[c.is], copyMarks), side.unknown)
		pm.resources[key] = mk
	})
	if err != nil {
		return err
	}
	for name, o := range c.values.Outputs {
		mk, ok := pm.outputs[name]
		if o == nil || !ok || !o.Sensitive {
			continue
		}
		mk[c.is] = true
		pm.outputs[name] = mk
	}
	return nil
}

// marks are r's effective marks, its unknown marks those of the side of
// its change it is.
func (r *wireResource) marks(unknown marks) (marks, error) {
	v, err := decoded(r.Values)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", r.Address, err)
	}
	mk, err := readMarks(r.SensitiveValues)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", r.Address, err)
	}
	return objectMarks(v, mk, unknown), nil
}

// changeSides are a change's sides, and their marks as read.
type changeSides struct {
	sides [2]changeSide
	raw   [2]marks
}

func readChangeSides(c *wireChange) (changeSides, error) {
	var out changeSides
	unknown, err := readMarks(c.AfterUnknown)
	if err != nil {
		return out, err
	}
	out.sides[afterSide].unknown = unknown
	for i, s := range [2]struct{ value, marks jsontext.Value }{{c.Before, c.BeforeSensitive}, {c.After, c.AfterSensitive}} {
		if out.sides[i].value, err = decoded(s.value); err != nil {
			return out, err
		}
		if out.raw[i], err = readMarks(s.marks); err != nil {
			return out, err
		}
	}
	return out, nil
}

// marks are the sides' effective marks, decided by eff against each side's
// value.
func (s changeSides) marks(eff func(v any, mk, unknown marks) marks) sideMarks {
	var out sideMarks
	for i, side := range s.sides {
		out[i] = eff(side.value, s.raw[i], side.unknown)
	}
	return out
}

// outputMarks are the effective marks of an output's value v, whose
// unknown marks are unknown.
func outputMarks(v any, mk, unknown marks) marks { return effective(v, unknown, mk) }

// valuesCopy is a set of values a plan holds, and the side of each
// resource's change it duplicates: the prior state is the change's before,
// the planned values its after. Its marks can differ from its side's: the
// planned values of a replacement's create, and of a data source read
// during apply, lack the provider schema's marks, which the change's after
// has; a plain create's carry them. An output's prior copy is either side.
type valuesCopy struct {
	values *wireValues
	is     int
}

func copies(p *wirePlan) []valuesCopy {
	var out []valuesCopy
	if p.PlannedValues != nil {
		out = append(out, valuesCopy{p.PlannedValues, afterSide})
	}
	if p.PriorState != nil && p.PriorState.Values != nil {
		out = append(out, valuesCopy{p.PriorState.Values, beforeSide})
	}
	return out
}
