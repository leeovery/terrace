package plan

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"unicode/utf8"
)

// Masked is what a sensitive value reads as (7.5.1).
const Masked = "(sensitive)"

// minSecret is the fewest characters a string OpenTofu hides must have for
// terrace to hide it wherever else it appears: a shorter one, as a number,
// a boolean or a null, would hide unrelated values across the plan.
const minSecret = 6

var maskedToken = jsontext.String(Masked)

// masker masks a plan's sensitive values. It hides what OpenTofu marks, and
// what's equal to it elsewhere, as a provider can copy a sensitive value
// into an attribute OpenTofu doesn't mark: OpenTofu 1.12.1 leaves
// terraform_data's output unmarked in the prior state when its input is
// sensitive. So it learns each object or array OpenTofu hides whole, and
// each string of minSecret characters or more it hides, and hides the same
// anywhere else, with any object a member of which is named by such a
// string. It never hides a member name alone: names repeat across resources,
// and an object can't hold one name twice.
type masker struct {
	values map[string]bool
	// lengths are the learned values' lengths, as written and in canonical
	// form, so most values are told apart without being made canonical.
	lengths map[int]bool
	strings map[string]bool
}

// learnNothing hides nothing beyond the marks, for learning from them.
type learnNothing struct{}

func (learnNothing) hidesValue(jsontext.Value) bool { return false }
func (learnNothing) hidesString(string) bool        { return false }

// newMasker learns the plan's secrets from every value it marks sensitive,
// along that value's own marks.
func newMasker(mvs []markedValue) (*masker, error) {
	m := &masker{values: map[string]bool{}, lengths: map[int]bool{}, strings: map[string]bool{}}
	learning := walk{learn: m.learn, hider: learnNothing{}, placeholder: placeholderOf(maskedToken)}
	for _, mv := range mvs {
		if len(*mv.value) == 0 {
			continue
		}
		if _, err := learning.run(*mv.value, mv.side.own, nil, io.Discard); err != nil {
			return nil, fmt.Errorf("%s: %w", mv.where, err)
		}
	}
	return m, nil
}

// learn learns a value OpenTofu hides whole.
func (m *masker) learn(v jsontext.Value) {
	if k := jsonKind(v); (k == '{' || k == '[') && len(v) > len("{}") {
		c := canonical(v)
		m.values[string(c)] = true
		m.lengths[len(v)], m.lengths[len(c)] = true, true
	}
	dec := jsontext.NewDecoder(bytes.NewReader(v))
	for k := dec.PeekKind(); k != 0; k = dec.PeekKind() {
		name := isName(dec)
		tok, err := dec.ReadToken()
		if err != nil {
			return
		}
		if s := tok.String(); k == '"' && !name && utf8.RuneCountInString(s) >= minSecret {
			m.strings[s] = true
		}
	}
}

// canonical is v in one form whatever its member order, spacing and
// escaping, or as it is where it has none, as a number too large for one.
func canonical(v jsontext.Value) []byte {
	c := v.Clone()
	if err := c.Canonicalize(); err != nil {
		return v
	}
	return c
}

func (m *masker) hidesValue(raw jsontext.Value) bool {
	return m.lengths[len(raw)] && m.values[string(canonical(raw))]
}

func (m *masker) hidesString(s string) bool { return m.strings[s] }

// side is how a value is masked: along its own marks, and wherever the
// other side of its change marks it true, with what equality may hide.
type side struct {
	own, other marks
	scope      scope
}

// mask is v with what s hides, and what's equal to what OpenTofu hides
// elsewhere, each written as placeholder gives it, and its own marks as
// they read beside the copy.
func (m *masker) mask(v jsontext.Value, s side, placeholder func(jsontext.Value) jsontext.Token) (jsontext.Value, marks, error) {
	if len(v) == 0 {
		return v, s.own, nil
	}
	var b bytes.Buffer
	mk, err := (walk{hider: m, placeholder: placeholder, scope: s.scope}).run(v, s.own, s.other, &b)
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

// withoutSecretNames is mk as asRead takes it, each object a member of
// which is named by a secret read as whether it marks anything. Under
// scopeParts, the names at the top are a resource's attributes.
func (m *masker) withoutSecretNames(mk marks, s scope) marks {
	switch mk := mk.(type) {
	case map[string]any:
		out := make(map[string]any, len(mk))
		for name, sub := range mk {
			if s == scopeWhole && m.hidesString(name) {
				return anyMarked(mk)
			}
			out[name] = m.withoutSecretNames(sub, scopeWhole)
		}
		return out
	case []any:
		out := make([]any, len(mk))
		for i, sub := range mk {
			out[i] = m.withoutSecretNames(sub, scopeWhole)
		}
		return out
	}
	return asRead(mk)
}

// maskPlan masks every value p holds, in place: the values along their
// marks, what's known after apply beside them, and the marks themselves;
// the paths and import ids beside them; and every output's type, which
// names an object's members.
func (m *masker) maskPlan(p *wirePlan, mvs []markedValue) error {
	for _, rcs := range [][]wireResourceChange{p.ResourceChanges, p.ResourceDrift} {
		for i := range rcs {
			if err := m.maskPaths(&rcs[i].Change); err != nil {
				return fmt.Errorf("%s: %w", rcs[i].Address, err)
			}
		}
	}
	for _, mv := range mvs {
		if err := m.maskValue(mv); err != nil {
			return fmt.Errorf("%s: %w", mv.where, err)
		}
	}
	for _, v := range unmarkedValues(p) {
		masked, _, err := m.mask(*v, side{}, placeholderOf(maskedToken))
		if err != nil {
			return err
		}
		*v = masked
	}
	return nil
}

func (m *masker) maskValue(mv markedValue) error {
	masked, mk, err := m.mask(*mv.value, mv.side, placeholderOf(maskedToken))
	if err != nil {
		return err
	}
	*mv.value = masked
	if mv.unknown != nil {
		if *mv.unknown, _, err = m.mask(*mv.unknown, mv.side, anyUnknown); err != nil {
			return err
		}
	}
	if mv.markField == nil || len(*mv.markField) == 0 {
		return nil
	}
	*mv.markField, err = json.Marshal(m.withoutSecretNames(mk, mv.side.scope), json.Deterministic(true))
	return err
}

// maskPaths masks the change's paths forcing its replacement: each step
// past a part either side's marks hide, as a sensitive map's key names
// one, and each step equal to a secret.
func (m *masker) maskPaths(c *wireChange) error {
	if isNull(c.ReplacePaths) {
		return nil
	}
	var paths [][]any
	if err := json.Unmarshal(c.ReplacePaths, &paths); err != nil {
		return fmt.Errorf("replace_paths: %w", err)
	}
	before, err := readMarks(c.BeforeSensitive)
	if err != nil {
		return err
	}
	after, err := readMarks(c.AfterSensitive)
	if err != nil {
		return err
	}
	for _, path := range paths {
		hidePast(path, before, after)
	}
	raw, err := json.Marshal(paths, json.Deterministic(true))
	if err != nil {
		return err
	}
	c.ReplacePaths, _, err = m.mask(raw, side{}, placeholderOf(maskedToken))
	return err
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
	addChange := func(where string, c *wireChange, s scope) error {
		before, err := readMarks(c.BeforeSensitive)
		if err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		after, err := readMarks(c.AfterSensitive)
		if err != nil {
			return fmt.Errorf("%s: %w", where, err)
		}
		out = append(out,
			markedValue{where: where, value: &c.Before, side: side{before, after, s}, markField: &c.BeforeSensitive},
			markedValue{
				where: where, value: &c.After, side: side{after, before, s},
				markField: &c.AfterSensitive, unknown: &c.AfterUnknown,
			})
		return nil
	}
	for _, rcs := range [][]wireResourceChange{p.ResourceChanges, p.ResourceDrift} {
		for i := range rcs {
			if err := addChange(rcs[i].Address, &rcs[i].Change, scopeParts); err != nil {
				return nil, err
			}
		}
	}
	for name, c := range p.OutputChanges {
		if c == nil {
			continue
		}
		if err := addChange("output "+name, c, scopeWhole); err != nil {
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
				where: r.Address, value: &r.Values, side: side{own: mk, scope: scopeParts}, markField: &r.SensitiveValues,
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

// unmarkedValues are the parts of p with no marks beside them that can
// still hold a sensitive value: an import's id, and the attribute paths the
// configuration reads.
func unmarkedValues(p *wirePlan) []*jsontext.Value {
	out := []*jsontext.Value{&p.RelevantAttributes}
	for _, rcs := range [][]wireResourceChange{p.ResourceChanges, p.ResourceDrift} {
		for i := range rcs {
			if c := &rcs[i].Change; c.Importing != nil {
				out = append(out, &c.Importing.ID)
			}
		}
	}
	return out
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
