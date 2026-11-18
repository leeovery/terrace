package plan_test

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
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
// for good: its masked copy reads again, as the same facts, and masks to
// itself.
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
		if diff := factsDiffer(t, data, u, again); diff != "" {
			t.Errorf("%s\nplan:   %s\nmasked: %s", diff, data, u.Masked)
		}
		assertValidAttributes(t, u)
	})
}

func assertValidAttributes(t *testing.T, u plan.Unit) {
	t.Helper()
	for _, c := range u.Changes {
		for _, a := range c.Attributes {
			for _, v := range []jsontext.Value{a.Before, a.After} {
				if len(v) > 0 && !v.IsValid() {
					t.Errorf("%s's attribute %s holds invalid JSON %q", c.Address, a.Name, v)
				}
			}
		}
	}
}

// FuzzReadHidesWhatTheMarksHide holds, for any value, marks and unknown
// marks OpenTofu might give it, that every string, number and member's name
// a true mark hides, or a mark that doesn't fit the value, is gone from all
// Read gives out, but where the value shows it unmarked too, as OpenTofu
// does. The value stands in a create's after and a destroy's before, an
// output's change, the planned and prior outputs, and the prior state.
func FuzzReadHidesWhatTheMarksHide(f *testing.F) {
	for _, seed := range [][3]string{
		{`"SHAPE-SECRET"`, `true`, `false`},
		{`{"input":["public","SHAPE-SECRET"]}`, `{"input":[true]}`, `{}`},
		{`{"MAPKEY-USER":"MAPKEY-PASS"}`, `true`, `{"MAPKEY-USER":true}`},
		{`{"CONSKEY-ONE":"plainvalue"}`, `{"CONSKEY-ONE":true}`, `{}`},
		{`{"from_port":5432,"to_port":5432}`, `{"from_port":true}`, `{}`},
		{`{"flag":true,"num":7919113}`, `{"flag":true,"num":true}`, `{"num":true}`},
		{`[{"k":"v"},{"k":"v"}]`, `[true,{}]`, `[false,true]`},
		{`"plain"`, `{"k":true}`, `false`},
		{`{"a":{"b":"deep"}}`, `{"a":[true]}`, `{"a":{}}`},
		{`["x","x"]`, `[true,false]`, `[]`},
		{`{"parts":["a","b"]}`, `{"parts":[]}`, `{"parts":true}`},
	} {
		f.Add(seed[0], seed[1], seed[2])
	}
	path, err := unit.ParsePath("a/b")
	if err != nil {
		f.Fatal(err)
	}
	vocabulary := append(leaves(f, jsontext.Value(markedDoc("null", "false", "false"))), plan.Masked, plan.KnownAfterApply)
	f.Fuzz(func(t *testing.T, value, marks, unknown string) {
		var tree, mk, unk any
		if json.Unmarshal([]byte(value), &tree) != nil || json.Unmarshal([]byte(marks), &mk) != nil ||
			json.Unmarshal([]byte(unknown), &unk) != nil {
			return
		}
		u, err := plan.Read(path, []byte(markedDoc(value, marks, unknown)), plan.DataHolding{})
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
// value, with unknown its unknown marks, and destroys one that held it;
// whose output "o" changes to value; and whose planned and prior outputs
// and prior state hold it, each marked by marks. OpenTofu marks an output
// whole, so one that holds anything marked is sensitive.
func markedDoc(value, marks, unknown string) string {
	var mk any
	sensitive := json.Unmarshal([]byte(marks), &mk) == nil && marksSomething(mk)
	output := fmt.Sprintf(`{"o":{"sensitive":%t,"value":%s}}`, sensitive, value)
	resource := func(name, change string) string {
		return `{"address":"terraform_data.` + name + `","mode":"managed","type":"terraform_data","name":"` + name +
			`","change":` + change + `}`
	}
	return `{"format_version":"1.2","resource_changes":[` +
		resource("c", `{"actions":["create"],"before":null,"after":{"a":`+value+`},`+
			`"after_unknown":{"a":`+unknown+`},"before_sensitive":false,"after_sensitive":{"a":`+marks+`}}`) + `,` +
		resource("d", `{"actions":["delete"],"before":{"a":`+value+`},"after":null,`+
			`"after_unknown":{},"before_sensitive":{"a":`+marks+`},"after_sensitive":false}`) + `],` +
		`"output_changes":{"o":{"actions":["create"],"before":null,"after":` + value + `,` +
		`"after_unknown":false,"before_sensitive":false,"after_sensitive":` + marks + `}},` +
		`"planned_values":{"outputs":` + output + `},` +
		`"prior_state":{"format_version":"1.0","values":{"outputs":` + output + `,"root_module":{"resources":[` +
		`{"address":"terraform_data.d","mode":"managed","type":"terraform_data","name":"d",` +
		`"values":{"a":` + value + `},"sensitive_values":{"a":` + marks + `}}]}}}}`
}

// marksSomething reports whether the marks mk mark anything: a true, or
// anything but a boolean, an object or an array, which hides what it marks
// whole as fitting nothing.
func marksSomething(mk any) bool {
	switch mk := mk.(type) {
	case nil:
		return false
	case bool:
		return mk
	case map[string]any:
		for _, sub := range mk {
			if marksSomething(sub) {
				return true
			}
		}
		return false
	case []any:
		return slices.ContainsFunc(mk, marksSomething)
	}
	return true
}

// hiding are the leaves and member names of a value its marks hide, and
// those they leave shown, following the marks into the value as Read does:
// marks that mark nothing hide nothing, whatever their shape.
type hiding struct {
	hidden, shown []string
}

func (h *hiding) walk(v, mk any) {
	switch {
	case v == nil:
	case !marksSomething(mk):
		h.shown = append(h.shown, leavesOf(v)...)
	case mk == true:
		h.hidden = append(h.hidden, leavesOf(v)...)
	default:
		h.into(v, mk)
	}
}

// into follows marks that mark something within v into it, hiding v whole
// where they don't fit it.
func (h *hiding) into(v, mk any) {
	obj, isObj := v.(map[string]any)
	objMk, isObjMk := mk.(map[string]any)
	if isObj && isObjMk {
		for name, sub := range obj {
			h.shown = append(h.shown, name)
			h.walk(sub, objMk[name])
		}
		return
	}
	arr, isArr := v.([]any)
	arrMk, isArrMk := mk.([]any)
	if isArr && isArrMk && len(arr) == len(arrMk) {
		for i, sub := range arr {
			h.walk(sub, arrMk[i])
		}
		return
	}
	h.hidden = append(h.hidden, leavesOf(v)...)
}
