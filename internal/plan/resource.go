package plan

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"

	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// ReadResource reads the resource at address, its deposed object where
// deposed names one, in full from masked, a unit's plan JSON as Unit.Masked
// holds it (7.6.3): its change, with every attribute either side of it
// holds, by name, each as Read gives an attribute that changes, its values
// as the copy holds them and sensitive where the copy's marks hide it
// whole. Which attributes change, and why, is the plan's own to say, as
// Read gave it from the plan itself: two sides the copy hides read alike
// here. False where the plan changes no such resource. Its error is an
// *UnreadableError naming path.
func ReadResource(path unit.Path, masked []byte, address, deposed string) (seam.Change, bool, error) {
	c, ok, err := readResourceIn(masked, address, deposed)
	if err != nil {
		return seam.Change{}, false, &UnreadableError{Unit: path, Err: err}
	}
	return c, ok, nil
}

func readResourceIn(masked []byte, address, deposed string) (seam.Change, bool, error) {
	doc := jsontext.Value(slices.Clone(masked))
	if err := doc.Compact(); err != nil {
		return seam.Change{}, false, err
	}
	var p wirePlan
	if err := json.Unmarshal(doc, &p); err != nil {
		return seam.Change{}, false, err
	}
	if err := checkFormat(&p); err != nil {
		return seam.Change{}, false, err
	}
	pm, err := readPlanMarks(&p)
	if err != nil {
		return seam.Change{}, false, err
	}
	i := slices.IndexFunc(p.ResourceChanges, func(rc wireResourceChange) bool {
		return rc.Address == address && rc.Deposed == deposed
	})
	if i < 0 {
		return seam.Change{}, false, nil
	}
	rc := p.ResourceChanges[i]
	kind, ok, err := changeKind(rc)
	if err != nil || !ok {
		return seam.Change{}, false, err
	}
	s, err := readSides(rc.Change, pm.resources[objectKey{rc.Address, rc.Deposed}])
	if err != nil {
		return seam.Change{}, false, err
	}
	c := seam.Change{
		Kind: kind, Address: rc.Address, Deposed: rc.Deposed, Imports: rc.Change.Importing != nil,
		Why: seam.ActionReason(rc.ActionReason),
	}
	if moved(rc) {
		c.From = rc.PreviousAddress
	}
	if c.Attributes, err = s.every(rc.Change.ReplacePaths); err != nil {
		return seam.Change{}, false, err
	}
	return c, true, nil
}

// every is every attribute the change's masked sides hold, by name, each as
// attribute gives it.
func (s sides) every(replacePaths jsontext.Value) ([]seam.Attribute, error) {
	forced, err := forcingReplacement(replacePaths)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, side := range []map[string]jsontext.Value{s.maskedBefore, s.maskedAfter} {
		for name := range side {
			names[name] = true
		}
	}
	out := make([]seam.Attribute, 0, len(names))
	for _, name := range slices.Sorted(maps.Keys(names)) {
		out = append(out, s.attribute(name, child(s.unknown, name), forced))
	}
	return out, nil
}
