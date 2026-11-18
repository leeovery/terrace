package plan

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
)

// Masked is what a sensitive value reads as (7.5.1).
const Masked = "(sensitive)"

var maskedToken = jsontext.String(Masked)

// side is how a value is masked: along its own marks, and where the other
// side of its change marks it true.
type side struct {
	own, other marks
}

// mask is v with what s hides written as placeholder gives it, and its own
// marks as they read beside the copy.
func mask(v jsontext.Value, s side, placeholder func(jsontext.Value) jsontext.Token) (jsontext.Value, marks, error) {
	if len(v) == 0 {
		return v, s.own, nil
	}
	var b bytes.Buffer
	mk, err := (walk{placeholder: placeholder}).run(v, s.own, s.other, &b)
	if err != nil {
		return nil, nil, err
	}
	return jsontext.Value(bytes.TrimSpace(b.Bytes())), mk, nil
}

// anyUnknown writes a hidden part of what's known after apply as whether
// any of it is.
func anyUnknown(hidden jsontext.Value) jsontext.Token {
	mk, err := readMarks(hidden)
	if err == nil && anyMarked(mk) {
		return jsontext.True
	}
	return jsontext.False
}

// maskPlan masks every value p holds, in place, as OpenTofu's marks hide
// it: the values along their marks, what's known after apply beside them,
// and the marks themselves; and the paths into them, past a part the marks
// hide. Every output's type goes, as it names an object's members.
func maskPlan(p *wirePlan) error {
	mvs, err := markedValues(p)
	if err != nil {
		return err
	}
	if err := maskRelevantAttributes(p); err != nil {
		return err
	}
	for _, rcs := range [][]wireResourceChange{p.ResourceChanges, p.ResourceDrift} {
		for i := range rcs {
			if err := maskPaths(&rcs[i].Change); err != nil {
				return fmt.Errorf("%s: %w", rcs[i].Address, err)
			}
		}
	}
	for _, mv := range mvs {
		if err := mv.mask(); err != nil {
			return fmt.Errorf("%s: %w", mv.where, err)
		}
	}
	return nil
}

func (mv markedValue) mask() error {
	masked, mk, err := mask(*mv.value, mv.side, placeholderOf(maskedToken))
	if err != nil {
		return err
	}
	*mv.value = masked
	if mv.unknown != nil {
		if *mv.unknown, _, err = mask(*mv.unknown, mv.side, anyUnknown); err != nil {
			return err
		}
	}
	if mv.markField == nil || len(*mv.markField) == 0 {
		return nil
	}
	*mv.markField, err = json.Marshal(mk, json.Deterministic(true))
	return err
}

// maskPaths masks the change's paths forcing its replacement past a part
// either side's marks hide, as a sensitive map's key names one.
func maskPaths(c *wireChange) error {
	if isNull(c.ReplacePaths) {
		return nil
	}
	var paths [][]any
	if err := json.Unmarshal(c.ReplacePaths, &paths); err != nil {
		return fmt.Errorf("replace_paths: %w", err)
	}
	before, after, err := changeMarks(c)
	if err != nil {
		return err
	}
	for _, path := range paths {
		hidePast(path, before, after)
	}
	c.ReplacePaths, err = json.Marshal(paths, json.Deterministic(true))
	return err
}

// relevantAttribute is an attribute of a resource the configuration reads.
type relevantAttribute struct {
	Resource  string `json:"resource"`
	Attribute []any  `json:"attribute"`
}

// maskRelevantAttributes masks the path of each attribute the
// configuration reads past a part its resource's change hides.
func maskRelevantAttributes(p *wirePlan) error {
	if isNull(p.RelevantAttributes) {
		return nil
	}
	var attrs []relevantAttribute
	if err := json.Unmarshal(p.RelevantAttributes, &attrs); err != nil {
		return fmt.Errorf("relevant_attributes: %w", err)
	}
	byAddress := map[string][2]marks{}
	for i := range p.ResourceChanges {
		before, after, err := changeMarks(&p.ResourceChanges[i].Change)
		if err != nil {
			return fmt.Errorf("%s: %w", p.ResourceChanges[i].Address, err)
		}
		byAddress[p.ResourceChanges[i].Address] = [2]marks{before, after}
	}
	for _, a := range attrs {
		mk := byAddress[a.Resource]
		hidePast(a.Attribute, mk[0], mk[1])
	}
	var err error
	p.RelevantAttributes, err = json.Marshal(attrs, json.Deterministic(true))
	return err
}

func changeMarks(c *wireChange) (before, after marks, err error) {
	if before, err = readMarks(c.BeforeSensitive); err != nil {
		return nil, nil, err
	}
	if after, err = readMarks(c.AfterSensitive); err != nil {
		return nil, nil, err
	}
	return before, after, nil
}

// hidePast writes Masked in place of each step of path past the first part
// before or after hides whole.
func hidePast(path []any, before, after marks) {
	for i, step := range path {
		if hidesStep(before, step) || hidesStep(after, step) {
			for j := i; j < len(path); j++ {
				path[j] = Masked
			}
			return
		}
		before, after = stepInto(before, step), stepInto(after, step)
	}
}

// hidesStep reports whether mk hides the part it marks whole before step
// can be taken into it: it marks it whole, or can't be followed by step.
func hidesStep(mk marks, step any) bool {
	if !anyMarked(mk) {
		return false
	}
	switch mk.(type) {
	case map[string]any:
		_, ok := step.(string)
		return !ok
	case []any:
		_, ok := step.(float64)
		return !ok
	}
	return true
}

// stepInto is the marks mk holds at step.
func stepInto(mk marks, step any) marks {
	switch step := step.(type) {
	case string:
		return child(mk, step)
	case float64:
		if arr, ok := mk.([]any); ok && step >= 0 && int(step) < len(arr) && float64(int(step)) == step {
			return arr[int(step)]
		}
	}
	return nil
}

// markedValue is a value in a plan, how it's masked, the field of its own
// marks, and the field of its unknown parts, where it has one; where names
// it in an error.
type markedValue struct {
	where     string
	value     *jsontext.Value
	side      side
	markField *jsontext.Value
	unknown   *jsontext.Value
}

// markedValues are every value p holds with sensitive marks beside it: each
// change's before and after, each resource's values in the prior state and
// the planned values, and each output there. A sensitive output's marks
// read true.
func markedValues(p *wirePlan) ([]markedValue, error) {
	var out []markedValue
	addChange := func(where string, c *wireChange) error {
		before, after, err := changeMarks(c)
		if err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		out = append(out,
			markedValue{where: where, value: &c.Before, side: side{before, after}, markField: &c.BeforeSensitive},
			markedValue{
				where: where, value: &c.After, side: side{after, before},
				markField: &c.AfterSensitive, unknown: &c.AfterUnknown,
			})
		return nil
	}
	for _, rcs := range [][]wireResourceChange{p.ResourceChanges, p.ResourceDrift} {
		for i := range rcs {
			if err := addChange(rcs[i].Address, &rcs[i].Change); err != nil {
				return nil, err
			}
		}
	}
	for name, c := range p.OutputChanges {
		if c == nil {
			continue
		}
		if err := addChange("output "+name, c); err != nil {
			return nil, err
		}
	}
	for _, vals := range values(p) {
		var err error
		eachResource(vals.RootModule, func(r *wireResource) {
			mk, e := readMarks(r.SensitiveValues)
			if e != nil && err == nil {
				err = fmt.Errorf("%s: %w", r.Address, e)
			}
			out = append(out, markedValue{
				where: r.Address, value: &r.Values, side: side{own: mk}, markField: &r.SensitiveValues,
			})
		})
		if err != nil {
			return nil, err
		}
		for name, o := range vals.Outputs {
			if o != nil {
				out = append(out, markedValue{where: "output " + name, value: &o.Value, side: side{own: o.Sensitive}})
			}
		}
	}
	return out, nil
}

// values are the planned values and the prior state's values, where p has
// them.
func values(p *wirePlan) []*wireValues {
	var out []*wireValues
	if p.PlannedValues != nil {
		out = append(out, p.PlannedValues)
	}
	if p.PriorState != nil && p.PriorState.Values != nil {
		out = append(out, p.PriorState.Values)
	}
	return out
}

// eachResource calls fn with each resource in mod and the modules under it.
func eachResource(mod *wireModule, fn func(*wireResource)) {
	if mod == nil {
		return
	}
	for i := range mod.Resources {
		fn(&mod.Resources[i])
	}
	for i := range mod.ChildModules {
		eachResource(&mod.ChildModules[i], fn)
	}
}
