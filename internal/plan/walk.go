package plan

import (
	"bytes"
	"encoding/json/jsontext"
	"io"
)

// walk copies a JSON value token by token along its sensitive marks, in one
// pass however deep it nests. A part the marks hide whole, or whose marks
// don't follow its shape, it hands to hidden and writes as Masked; any other
// string or number it writes as Masked where hides says so. A null stays a
// null: it holds nothing to hide.
type walk struct {
	hidden func(jsontext.Value)
	hides  func(jsontext.Token) bool

	dec *jsontext.Decoder
	enc *jsontext.Encoder
	// lengths are the value's arrays' lengths by where each starts, read
	// first, so an array's marks are checked against it before it's copied.
	lengths map[int64]int64
}

// run walks v along mk, writing the copy to out.
func (w walk) run(v jsontext.Value, mk marks, out io.Writer) error {
	lengths, err := arrayLengths(v)
	if err != nil {
		return err
	}
	w.dec, w.enc, w.lengths = jsontext.NewDecoder(bytes.NewReader(v)), jsontext.NewEncoder(out), lengths
	return w.value(mk)
}

// arrayLengths are the lengths of the arrays in v, by the input offset the
// decoder stands at just before each array begins.
func arrayLengths(v jsontext.Value) (map[int64]int64, error) {
	dec := jsontext.NewDecoder(bytes.NewReader(v))
	lengths := map[int64]int64{}
	var open []int64
	for k := dec.PeekKind(); k != 0; k = dec.PeekKind() {
		at := dec.InputOffset()
		if k == ']' && len(open) > 0 {
			_, n := dec.StackIndex(dec.StackDepth())
			lengths[open[len(open)-1]] = n
			open = open[:len(open)-1]
		}
		if _, err := dec.ReadToken(); err != nil {
			return nil, err
		}
		if k == '[' {
			open = append(open, at)
		}
	}
	return lengths, nil
}

func (w *walk) value(mk marks) error {
	k := w.dec.PeekKind()
	if k == 'n' {
		return w.copyToken()
	}
	if mk == true {
		return w.hide()
	}
	obj, isObj := mk.(map[string]any)
	arr, isArr := mk.([]any)
	followed := unmarked(mk) || (isObj && k == '{') || (isArr && k == '[' && int64(len(arr)) == w.lengths[w.dec.InputOffset()])
	if !followed {
		return w.hide()
	}
	if k == '{' {
		return w.object(obj)
	}
	if k == '[' {
		return w.array(arr)
	}
	return w.scalar()
}

func (w *walk) object(mk map[string]any) error {
	if err := w.copyToken(); err != nil {
		return err
	}
	for w.dec.PeekKind() != '}' {
		key, err := w.dec.ReadToken()
		if err != nil {
			return err
		}
		name := key.String() // a token is valid only until the next read
		if err := w.enc.WriteToken(jsontext.String(name)); err != nil {
			return err
		}
		if err := w.value(mk[name]); err != nil {
			return err
		}
	}
	return w.copyToken()
}

func (w *walk) array(mk []any) error {
	if err := w.copyToken(); err != nil {
		return err
	}
	for i := 0; w.dec.PeekKind() != ']'; i++ {
		var each marks
		if i < len(mk) {
			each = mk[i]
		}
		if err := w.value(each); err != nil {
			return err
		}
	}
	return w.copyToken()
}

func (w *walk) scalar() error {
	tok, err := w.dec.ReadToken()
	if err != nil {
		return err
	}
	if w.hides(tok) {
		return w.enc.WriteToken(jsontext.String(Masked))
	}
	return w.enc.WriteToken(tok)
}

func (w *walk) hide() error {
	v, err := w.dec.ReadValue()
	if err != nil {
		return err
	}
	w.hidden(v)
	return w.enc.WriteToken(jsontext.String(Masked))
}

func (w *walk) copyToken() error {
	tok, err := w.dec.ReadToken()
	if err != nil {
		return err
	}
	return w.enc.WriteToken(tok)
}
