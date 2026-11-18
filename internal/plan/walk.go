package plan

import (
	"bytes"
	"encoding/json/jsontext"
	"io"
	"maps"
	"slices"
)

// walk copies a JSON value token by token along its sensitive marks, in one
// pass however deep it nests, writing a placeholder in place of each part
// the marks hide. A null stays a null: it holds nothing to hide.
//
// A change's side is hidden along its own marks and where the other side's
// mark an attribute, or an object's member, true, as OpenTofu shows a value
// made sensitive, or no longer sensitive, as sensitive both sides. The other
// side's marks aren't followed into an array: OpenTofu pairs a list's
// elements by value, which terrace doesn't rebuild.
type walk struct {
	placeholder func(hidden jsontext.Value) jsontext.Token

	dec *jsontext.Decoder
	enc *jsontext.Encoder
	// elements are how many elements each array holds, by the input
	// offset the decoder stands at just before it.
	elements map[int64]int64
}

// placeholderOf writes token in place of whatever a walk hides.
func placeholderOf(token jsontext.Token) func(jsontext.Value) jsontext.Token {
	return func(jsontext.Value) jsontext.Token { return token }
}

// run walks v along own and other, writing the copy to out. It returns own
// as the copy's marks: true for a part own hides, and for a part only other
// hides, marks of the same kind that mark nothing, so a name of what's
// hidden doesn't show in them.
func (w walk) run(v jsontext.Value, own, other marks, out io.Writer) (marks, error) {
	elements, err := countElements(v)
	if err != nil {
		return nil, err
	}
	w.elements = elements
	w.dec, w.enc = jsontext.NewDecoder(bytes.NewReader(v)), jsontext.NewEncoder(out)
	return w.value(own, other)
}

// countElements reads v once, noting how many elements each array holds.
func countElements(v jsontext.Value) (map[int64]int64, error) {
	dec := jsontext.NewDecoder(bytes.NewReader(v))
	counts := map[int64]int64{}
	var open []int64
	for k := dec.PeekKind(); k != 0; k = dec.PeekKind() {
		at := dec.InputOffset()
		var elements int64
		if k == ']' {
			_, elements = dec.StackIndex(dec.StackDepth())
		}
		if _, err := dec.ReadToken(); err != nil {
			return nil, err
		}
		switch {
		case k == '[':
			open = append(open, at)
		case k == ']' && len(open) > 0:
			counts[open[len(open)-1]] = elements
			open = open[:len(open)-1]
		}
	}
	return counts, nil
}

// fits reports whether mk can be followed into a value of kind k, an array
// of elements where it's one: marks nothing at all, or marks an object's
// members or each of an array's elements.
func fits(k jsontext.Kind, mk marks, elements int64) bool {
	if !anyMarked(mk) {
		return true
	}
	switch mk := mk.(type) {
	case map[string]any:
		return k == '{'
	case []any:
		return k == '[' && int64(len(mk)) == elements
	}
	return false
}

func (w *walk) value(own, other marks) (marks, error) {
	k := w.dec.PeekKind()
	if k == 'n' {
		return own, w.copyToken()
	}
	if !fits(k, own, w.elements[w.dec.InputOffset()]) {
		return true, w.hide()
	}
	if other == true {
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
		var each marks
		if i < len(ownArr) {
			each = ownArr[i]
		}
		mk, err := w.value(each, nil)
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
