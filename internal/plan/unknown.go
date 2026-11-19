package plan

import (
	"bytes"
	"encoding/json/jsontext"
	"maps"
	"slices"
)

// KnownAfterApply is what a part of a value known only after apply reads
// as, as OpenTofu prints it.
const KnownAfterApply = "(known after apply)"

var knownAfterApplyToken = jsontext.String(KnownAfterApply)

// fillUnknown is a change's after, masked along s, with each part unknown
// marks reads KnownAfterApply: the plan's JSON leaves such a part out of an
// object, or null in an array, which would read as its removal. A part s
// hides reads Masked, known or not, as OpenTofu prints it, so no name
// unknown holds under it comes back.
func fillUnknown(after jsontext.Value, unknown marks, s side) (jsontext.Value, error) {
	if isNull(after) || !anyMarked(unknown) {
		return after, nil
	}
	var b bytes.Buffer
	f := filler{dec: jsontext.NewDecoder(bytes.NewReader(after)), enc: jsontext.NewEncoder(&b)}
	if err := f.value(unknown, s.own, s.other); err != nil {
		return nil, err
	}
	return jsontext.Value(bytes.TrimSpace(b.Bytes())), nil
}

type filler struct {
	dec *jsontext.Decoder
	enc *jsontext.Encoder
}

func (f *filler) value(unknown, own, other marks) error {
	k := f.dec.PeekKind()
	switch {
	case k == 'n' && hidden(own, other) && anyMarked(unknown):
		return f.replace(maskedToken)
	case k == 'n' && unknown == true:
		return f.replace(knownAfterApplyToken)
	case hidden(own, other) || unknown == true || !anyMarked(unknown):
		return f.copyValue()
	case k == '{':
		return f.object(unknown, own, other)
	case k == '[':
		return f.array(unknown, own)
	}
	return f.copyValue()
}

func (f *filler) object(unknown, own, other marks) error {
	if err := f.copyToken(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for f.dec.PeekKind() != '}' {
		key, err := f.dec.ReadToken()
		if err != nil {
			return err
		}
		name := key.String() // a token is valid only until the next read
		seen[name] = true
		if err := f.enc.WriteToken(jsontext.String(name)); err != nil {
			return err
		}
		if err := f.value(child(unknown, name), child(own, name), child(other, name)); err != nil {
			return err
		}
	}
	obj, _ := unknown.(map[string]any)
	for _, name := range slices.Sorted(maps.Keys(obj)) {
		if seen[name] || !anyMarked(obj[name]) {
			continue
		}
		if err := f.enc.WriteToken(jsontext.String(name)); err != nil {
			return err
		}
		if err := f.absent(obj[name], child(own, name), child(other, name)); err != nil {
			return err
		}
	}
	return f.copyToken()
}

func (f *filler) array(unknown, own marks) error {
	if err := f.copyToken(); err != nil {
		return err
	}
	unknownArr, _ := unknown.([]any)
	ownArr, _ := own.([]any)
	for i := 0; f.dec.PeekKind() != ']'; i++ {
		if err := f.value(element(unknownArr, i), element(ownArr, i), nil); err != nil {
			return err
		}
	}
	return f.copyToken()
}

// absent writes a part the after leaves out: Masked where it's hidden, an
// object of the members it holds known only after apply, or
// KnownAfterApply.
func (f *filler) absent(unknown, own, other marks) error {
	if hidden(own, other) {
		return f.enc.WriteToken(maskedToken)
	}
	obj, ok := unknown.(map[string]any)
	if !ok {
		return f.enc.WriteToken(knownAfterApplyToken)
	}
	if err := f.enc.WriteToken(jsontext.BeginObject); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(obj)) {
		if !anyMarked(obj[name]) {
			continue
		}
		if err := f.enc.WriteToken(jsontext.String(name)); err != nil {
			return err
		}
		if err := f.absent(obj[name], child(own, name), child(other, name)); err != nil {
			return err
		}
	}
	return f.enc.WriteToken(jsontext.EndObject)
}

// replace writes token in place of the next value.
func (f *filler) replace(token jsontext.Token) error {
	if err := f.dec.SkipValue(); err != nil {
		return err
	}
	return f.enc.WriteToken(token)
}

func (f *filler) copyValue() error {
	v, err := f.dec.ReadValue()
	if err != nil {
		return err
	}
	return f.enc.WriteValue(v)
}

func (f *filler) copyToken() error {
	tok, err := f.dec.ReadToken()
	if err != nil {
		return err
	}
	return f.enc.WriteToken(tok)
}
