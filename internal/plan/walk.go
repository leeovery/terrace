package plan

import (
	"bytes"
	"encoding/json/jsontext"
	"io"
	"maps"
	"slices"
)

// walk copies a JSON value token by token along its sensitive marks, in one
// pass however deep it nests. It writes a placeholder in place of each part
// the marks hide whole or whose marks don't fit its shape, handing that part
// to learn where it's set, and of each part hider says to hide besides. A
// null stays a null: it holds nothing to hide.
//
// A change's side is hidden along its own marks and wherever the other
// side's are true, as OpenTofu shows a value made sensitive, or no longer
// sensitive, as sensitive on both sides.
type walk struct {
	learn       func(jsontext.Value)
	hider       hider
	placeholder func(hidden jsontext.Value) jsontext.Token
	scope       scope

	src   jsontext.Value
	dec   *jsontext.Decoder
	enc   *jsontext.Encoder
	nodes map[int64]node
}

// scope is what of a value equality may hide.
type scope int

const (
	// scopeWhole lets equality hide the value whole: an output, whose
	// value is the thing OpenTofu marks.
	scopeWhole scope = iota
	// scopeParts lets equality hide only the parts of a resource's
	// object: the object is never a secret itself, though a sensitive
	// output can export it whole.
	scopeParts
)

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

// placeholderOf writes token in place of whatever a walk hides.
func placeholderOf(token jsontext.Token) func(jsontext.Value) jsontext.Token {
	return func(jsontext.Value) jsontext.Token { return token }
}

// run walks v along own and other, writing the copy to out. It returns own
// as the copy's marks: a part equality hides reads unmarked, as it's now
// the placeholder, which OpenTofu didn't mark.
func (w walk) run(v jsontext.Value, own, other marks, out io.Writer) (marks, error) {
	nodes, err := scan(v, w.hider)
	if err != nil {
		return nil, err
	}
	w.src, w.nodes = v, nodes
	w.dec, w.enc = jsontext.NewDecoder(bytes.NewReader(v)), jsontext.NewEncoder(out)
	return w.value(own, other)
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
	n := w.nodes[w.dec.InputOffset()]
	if other == true || !fits(k, own, n.elements) {
		return own, w.hide(w.learn)
	}
	if k == '{' || k == '[' {
		if w.equalHides(n) {
			return false, w.hide(nil)
		}
		if k == '{' {
			return w.object(own, other)
		}
		return w.array(own, other)
	}
	tok, err := w.dec.ReadToken()
	if err != nil {
		return nil, err
	}
	if k == '"' && w.hider.hidesString(tok.String()) {
		return false, w.enc.WriteToken(w.placeholder(nil))
	}
	return own, w.enc.WriteToken(tok)
}

// equalHides reports whether the hider hides the composite n: one of its
// members is named by a secret, or it's equal to a composite OpenTofu
// hides. A resource's object whole is never hidden so.
func (w *walk) equalHides(n node) bool {
	if w.scope == scopeParts && w.dec.StackDepth() == 0 {
		return false
	}
	return n.secretName || w.hider.hidesValue(w.src[n.start:n.end])
}

func (w *walk) object(own, other marks) (marks, error) {
	ownObj, isObj := own.(map[string]any)
	otherObj, _ := other.(map[string]any)
	var out map[string]any
	if isObj {
		out = maps.Clone(ownObj)
	}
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

func (w *walk) array(own, other marks) (marks, error) {
	ownArr, isArr := own.([]any)
	otherArr, _ := other.([]any)
	var out []any
	if isArr {
		out = slices.Clone(ownArr)
	}
	if err := w.copyToken(); err != nil {
		return nil, err
	}
	for i := 0; w.dec.PeekKind() != ']'; i++ {
		mk, err := w.value(element(ownArr, i), element(otherArr, i))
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
	return w.enc.WriteToken(w.placeholder(v))
}

func (w *walk) copyToken() error {
	tok, err := w.dec.ReadToken()
	if err != nil {
		return err
	}
	return w.enc.WriteToken(tok)
}
