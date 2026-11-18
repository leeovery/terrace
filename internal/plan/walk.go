package plan

import (
	"bytes"
	"encoding/json/jsontext"
	"io"
)

// walk copies a JSON value token by token along its sensitive marks, in one
// pass however deep it nests. It writes placeholder in place of each part the
// marks hide whole or whose marks don't fit its shape, handing that part to
// learn where it's set, and of each part hider says to hide besides. A null
// stays a null: it holds nothing to hide.
type walk struct {
	learn       func(jsontext.Value)
	hider       hider
	placeholder jsontext.Token

	src   jsontext.Value
	dec   *jsontext.Decoder
	enc   *jsontext.Encoder
	nodes map[int64]node
}

// hider says which parts to hide beyond those the marks hide: a composite
// equal to one OpenTofu hides, and a string it hides.
type hider interface {
	hidesValue(raw jsontext.Value) bool
	hidesString(s string) bool
}

// node is an object or array in the value a walk copies.
type node struct {
	// start and end are where it lies in the value.
	start, end int64
	// elements is how many elements an array holds.
	elements int64
	// secretName is whether an object has a member whose name the hider
	// hides, which hides the object whole.
	secretName bool
}

// run walks v along mk, writing the copy to out.
func (w walk) run(v jsontext.Value, mk marks, out io.Writer) error {
	nodes, err := scan(v, w.hider)
	if err != nil {
		return err
	}
	w.src, w.nodes = v, nodes
	w.dec, w.enc = jsontext.NewDecoder(bytes.NewReader(v)), jsontext.NewEncoder(out)
	return w.value(mk)
}

// scan reads v once, noting each object and array by the input offset the
// decoder stands at just before it begins.
func scan(v jsontext.Value, h hider) (map[int64]node, error) {
	dec := jsontext.NewDecoder(bytes.NewReader(v))
	nodes := map[int64]node{}
	var open []int64
	for k := dec.PeekKind(); k != 0; k = dec.PeekKind() {
		at := dec.InputOffset()
		name := isName(dec)
		var elements int64
		if k == ']' || k == '}' {
			_, elements = dec.StackIndex(dec.StackDepth())
		}
		tok, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		switch {
		case name && h.hidesString(tok.String()):
			parent := nodes[open[len(open)-1]]
			parent.secretName = true
			nodes[open[len(open)-1]] = parent
		case k == '{' || k == '[':
			nodes[at] = node{start: dec.InputOffset() - 1}
			open = append(open, at)
		case (k == '}' || k == ']') && len(open) > 0:
			top := nodes[open[len(open)-1]]
			top.end, top.elements = dec.InputOffset(), elements
			nodes[open[len(open)-1]] = top
			open = open[:len(open)-1]
		}
	}
	return nodes, nil
}

// isName reports whether the next token dec reads is an object's member
// name.
func isName(dec *jsontext.Decoder) bool {
	kind, n := dec.StackIndex(dec.StackDepth())
	return kind == '{' && n%2 == 0
}

// fits reports whether mk can be followed into a value of kind k, an array
// of elements where it's one: marks nothing, or marks an object's members
// or each of an array's elements.
func fits(k jsontext.Kind, mk marks, elements int64) bool {
	switch mk := mk.(type) {
	case nil:
		return true
	case bool:
		return !mk
	case map[string]any:
		return k == '{'
	case []any:
		return k == '[' && int64(len(mk)) == elements
	}
	return false
}

func (w *walk) value(mk marks) error {
	k := w.dec.PeekKind()
	if k == 'n' {
		return w.copyToken()
	}
	n := w.nodes[w.dec.InputOffset()]
	if !fits(k, mk, n.elements) {
		return w.hide(w.learn)
	}
	if k == '{' || k == '[' {
		if n.secretName || w.hider.hidesValue(w.src[n.start:n.end]) {
			return w.hide(nil)
		}
		if k == '{' {
			obj, _ := mk.(map[string]any)
			return w.object(obj)
		}
		arr, _ := mk.([]any)
		return w.array(arr)
	}
	tok, err := w.dec.ReadToken()
	if err != nil {
		return err
	}
	if k == '"' && w.hider.hidesString(tok.String()) {
		return w.enc.WriteToken(w.placeholder)
	}
	return w.enc.WriteToken(tok)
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

// hide writes the placeholder in place of the next value, handing the
// value to learn where it's set.
func (w *walk) hide(learn func(jsontext.Value)) error {
	v, err := w.dec.ReadValue()
	if err != nil {
		return err
	}
	if learn != nil {
		learn(v)
	}
	return w.enc.WriteToken(w.placeholder)
}

func (w *walk) copyToken() error {
	tok, err := w.dec.ReadToken()
	if err != nil {
		return err
	}
	return w.enc.WriteToken(tok)
}
