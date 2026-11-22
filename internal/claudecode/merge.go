package claudecode

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
)

// merged is f, a settings file, with missing added: each ask rule at the
// end of permissions.ask, and the hook as an entry of its own at the end
// of hooks.PreToolUse, each made where it's absent, or where f holds it
// without onFailure block, that set on it. Every other member keeps its
// place, and its name and value as written, escapes included; the
// document is indented afresh.
func merged(f settingsFile, missing []Item) ([]byte, error) {
	out := jsontext.Value(bytes.TrimSpace(f.doc))
	var asks, hooks []jsontext.Value
	for _, it := range missing {
		switch it.Kind {
		case KindAsk:
			v, err := json.Marshal(it.Value)
			if err != nil {
				return nil, err
			}
			asks = append(asks, v)
		case KindHook:
			if unblocked := f.unblocked(); len(unblocked) > 0 {
				var err error
				if out, err = blocking(out, unblocked); err != nil {
					return nil, err
				}
				continue
			}
			v, err := json.Marshal(hookGroup{Matcher: HookMatcher, Hooks: []hookCommand{{Type: "command", Command: it.Value, OnFailure: hookOnFailure}}})
			if err != nil {
				return nil, err
			}
			hooks = append(hooks, v)
		}
	}
	var err error
	if len(asks) > 0 {
		if out, err = within(out, "", []string{"permissions", "ask"}, asks); err != nil {
			return nil, err
		}
	}
	if len(hooks) > 0 {
		if out, err = within(out, "", []string{"hooks", "PreToolUse"}, hooks); err != nil {
			return nil, err
		}
	}
	if err := out.Indent(asWritten, jsontext.WithIndent("  ")); err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// blocking is doc with onFailure block set on each hook at names, each its
// entry's index in hooks.PreToolUse and its own within the entry's hooks.
func blocking(doc jsontext.Value, at [][2]int) (jsontext.Value, error) {
	block, err := json.Marshal(hookOnFailure)
	if err != nil {
		return nil, err
	}
	for _, ij := range at {
		path := []any{"hooks", "PreToolUse", ij[0], "hooks", ij[1]}
		if doc, err = edited(doc, path, func(v jsontext.Value) (jsontext.Value, error) { return withMember(v, "onFailure", block) }); err != nil {
			return nil, err
		}
	}
	return doc, nil
}

// edited is v with the value at path, member names and array indices from
// v, each there, made what change makes of it.
func edited(v jsontext.Value, path []any, change func(jsontext.Value) (jsontext.Value, error)) (jsontext.Value, error) {
	if len(path) == 0 {
		return change(v)
	}
	switch step := path[0].(type) {
	case string:
		o, err := readObject(v)
		if err != nil {
			return nil, err
		}
		i := o.index(step)
		if i < 0 {
			return nil, errShape
		}
		if o[i].value, err = edited(o[i].value, path[1:], change); err != nil {
			return nil, err
		}
		return o.encode()
	case int:
		items, err := readArray(v)
		if err != nil {
			return nil, err
		}
		if step >= len(items) {
			return nil, errShape
		}
		if items[step], err = edited(items[step], path[1:], change); err != nil {
			return nil, err
		}
		return encodeArray(items)
	}
	return nil, errShape
}

// withMember is v, an object, with its member name's value value, the
// member added at its end where it has none.
func withMember(v jsontext.Value, name string, value jsontext.Value) (jsontext.Value, error) {
	o, err := readObject(v)
	if err != nil {
		return nil, err
	}
	if i := o.index(name); i >= 0 {
		o[i].value = value
		return o.encode()
	}
	raw, err := json.Marshal(name)
	if err != nil {
		return nil, err
	}
	return append(o, member{name: name, raw: raw, value: value}).encode()
}

// within is v, an object or nothing, at, a JSON pointer, with items
// appended to the array at the end of path, a path of members from v;
// what's absent along it is made. A value along it of another kind is a
// *ShapeError.
func within(v jsontext.Value, at string, path []string, items []jsontext.Value) (jsontext.Value, error) {
	if len(path) == 0 {
		out, err := appended(v, items)
		return out, shaped(err, at)
	}
	o, err := readObject(v)
	if err != nil {
		return nil, shaped(err, at)
	}
	i := o.index(path[0])
	var inner jsontext.Value
	if i >= 0 {
		inner = o[i].value
	}
	inner, err = within(inner, at+"/"+path[0], path[1:], items)
	if err != nil {
		return nil, err
	}
	if i >= 0 {
		o[i].value = inner
		return o.encode()
	}
	name, err := json.Marshal(path[0])
	if err != nil {
		return nil, err
	}
	return append(o, member{name: path[0], raw: name, value: inner}).encode()
}

// asWritten has the encoder keep each string's escapes as written.
var asWritten = jsontext.PreserveRawStrings(true)

// errShape is a value that isn't the object or array its place needs.
var errShape = errors.New("not the kind of value its place takes")

// shaped is err as a *ShapeError at at, where it's errShape.
func shaped(err error, at string) error {
	if errors.Is(err, errShape) {
		return &ShapeError{At: at}
	}
	return err
}

// object is a JSON object's members in order, each name and value as
// written.
type object []member

// member is a member of an object: its name, and the name and value as
// written.
type member struct {
	name       string
	raw, value jsontext.Value
}

// readObject reads v as an object, nothing or null as an empty one.
func readObject(v jsontext.Value) (object, error) {
	if absent(v) {
		return object{}, nil
	}
	dec := jsontext.NewDecoder(bytes.NewReader(v))
	if dec.PeekKind() != '{' {
		return nil, errShape
	}
	if _, err := dec.ReadToken(); err != nil {
		return nil, err
	}
	var o object
	for dec.PeekKind() != '}' {
		raw, err := dec.ReadValue()
		if err != nil {
			return nil, err
		}
		raw = raw.Clone() // a value read lasts only until the next read
		name, err := jsontext.AppendUnquote(nil, raw)
		if err != nil {
			return nil, err
		}
		value, err := dec.ReadValue()
		if err != nil {
			return nil, err
		}
		o = append(o, member{name: string(name), raw: raw, value: value.Clone()})
	}
	return o, nil
}

// index is where the member named name is, -1 where there's none.
func (o object) index(name string) int {
	for i, m := range o {
		if m.name == name {
			return i
		}
	}
	return -1
}

func (o object) encode() (jsontext.Value, error) {
	var b bytes.Buffer
	enc := jsontext.NewEncoder(&b, asWritten)
	if err := enc.WriteToken(jsontext.BeginObject); err != nil {
		return nil, err
	}
	for _, m := range o {
		if err := enc.WriteValue(m.raw); err != nil {
			return nil, err
		}
		if err := enc.WriteValue(m.value); err != nil {
			return nil, err
		}
	}
	if err := enc.WriteToken(jsontext.EndObject); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(b.Bytes()), nil
}

// absent reports whether v is nothing, or null, which Claude Code reads
// as nothing.
func absent(v jsontext.Value) bool { return len(v) == 0 || string(v) == "null" }

// appended is v, an array, nothing or null, with items at its end.
func appended(v jsontext.Value, items []jsontext.Value) (jsontext.Value, error) {
	held, err := readArray(v)
	if err != nil {
		return nil, err
	}
	return encodeArray(append(held, items...))
}

// readArray reads v as an array's items, nothing or null as none.
func readArray(v jsontext.Value) ([]jsontext.Value, error) {
	if absent(v) {
		return nil, nil
	}
	dec := jsontext.NewDecoder(bytes.NewReader(v))
	if dec.PeekKind() != '[' {
		return nil, errShape
	}
	if _, err := dec.ReadToken(); err != nil {
		return nil, err
	}
	var items []jsontext.Value
	for dec.PeekKind() != ']' {
		item, err := dec.ReadValue()
		if err != nil {
			return nil, err
		}
		items = append(items, item.Clone())
	}
	return items, nil
}

func encodeArray(items []jsontext.Value) (jsontext.Value, error) {
	var b bytes.Buffer
	enc := jsontext.NewEncoder(&b, asWritten)
	if err := enc.WriteToken(jsontext.BeginArray); err != nil {
		return nil, err
	}
	for _, item := range items {
		if err := enc.WriteValue(item); err != nil {
			return nil, err
		}
	}
	if err := enc.WriteToken(jsontext.EndArray); err != nil {
		return nil, err
	}
	return bytes.TrimSpace(b.Bytes()), nil
}
