package plan

import (
	"bytes"
	"encoding/json/jsontext"
	"io"
	"maps"
	"slices"
)

// walk copies a JSON value token by token along effective marks, in one
// pass however deep it nests, writing a placeholder in place of each part
// they hide. A null stays a null: it holds nothing to hide.
//
// A side of a change is hidden along its own marks and where the other
// side's mark an attribute, or an object's member, true, as OpenTofu shows a
// value made sensitive, or no longer sensitive, as sensitive both sides. The
// other side's marks aren't followed into an array: OpenTofu pairs a list's
// elements by value, which terrace doesn't rebuild.
type walk struct {
	placeholder func(hidden jsontext.Value) jsontext.Token

	dec *jsontext.Decoder
	enc *jsontext.Encoder
}

// placeholderOf writes token in place of whatever a walk hides.
func placeholderOf(token jsontext.Token) func(jsontext.Value) jsontext.Token {
	return func(jsontext.Value) jsontext.Token { return token }
}

// run walks v along the effective marks own and other, writing the copy to
// out. It returns own as the copy's marks: for a part only other hides,
// marks of their kind that mark nothing, so a name of what's hidden doesn't
// show in them.
func (w walk) run(v jsontext.Value, own, other marks, out io.Writer) (marks, error) {
	w.dec, w.enc = jsontext.NewDecoder(bytes.NewReader(v)), jsontext.NewEncoder(out)
	return w.value(own, other)
}

func (w *walk) value(own, other marks) (marks, error) {
	k := w.dec.PeekKind()
	if k == 'n' {
		return own, w.copyToken()
	}
	if hidden(own, other) {
		if own == true {
			return own, w.hide()
		}
		return markingNothing(own), w.hide()
	}
	if k == '{' {
		return w.object(own, other)
	}
	if k == '[' {
		return w.array(own)
	}
	return own, w.copyToken()
}

// markingNothing is marks of mk's kind that mark nothing.
func markingNothing(mk marks) marks {
	switch mk.(type) {
	case map[string]any:
		return map[string]any{}
	case []any:
		return []any{}
	}
	return mk
}

func (w *walk) object(own, other marks) (marks, error) {
	ownObj, isObj := own.(map[string]any)
	otherObj, _ := other.(map[string]any)
	out := maps.Clone(ownObj)
	if err := w.copyToken(); err != nil {
		return nil, err
	}
	for w.dec.PeekKind() != '}' {
		key, err := w.dec.ReadToken()
		if err != nil {
			return nil, err
		}
		name := key.String() // a token is valid only until the next read
		if err := w.enc.WriteToken(jsontext.String(name)); err != nil {
			return nil, err
		}
		mk, err := w.value(ownObj[name], otherObj[name])
		if err != nil {
			return nil, err
		}
		if _, ok := ownObj[name]; ok {
			out[name] = mk
		}
	}
	if !isObj {
		return own, w.copyToken()
	}
	return out, w.copyToken()
}

func (w *walk) array(own marks) (marks, error) {
	ownArr, isArr := own.([]any)
	out := slices.Clone(ownArr)
	if err := w.copyToken(); err != nil {
		return nil, err
	}
	for i := 0; w.dec.PeekKind() != ']'; i++ {
		mk, err := w.value(element(ownArr, i), nil)
		if err != nil {
			return nil, err
		}
		if i < len(out) {
			out[i] = mk
		}
	}
	if !isArr {
		return own, w.copyToken()
	}
	return out, w.copyToken()
}

// element is the marks arr holds for its element i, none past its end.
func element(arr []any, i int) marks {
	if i < len(arr) {
		return arr[i]
	}
	return nil
}

// hide writes the placeholder in place of the next value.
func (w *walk) hide() error {
	v, err := w.dec.ReadValue()
	if err != nil {
		return err
	}
	return w.enc.WriteToken(w.placeholder(v))
}

func (w *walk) copyToken() error {
	tok, err := w.dec.ReadToken()
	if err != nil {
		return err
	}
	return w.enc.WriteToken(tok)
}
