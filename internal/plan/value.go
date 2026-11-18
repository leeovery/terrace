package plan

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"reflect"
	"slices"
)

// jsonKind is the kind of v's first token, 0 for no value at all.
func jsonKind(v jsontext.Value) jsontext.Kind {
	if len(v) == 0 {
		return 0
	}
	return jsontext.NewDecoder(bytes.NewReader(v)).PeekKind()
}

// isNull reports whether v is absent or JSON's null, which a plan uses alike.
func isNull(v jsontext.Value) bool {
	k := jsonKind(v)
	return k == 0 || k == 'n'
}

// elementCount is how many elements the array v holds, 0 where v isn't an
// array.
func elementCount(v jsontext.Value) int64 {
	if jsonKind(v) != '[' {
		return 0
	}
	dec := jsontext.NewDecoder(bytes.NewReader(v))
	if _, err := dec.ReadToken(); err != nil {
		return 0
	}
	for dec.PeekKind() != ']' {
		if err := dec.SkipValue(); err != nil {
			return 0
		}
	}
	_, n := dec.StackIndex(dec.StackDepth())
	return n
}

// fields are the object v's members by name, none where v isn't an object.
func fields(v jsontext.Value) (map[string]jsontext.Value, error) {
	if jsonKind(v) != '{' {
		return nil, nil
	}
	dec := jsontext.NewDecoder(bytes.NewReader(v))
	if _, err := dec.ReadToken(); err != nil {
		return nil, err
	}
	byName := map[string]jsontext.Value{}
	for dec.PeekKind() != '}' {
		key, err := dec.ReadToken()
		if err != nil {
			return nil, err
		}
		name := key.String() // a token is valid only until the next read
		value, err := dec.ReadValue()
		if err != nil {
			return nil, err
		}
		byName[name] = value.Clone()
	}
	return byName, nil
}

// equal reports whether a and b are the same JSON value, absent and null
// alike. OpenTofu writes both sides of a change with one encoder, so their
// compact bytes agree wherever the values do.
func equal(a, b jsontext.Value) bool {
	if isNull(a) || isNull(b) {
		return isNull(a) == isNull(b)
	}
	ca, cb := a.Clone(), b.Clone()
	if ca.Compact() != nil || cb.Compact() != nil {
		return false
	}
	return bytes.Equal(ca, cb)
}

// marks is a plan's sensitive or unknown marks read into a tree: true marks a
// value whole, an object or array marks its members or elements, and nil or
// false marks nothing.
type marks = any

func readMarks(v jsontext.Value) (marks, error) {
	if len(v) == 0 {
		return nil, nil
	}
	var m marks
	if err := json.Unmarshal(v, &m); err != nil {
		return nil, fmt.Errorf("marks: %w", err)
	}
	return asRead(m), nil
}

// asRead is m with each part that's neither a boolean nor an object or
// array of marks read as true: such a part doesn't fit what it marks, so
// hides it whole.
func asRead(m marks) marks {
	switch m := m.(type) {
	case nil, bool:
		return m
	case map[string]any:
		out := make(map[string]any, len(m))
		for name, sub := range m {
			out[name] = asRead(sub)
		}
		return out
	case []any:
		out := make([]any, len(m))
		for i, sub := range m {
			out[i] = asRead(sub)
		}
		return out
	}
	return true
}

// anyMarked reports whether m marks anything, at any depth, as asRead
// takes it.
func anyMarked(m marks) bool {
	switch m := m.(type) {
	case nil:
		return false
	case bool:
		return m
	case map[string]any:
		for _, sub := range m {
			if anyMarked(sub) {
				return true
			}
		}
		return false
	case []any:
		return slices.ContainsFunc(m, anyMarked)
	}
	return true
}

// marked is m reduced to what it marks: nil where it marks nothing, true
// where it marks a part whole, and an object or array of what's marked
// within, an array keeping its length, which says what it fits.
func marked(m marks) marks {
	if !anyMarked(m) {
		return nil
	}
	switch m := m.(type) {
	case map[string]any:
		out := map[string]any{}
		for name, sub := range m {
			if anyMarked(sub) {
				out[name] = marked(sub)
			}
		}
		return out
	case []any:
		out := make([]any, len(m))
		for i, sub := range m {
			out[i] = marked(sub)
		}
		return out
	}
	return true
}

// sameMarks reports whether a and b mark the same parts.
func sameMarks(a, b marks) bool { return reflect.DeepEqual(marked(a), marked(b)) }

// child is the marks m holds for the member key.
func child(m marks, key string) marks {
	if obj, ok := m.(map[string]any); ok {
		return obj[key]
	}
	return nil
}
