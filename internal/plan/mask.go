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
	values  map[string]bool
	lengths map[int]bool
	strings map[string]bool
}

// learnNothing hides nothing beyond the marks, for learning from them.
type learnNothing struct{}

func (learnNothing) hidesValue(jsontext.Value) bool { return false }
func (learnNothing) hidesString(string) bool        { return false }

// newMasker learns the plan's secrets from every value it marks sensitive.
func newMasker(p *wirePlan) (*masker, error) {
	m := &masker{values: map[string]bool{}, lengths: map[int]bool{}, strings: map[string]bool{}}
	learning := walk{learn: m.learn, hider: learnNothing{}, placeholder: maskedToken}
	for _, mv := range markedValues(p) {
		mk, err := readMarks(mv.marks)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", mv.where, err)
		}
		if len(*mv.value) == 0 {
			continue
		}
		if err := learning.run(*mv.value, mk, io.Discard); err != nil {
			return nil, fmt.Errorf("%s: %w", mv.where, err)
		}
	}
	return m, nil
}

// learn learns a value OpenTofu hides whole.
func (m *masker) learn(v jsontext.Value) {
	if k := jsonKind(v); (k == '{' || k == '[') && len(v) > len("{}") {
		m.values[string(canonical(v))] = true
		m.lengths[len(v)] = true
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

// canonical is v in one form whatever its member order and spacing, or as
// it is where it has none, as a number too large for one.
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

// mask is v with what mk marks hidden, and what's equal to what OpenTofu
// hides elsewhere, each written as placeholder.
func (m *masker) mask(v jsontext.Value, mk marks, placeholder jsontext.Token) (jsontext.Value, error) {
	if len(v) == 0 {
		return v, nil
	}
	var b bytes.Buffer
	if err := (walk{hider: m, placeholder: placeholder}).run(v, mk, &b); err != nil {
		return nil, err
	}
	return jsontext.Value(bytes.TrimSpace(b.Bytes())), nil
}

// maskField masks *v in place along the raw marks, writing placeholder. A
// nil v is a field the value has none of.
func (m *masker) maskField(v *jsontext.Value, rawMarks jsontext.Value, placeholder jsontext.Token) error {
	if v == nil {
		return nil
	}
	mk, err := readMarks(rawMarks)
	if err != nil {
		return err
	}
	masked, err := m.mask(*v, mk, placeholder)
	if err != nil {
		return err
	}
	*v = masked
	return nil
}

// maskMarks masks the marks *field in place: as Read takes them, and an
// object of marks whose member names a secret read as true.
func (m *masker) maskMarks(field *jsontext.Value) error {
	if field == nil || len(*field) == 0 {
		return nil
	}
	mk, err := readMarks(*field)
	if err != nil {
		return err
	}
	if *field, err = json.Marshal(asRead(mk), json.Deterministic(true)); err != nil {
		return err
	}
	return m.maskField(field, nil, jsontext.True)
}

// maskPlan masks every value p holds, in place: the values along their
// marks; the marks themselves, and what's known after apply along the
// sensitive marks, a hidden part of each read as true; and the paths and
// import ids beside them. A sensitive output loses its type, which names an
// object's members.
func (m *masker) maskPlan(p *wirePlan) error {
	for _, mv := range markedValues(p) {
		if err := m.maskField(mv.value, mv.marks, maskedToken); err != nil {
			return fmt.Errorf("%s: %w", mv.where, err)
		}
		if err := m.maskField(mv.unknown, mv.marks, jsontext.True); err != nil {
			return fmt.Errorf("%s: %w", mv.where, err)
		}
	}
	for _, mv := range markedValues(p) {
		if err := m.maskMarks(mv.markField); err != nil {
			return fmt.Errorf("%s: %w", mv.where, err)
		}
	}
	for _, v := range unmarkedValues(p) {
		if err := m.maskField(v, nil, maskedToken); err != nil {
			return err
		}
	}
	for _, out := range outputs(p) {
		if out.Sensitive {
			out.Type = nil
		}
	}
	return nil
}

// markedValue is a value in a plan, the field of its sensitive marks, and
// the field of its unknown parts, where it has one; where names it in an
// error.
type markedValue struct {
	where     string
	value     *jsontext.Value
	marks     jsontext.Value
	markField *jsontext.Value
	unknown   *jsontext.Value
}

// markedValues are every value p holds with sensitive marks beside it: each
// change's before and after, each resource's values in the prior state and
// the planned values, and each output there. A sensitive output's marks
// read true.
func markedValues(p *wirePlan) []markedValue {
	var out []markedValue
	addChange := func(where string, c *wireChange) {
		out = append(out,
			markedValue{where: where, value: &c.Before, marks: c.BeforeSensitive, markField: &c.BeforeSensitive},
			markedValue{where: where, value: &c.After, marks: c.AfterSensitive, markField: &c.AfterSensitive, unknown: &c.AfterUnknown})
	}
	for _, rcs := range [][]wireResourceChange{p.ResourceChanges, p.ResourceDrift} {
		for i := range rcs {
			addChange(rcs[i].Address, &rcs[i].Change)
		}
	}
	for name, c := range p.OutputChanges {
		if c != nil {
			addChange("output "+name, c)
		}
	}
	for _, vals := range values(p) {
		eachResource(vals.RootModule, func(r *wireResource) {
			out = append(out, markedValue{
				where: r.Address, value: &r.Values, marks: r.SensitiveValues, markField: &r.SensitiveValues,
			})
		})
		for name, o := range vals.Outputs {
			if o == nil {
				continue
			}
			var mk jsontext.Value
			if o.Sensitive {
				mk = jsontext.Value("true")
			}
			out = append(out, markedValue{where: "output " + name, value: &o.Value, marks: mk})
		}
	}
	return out
}

// unmarkedValues are the parts of p with no marks beside them that can
// still hold a sensitive value: an import's id, and the attribute paths
// that force a replacement or that the configuration reads.
func unmarkedValues(p *wirePlan) []*jsontext.Value {
	out := []*jsontext.Value{&p.RelevantAttributes}
	for _, rcs := range [][]wireResourceChange{p.ResourceChanges, p.ResourceDrift} {
		for i := range rcs {
			c := &rcs[i].Change
			out = append(out, &c.ReplacePaths)
			if c.Importing != nil {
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

// outputs are the outputs the planned values and the prior state hold.
func outputs(p *wirePlan) []*wireOutput {
	var out []*wireOutput
	for _, vals := range values(p) {
		for _, o := range vals.Outputs {
			if o != nil {
				out = append(out, o)
			}
		}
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
