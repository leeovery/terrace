package plan

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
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
// value whole, an object or array marks its members or elements, and false
// or null marks nothing, as plan JSON takes null and absent alike. Anything
// else marks what it stands at whole, as readMarks reads it.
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
// array of marks read as true.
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

// effective are the marks mk, as read, as they hide the decoded value v,
// whose unknown marks are unknown, decided once against v: a part whose
// marks don't fit it, an object's for anything but an object, an array's
// for anything but an array of as many elements, reads true; and so does a
// null or absent part they mark anything in, so no name of a part under it
// shows, from what's known after apply or anywhere else. Marks that mark
// nothing fit anything, but keep no part v doesn't have, known or unknown,
// so they hold no name of one.
func effective(v any, unknown, mk marks) marks {
	switch mk := mk.(type) {
	case map[string]any:
		obj, ok := v.(map[string]any)
		if !ok && anyMarked(mk) {
			return true
		}
		unknownObj, _ := unknown.(map[string]any)
		out := make(map[string]any, len(mk))
		for name, sub := range mk {
			part, has := obj[name]
			_, unknownHas := unknownObj[name]
			if has || unknownHas || anyMarked(sub) {
				out[name] = effective(part, unknownObj[name], sub)
			}
		}
		return out
	case []any:
		arr, ok := v.([]any)
		if anyMarked(mk) && (!ok || len(arr) != len(mk)) {
			return true
		}
		unknownArr, _ := unknown.([]any)
		out := make([]any, min(len(mk), len(arr)))
		for i := range out {
			out[i] = effective(arr[i], element(unknownArr, i), mk[i])
		}
		return out
	}
	return mk
}

// fits reports whether the effective marks mk mark parts the decoded value
// v has, in its shape: whether they're a value's of its shape.
func fits(v any, mk marks) bool {
	switch mk := mk.(type) {
	case map[string]any:
		obj, ok := v.(map[string]any)
		if !ok {
			return !anyMarked(mk)
		}
		for name, sub := range mk {
			if !fits(obj[name], sub) {
				return false
			}
		}
	case []any:
		arr, ok := v.([]any)
		if !ok || len(arr) != len(mk) {
			return !anyMarked(mk)
		}
		for i, sub := range mk {
			if !fits(arr[i], sub) {
				return false
			}
		}
	}
	return true
}

// objectMarks are the effective marks of a resource's object v, whose
// unknown marks are unknown. Marked true whole, each of its attributes is,
// those known only after apply too, as OpenTofu marks an attribute, never
// the object, which holds every attribute's name.
func objectMarks(v any, mk, unknown marks) marks {
	eff := effective(v, unknown, mk)
	obj, isObj := v.(map[string]any)
	unknownObj, _ := unknown.(map[string]any)
	if eff != true || !isObj {
		return eff
	}
	out := make(map[string]any, len(obj)+len(unknownObj))
	for _, names := range []map[string]any{obj, unknownObj} {
		for name := range names {
			out[name] = true
		}
	}
	return out
}

// union are marks hiding whatever a or b hide, where both mark the same
// value: by attribute, object member and array element alike. Where they
// mark it in shapes that can't both fit it, the union hides it whole.
func union(a, b marks) marks {
	switch {
	case hidden(a, b):
		return true
	case !anyMarked(b):
		return a
	case !anyMarked(a):
		return b
	}
	switch a := a.(type) {
	case map[string]any:
		bo, ok := b.(map[string]any)
		if !ok {
			return true
		}
		out := maps.Clone(bo)
		for name, sub := range a {
			out[name] = union(sub, bo[name])
		}
		return out
	case []any:
		bs, ok := b.([]any)
		if !ok || len(a) != len(bs) {
			return true
		}
		out := make([]any, len(a))
		for i := range a {
			out[i] = union(a[i], bs[i])
		}
		return out
	}
	return true
}

// hidden reports whether a side's part is hidden whole: its own effective
// marks, or the other side's, mark it true.
func hidden(own, other marks) bool { return own == true || other == true }

// anyMarked reports whether m, as read, marks anything at any depth.
func anyMarked(m marks) bool {
	switch m := m.(type) {
	case bool:
		return m
	case map[string]any:
		for _, sub := range m {
			if anyMarked(sub) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(m, anyMarked)
	}
	return false
}

// marked is m reduced to what it marks: nil where it marks nothing, true
// where it marks a part whole, and an object or array of what's marked
// within, an array keeping its length.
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
	return m
}

// decoded is the JSON v decoded, for its shape: nil where it's absent.
func decoded(v jsontext.Value) (any, error) {
	if len(v) == 0 {
		return nil, nil
	}
	var out any
	if err := json.Unmarshal(v, &out); err != nil {
		return nil, err
	}
	return out, nil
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
