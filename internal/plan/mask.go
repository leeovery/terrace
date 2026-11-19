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

// side is how a value is masked: along its own effective marks, and where
// another copy of it marks it true, the other side of its change.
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
// hide. The copy holds no output's type, which names an object's members,
// as wireOutput has no field for it.
func maskPlan(p *wirePlan, pm planMarks) error {
	mvs, err := markedValues(p, pm)
	if err != nil {
		return err
	}
	byAddress := pathMarks(mvs)
	if err := maskRelevantAttributes(p, byAddress); err != nil {
		return err
	}
	for _, rcs := range [][]wireResourceChange{p.ResourceChanges, p.ResourceDrift} {
		for i := range rcs {
			if err := maskPaths(&rcs[i].Change, byAddress[rcs[i].Address]); err != nil {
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

// pathMarks are the effective marks of every copy of each resource, by its
// address: its changes' sides, its drift's, and its values planned and in
// the prior state, a data source's too.
func pathMarks(mvs []markedValue) map[string][]marks {
	out := map[string][]marks{}
	for _, mv := range mvs {
		if mv.address != "" {
			out[mv.address] = append(out[mv.address], mv.side.own)
		}
	}
	return out
}

// maskPaths masks the change's paths forcing its replacement past a part
// any copy of the resource hides, as a sensitive map's key names one.
func maskPaths(c *wireChange, copies []marks) error {
	if isNull(c.ReplacePaths) {
		return nil
	}
	var paths [][]any
	if err := json.Unmarshal(c.ReplacePaths, &paths); err != nil {
		return fmt.Errorf("replace_paths: %w", err)
	}
	for _, path := range paths {
		hidePast(path, copies)
	}
	var err error
	c.ReplacePaths, err = json.Marshal(paths, json.Deterministic(true))
	return err
}

// relevantAttribute is an attribute of a resource the configuration reads.
type relevantAttribute struct {
	Resource  string `json:"resource"`
	Attribute []any  `json:"attribute"`
}

// maskRelevantAttributes masks the path of each attribute the
// configuration reads past a part any copy of its resource hides.
func maskRelevantAttributes(p *wirePlan, byAddress map[string][]marks) error {
	if isNull(p.RelevantAttributes) {
		return nil
	}
	var attrs []relevantAttribute
	if err := json.Unmarshal(p.RelevantAttributes, &attrs); err != nil {
		return fmt.Errorf("relevant_attributes: %w", err)
	}
	for _, a := range attrs {
		hidePast(a.Attribute, byAddress[a.Resource])
	}
	var err error
	p.RelevantAttributes, err = json.Marshal(attrs, json.Deterministic(true))
	return err
}

// hidePast writes Masked in place of each step of path past the first part
// any of copies, effective marks, hides whole.
func hidePast(path []any, copies []marks) {
	at := copies
	for i, step := range path {
		next := make([]marks, len(at))
		for j, mk := range at {
			if mk == true {
				for k := i; k < len(path); k++ {
					path[k] = Masked
				}
				return
			}
			next[j] = stepInto(mk, step)
		}
		at = next
	}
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
// it in an error, and address the resource it's a copy of, where it's one.
type markedValue struct {
	where     string
	address   string
	value     *jsontext.Value
	side      side
	markField *jsontext.Value
	unknown   *jsontext.Value
}

// markedValues are every value p holds with sensitive marks beside it: each
// change's before and after, each resource's values in the prior state and
// the planned values, and each output there. Every copy of a value is
// hidden where any copy marks it, pm's sides holding every copy's marks: a
// change's sides, the prior state and the planned values as the side each
// duplicates, into arrays too, and a drift where its change marks it.
func markedValues(p *wirePlan, pm planMarks) ([]markedValue, error) {
	var out []markedValue
	for i := range p.ResourceChanges {
		rc := &p.ResourceChanges[i]
		mk := pm.resources[objectKey{rc.Address, rc.Deposed}]
		out = append(out, changeValues(describe(*rc), rc.Address, &rc.Change, mk, nil)...)
	}
	for i := range p.ResourceDrift {
		rc := &p.ResourceDrift[i]
		s, err := readChangeSides(&rc.Change)
		if err != nil {
			return nil, fmt.Errorf("%s's drift: %w", describe(*rc), err)
		}
		put := pm.resources[objectKey{rc.Address, rc.Deposed}][afterSide]
		out = append(out, changeValues(describe(*rc)+"'s drift", rc.Address, &rc.Change, s.marks(objectMarks), put)...)
	}
	for name, c := range p.OutputChanges {
		if c != nil {
			out = append(out, changeValues("output "+name, "", c, pm.outputs[name], nil)...)
		}
	}
	for _, c := range copies(p) {
		values, err := c.marked(pm)
		if err != nil {
			return nil, err
		}
		out = append(out, values...)
	}
	return out, nil
}

// changeValues are a change's before and after, each hidden along its own
// marks, and where the other's or also mark it true.
func changeValues(where, address string, c *wireChange, mk sideMarks, also marks) []markedValue {
	return []markedValue{
		{
			where: where, address: address, value: &c.Before,
			side: side{mk[beforeSide], either(mk[afterSide], also)}, markField: &c.BeforeSensitive,
		},
		{
			where: where, address: address, value: &c.After,
			side:      side{mk[afterSide], either(mk[beforeSide], also)},
			markField: &c.AfterSensitive, unknown: &c.AfterUnknown,
		},
	}
}

// either are marks hiding whatever a or b mark true, by attribute and
// object member: what other marks hide on a side.
func either(a, b marks) marks {
	if hidden(a, b) {
		return true
	}
	ao, aok := a.(map[string]any)
	bo, bok := b.(map[string]any)
	switch {
	case !bok:
		return a
	case !aok:
		return b
	}
	out := make(map[string]any, len(ao)+len(bo))
	for name, sub := range ao {
		out[name] = either(sub, bo[name])
	}
	for name, sub := range bo {
		if _, ok := ao[name]; !ok {
			out[name] = sub
		}
	}
	return out
}

// marked are the resources and outputs c holds. A resource is hidden as
// the side of its change it duplicates, whose marks follow it into arrays
// too, as the same value, and where the change's other side marks it true.
// An output's prior copy may hold either side, so an output is hidden along
// both sides' marks, each where it fits the copy's value.
func (c valuesCopy) marked(pm planMarks) ([]markedValue, error) {
	var out []markedValue
	var err error
	eachResource(c.values.RootModule, func(r *wireResource) {
		if err != nil {
			return
		}
		key := objectKey{r.Address, r.DeposedKey}
		unknown := pm.sides[key][c.is].unknown
		var mk marks
		if mk, err = r.marks(unknown); err != nil {
			return
		}
		change := pm.resources[key]
		var v any
		if v, err = decoded(r.Values); err != nil {
			return
		}
		out = append(out, markedValue{
			where: r.Address, address: r.Address, value: &r.Values, markField: &r.SensitiveValues,
			side: side{objectMarks(v, union(mk, change[c.is]), unknown), change[1-c.is]},
		})
	})
	if err != nil {
		return nil, err
	}
	for name, o := range c.values.Outputs {
		if o == nil {
			continue
		}
		v, err := decoded(o.Value)
		if err != nil {
			return nil, fmt.Errorf("output %s: %w", name, err)
		}
		out = append(out, markedValue{
			where: "output " + name, value: &o.Value,
			side: side{own: effective(v, nil, union(o.Sensitive, fitting(v, pm.outputs[name])))},
		})
	}
	return out, nil
}

// fitting are the marks of those of a change's sides that fit the decoded
// value v, both where neither does.
func fitting(v any, mk sideMarks) marks {
	before, after := fits(v, mk[beforeSide]), fits(v, mk[afterSide])
	switch {
	case before && !after:
		return mk[beforeSide]
	case after && !before:
		return mk[afterSide]
	}
	return union(mk[beforeSide], mk[afterSide])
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
