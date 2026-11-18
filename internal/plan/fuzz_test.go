package plan_test

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/unit"
)

func seedFixtures(f *testing.F) [][]byte {
	f.Helper()
	var seeds [][]byte
	for _, pattern := range []string{"*.json", "demo/*.json", "tofu/*.json", "review/*.json", "errored/*.json"} {
		matches, err := filepath.Glob(filepath.Join("testdata", pattern))
		if err != nil {
			f.Fatal(err)
		}
		for _, m := range matches {
			data, err := os.ReadFile(m)
			if err != nil {
				f.Fatal(err)
			}
			seeds = append(seeds, data)
		}
	}
	return seeds
}

// FuzzRead holds that Read never panics, and that what it reads it masks
// for good: its masked copy reads again, and masks to itself.
func FuzzRead(f *testing.F) {
	for _, seed := range seedFixtures(f) {
		f.Add(seed)
	}
	f.Add([]byte(`{"format_version":"1.2","resource_changes":[{"address":"x","change":{"actions":["update"],` +
		`"before":{"a":["s",{"b":1}]},"after":{"a":["t"]},"before_sensitive":{"a":[true,{"b":true}]},"after_sensitive":{"a":[{}]}}}]}`))
	path, err := unit.ParsePath("a/b")
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		u, err := plan.Read(path, data, plan.DataHolding{})
		if err != nil {
			return
		}
		again, err := plan.Read(path, u.Masked, plan.DataHolding{})
		if err != nil {
			t.Fatalf("Read(its own masked copy) error = %v\nmasked: %s", err, u.Masked)
		}
		if !bytes.Equal(again.Masked, u.Masked) {
			t.Errorf("masking again changed the masked copy:\nonce  %s\ntwice %s", u.Masked, again.Masked)
		}
		for _, c := range u.Changes {
			for _, a := range c.Attributes {
				for _, v := range []jsontext.Value{a.Before, a.After} {
					if len(v) > 0 && !v.IsValid() {
						t.Errorf("%s's attribute %s holds invalid JSON %q", c.Address, a.Name, v)
					}
				}
			}
		}
	})
}

// FuzzReadHidesWhatTheMarksHide holds, for any value and marks OpenTofu
// might give it, a resource's attribute and an output alike, that every
// string, number and member's name a true mark hides, or a mark that
// doesn't fit the value, is gone from all Read gives out, but where the
// value shows it unmarked too, as OpenTofu does.
func FuzzReadHidesWhatTheMarksHide(f *testing.F) {
	for _, seed := range [][2]string{
		{`"SHAPE-SECRET"`, `true`},
		{`{"input":["public","SHAPE-SECRET"]}`, `{"input":[true]}`},
		{`{"MAPKEY-USER":"MAPKEY-PASS"}`, `true`},
		{`{"CONSKEY-ONE":"plainvalue"}`, `{"CONSKEY-ONE":true}`},
		{`{"from_port":5432,"to_port":5432}`, `{"from_port":true}`},
		{`{"flag":true,"num":7919113}`, `{"flag":true,"num":true}`},
		{`[{"k":"v"},{"k":"v"}]`, `[true,{}]`},
		{`"plain"`, `{"k":true}`},
		{`{"a":{"b":"deep"}}`, `{"a":[true]}`},
		{`["x","x"]`, `[true,false]`},
	} {
		f.Add(seed[0], seed[1])
	}
	path, err := unit.ParsePath("a/b")
	if err != nil {
		f.Fatal(err)
	}
	vocabulary := append(leaves(f, jsontext.Value(markedDoc("null", "false"))), plan.Masked, plan.KnownAfterApply)
	f.Fuzz(func(t *testing.T, value, marks string) {
		var tree, mk any
		if json.Unmarshal([]byte(value), &tree) != nil || json.Unmarshal([]byte(marks), &mk) != nil {
			return
		}
		u, err := plan.Read(path, []byte(markedDoc(value, marks)), plan.DataHolding{})
		if err != nil {
			return
		}

		var h hiding
		h.walk(tree, mk)
		given := leaves(t, u.Masked)
		for _, c := range u.Changes {
			for _, a := range c.Attributes {
				given = append(given, a.Name)
				given = append(given, leaves(t, a.Before)...)
				given = append(given, leaves(t, a.After)...)
			}
		}
		for _, s := range h.hidden {
			if !slices.Contains(h.shown, s) && !slices.Contains(vocabulary, s) && slices.Contains(given, s) {
				t.Errorf("%q, hidden by %s in %s, survives Read:\n%s", s, marks, value, u.Masked)
			}
		}
	})
}

// markedDoc is a plan that creates a resource whose attribute "a" holds
// value, and an output "o" of value, each marked by marks.
func markedDoc(value, marks string) string {
	return `{"format_version":"1.2","resource_changes":[{"address":"terraform_data.r","mode":"managed",` +
		`"type":"terraform_data","name":"r","change":{"actions":["create"],"before":null,` +
		`"after":{"a":` + value + `},"after_unknown":{},"before_sensitive":false,"after_sensitive":{"a":` + marks + `}}}],` +
		`"output_changes":{"o":{"actions":["create"],"before":null,"after":` + value + `,` +
		`"after_unknown":false,"before_sensitive":false,"after_sensitive":` + marks + `}}}`
}

// hiding are the leaves and member names of a value its marks hide, and
// those they leave shown, following the marks into the value as Read does.
type hiding struct {
	hidden, shown []string
}

func (h *hiding) walk(v, mk any) {
	if v == nil {
		return
	}
	switch mk := mk.(type) {
	case nil:
		h.shown = append(h.shown, leavesOf(v)...)
	case bool:
		if mk {
			h.hidden = append(h.hidden, leavesOf(v)...)
		} else {
			h.shown = append(h.shown, leavesOf(v)...)
		}
	case map[string]any:
		h.object(v, mk)
	case []any:
		h.array(v, mk)
	default:
		h.hidden = append(h.hidden, leavesOf(v)...)
	}
}

func (h *hiding) object(v any, mk map[string]any) {
	obj, ok := v.(map[string]any)
	if !ok {
		h.hidden = append(h.hidden, leavesOf(v)...)
		return
	}
	for name, sub := range obj {
		h.shown = append(h.shown, name)
		h.walk(sub, mk[name])
	}
}

func (h *hiding) array(v any, mk []any) {
	arr, ok := v.([]any)
	if !ok || len(arr) != len(mk) {
		h.hidden = append(h.hidden, leavesOf(v)...)
		return
	}
	for i, sub := range arr {
		h.walk(sub, mk[i])
	}
}
