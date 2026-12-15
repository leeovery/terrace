package scaffold

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"slices"
)

// itemEdit is what becomes of an item of an array: kept, as out, or
// dropped, and how many of the things removed it counts.
type itemEdit func(item jsontext.Value) (out jsontext.Value, keep bool, removed int, err error)

// pruned is v, an object, with edit made to each item of the array at the
// end of path, a path of members from v; and each member along path that
// its removals left empty removed too. removed counts what edit removed.
// Where nothing is removed, v is as it was; a value along path of another
// kind than the path needs, or none, is left alone.
func pruned(v jsontext.Value, path []string, edit itemEdit) (out jsontext.Value, removed int, err error) {
	if len(path) == 0 {
		return prunedItems(v, edit)
	}
	o, err := readObject(v)
	if errors.Is(err, errShape) {
		return v, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	i := o.index(path[0])
	if i < 0 {
		return v, 0, nil
	}
	inner, removed, err := pruned(o[i].value, path[1:], edit)
	if err != nil || removed == 0 {
		return v, 0, err
	}
	if empty(inner) {
		o = slices.Delete(o, i, i+1)
	} else {
		o[i].value = inner
	}
	out, err = o.encode()
	return out, removed, err
}

func prunedItems(v jsontext.Value, edit itemEdit) (jsontext.Value, int, error) {
	items, err := readArray(v)
	if errors.Is(err, errShape) {
		return v, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	var kept []jsontext.Value
	removed := 0
	for _, item := range items {
		out, keep, n, err := edit(item)
		if err != nil {
			return nil, 0, err
		}
		removed += n
		if keep {
			kept = append(kept, out)
		}
	}
	if removed == 0 {
		return v, 0, nil
	}
	out, err := encodeArray(kept)
	return out, removed, err
}

// empty reports whether v is an object or array that holds nothing.
func empty(v jsontext.Value) bool {
	s := string(bytes.TrimSpace(v))
	return s == "{}" || s == "[]"
}

// asWritten has the encoder keep each string's escapes as written.
var asWritten = jsontext.PreserveRawStrings(true)

// errShape is a value that isn't the object or array its place needs.
var errShape = errors.New("not the kind of value its place takes")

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
