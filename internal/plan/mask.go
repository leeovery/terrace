package plan

import (
	"bytes"
	"encoding/json/jsontext"
	"io"
)

// Masked is what a sensitive value reads as (7.5.1).
const Masked = "(sensitive)"

var maskedValue = jsontext.Value(`"` + Masked + `"`)

// secret is a scalar a plan marks sensitive: its kind and its text.
type secret struct {
	kind jsontext.Kind
	text string
}

// masker masks a plan's sensitive values. It masks what OpenTofu marks, and
// then every other scalar equal to one it marks, anywhere in a value: a
// provider can copy a sensitive value into an attribute OpenTofu doesn't mark
// (OpenTofu 1.12.1 leaves terraform_data's output unmarked in the prior
// state when its input is sensitive), so the marks alone would let it through.
// A mark whose shape doesn't follow its value's masks the value whole.
type masker struct {
	secrets map[secret]bool
}

// newMasker learns the plan's secrets from every value it marks sensitive.
func newMasker(p *wirePlan) (*masker, error) {
	m := &masker{secrets: map[secret]bool{}}
	for _, pair := range markedValues(p) {
		mk, err := readMarks(pair.marks)
		if err != nil {
			return nil, err
		}
		if err := m.collect(*pair.value, mk); err != nil {
			return nil, err
		}
	}
	for _, out := range outputs(p) {
		if out.Sensitive {
			if err := m.collect(out.Value, true); err != nil {
				return nil, err
			}
		}
	}
	return m, nil
}

// collect learns the secrets in v that mk marks.
func (m *masker) collect(v jsontext.Value, mk marks) error {
	if len(v) == 0 {
		return nil
	}
	w := walk{hidden: m.learn, hides: func(jsontext.Token) bool { return false }}
	return w.run(v, mk, io.Discard)
}

// learn learns every string and number in v as a secret.
func (m *masker) learn(v jsontext.Value) {
	dec := jsontext.NewDecoder(bytes.NewReader(v))
	for dec.PeekKind() != 0 {
		tok, err := dec.ReadToken()
		if err != nil {
			return
		}
		if s, ok := secretOf(tok); ok {
			m.secrets[s] = true
		}
	}
}

// secretOf is tok as a secret, where it's a string or a number that could
// be one: true, false, null and the empty string say nothing alone, and
// masking every one of them would mask the plan.
func secretOf(tok jsontext.Token) (secret, bool) {
	k := tok.Kind()
	if k == '0' || (k == '"' && tok.String() != "") {
		return secret{kind: k, text: tok.String()}, true
	}
	return secret{}, false
}

// isSecret reports whether tok is one of the plan's secrets.
func (m *masker) isSecret(tok jsontext.Token) bool {
	s, ok := secretOf(tok)
	return ok && m.secrets[s]
}

// mask is v with what mk marks, and every secret, masked.
func (m *masker) mask(v jsontext.Value, mk marks) (jsontext.Value, error) {
	if len(v) == 0 {
		return v, nil
	}
	var b bytes.Buffer
	w := walk{hidden: func(jsontext.Value) {}, hides: m.isSecret}
	if err := w.run(v, mk, &b); err != nil {
		return nil, err
	}
	return jsontext.Value(bytes.TrimSpace(b.Bytes())), nil
}

// maskWith masks *v in place with the marks in the raw JSON marks.
func (m *masker) maskWith(v *jsontext.Value, rawMarks jsontext.Value) error {
	mk, err := readMarks(rawMarks)
	if err != nil {
		return err
	}
	masked, err := m.mask(*v, mk)
	if err != nil {
		return err
	}
	*v = masked
	return nil
}

// maskPlan masks every value p holds, in place.
func (m *masker) maskPlan(p *wirePlan) error {
	for _, pair := range markedValues(p) {
		if err := m.maskWith(pair.value, pair.marks); err != nil {
			return err
		}
	}
	for _, out := range outputs(p) {
		var mk marks
		if out.Sensitive {
			mk = true
		}
		masked, err := m.mask(out.Value, mk)
		if err != nil {
			return err
		}
		out.Value = masked
	}
	for _, rcs := range [][]wireResourceChange{p.ResourceChanges, p.ResourceDrift} {
		for i := range rcs {
			if imp := rcs[i].Change.Importing; imp != nil {
				if err := m.maskWith(&imp.ID, nil); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// markedValue is a value in a plan and the raw marks of its sensitive parts.
type markedValue struct {
	value *jsontext.Value
	marks jsontext.Value
}

// markedValues are every value p holds with sensitive marks beside it: each
// change's before and after, and each resource's values in the prior state
// and the planned values.
func markedValues(p *wirePlan) []markedValue {
	var out []markedValue
	addChange := func(c *wireChange) {
		out = append(out,
			markedValue{value: &c.Before, marks: c.BeforeSensitive},
			markedValue{value: &c.After, marks: c.AfterSensitive})
	}
	for _, rcs := range [][]wireResourceChange{p.ResourceChanges, p.ResourceDrift} {
		for i := range rcs {
			addChange(&rcs[i].Change)
		}
	}
	for _, c := range p.OutputChanges {
		if c != nil {
			addChange(c)
		}
	}
	for _, vals := range values(p) {
		eachResource(vals.RootModule, func(r *wireResource) {
			out = append(out, markedValue{value: &r.Values, marks: r.SensitiveValues})
		})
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
