package plan_test

import (
	"bytes"
	"encoding/json/jsontext"
	"os"
	"path/filepath"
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

// FuzzReadMasksExactlyWhatTheMarksHide holds, for any value and any marks
// OpenTofu might give it, its own and the other side's of its change, and
// any unknown marks, that the masked copy hides exactly what the marks hide,
// in the value, its marks and its unknown marks; and that no attribute holds
// what they hide, but where the value shows it unmarked elsewhere. The value
// stands on both sides of an update and in a destroy, in the prior state;
// the outputs hold values of their own, so a resource's marks alone decide
// what of it shows.
func FuzzReadMasksExactlyWhatTheMarksHide(f *testing.F) {
	for _, seed := range [][4]string{
		{`"SHAPE-SECRET"`, `true`, `false`, `false`},
		{`["public","SHAPE-SECRET"]`, `[true]`, `false`, `{}`},
		{`{"MAPKEY-USER":"MAPKEY-PASS"}`, `true`, `{}`, `{"MAPKEY-USER":true}`},
		{`{"from_port":5432,"to_port":5432}`, `{"from_port":true}`, `{"to_port":true}`, `{}`},
		{`{"flag":true,"num":7919113}`, `{"flag":true}`, `{"num":true}`, `{"num":true}`},
		{`[{"k":"v"},{"k":"v"}]`, `[true,{}]`, `[{},true]`, `[false,true]`},
		{`"plain"`, `{"k":true}`, `false`, `false`},
		{`{"a":{"b":"deep"}}`, `{"a":[true]}`, `{}`, `{"a":{}}`},
		{`["alpha-one","SECRETEL-1"]`, `[false,true]`, `[true,false]`, `[]`},
		{`{"parts":["a","b"]}`, `{"parts":[]}`, `{}`, `{"parts":true}`},
		{`{"KEYSECRET-77":"later"}`, `{}`, `true`, `{"KEYSECRET-77":true}`},
		{`{"k":{"INNER-NAME":"x"}}`, `{"k":true}`, `{"k":{"INNER-NAME":true}}`, `{}`},
	} {
		f.Add(seed[0], seed[1], seed[2], seed[3])
	}
	path, err := unit.ParsePath("a/b")
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, value, marks, other, unknown string) {
		for _, s := range []string{value, marks, other, unknown} {
			if !jsontext.Value(s).IsValid() {
				return
			}
		}
		raw := []byte(markedDoc(value, marks, other, unknown))
		u, err := plan.Read(path, raw, plan.DataHolding{})
		if err != nil {
			return
		}

		assertMasksExactly(t, raw, u)
		assertHoldsNoHiddenValue(t, raw, u)
	})
}

// markedDoc is a plan that updates a resource whose attribute "a" holds
// value both sides, marked other before and marks after, with unknown its
// unknown marks; and destroys one that held it, marked marks, as the prior
// state holds it. Its output changes, and its outputs planned and prior,
// hold values of their own, one marked marks.
func markedDoc(value, marks, other, unknown string) string {
	resource := func(name, change string) string {
		return `{"address":"terraform_data.` + name + `","mode":"managed","type":"terraform_data","name":"` + name +
			`","change":` + change + `}`
	}
	outputs := `{"o":{"sensitive":true,"value":"output-value"},"p":{"sensitive":false,"value":"public-value"}}`
	return `{"format_version":"1.2","resource_changes":[` +
		resource("c", `{"actions":["update"],"before":{"a":`+value+`},"after":{"a":`+value+`},`+
			`"after_unknown":{"a":`+unknown+`},"before_sensitive":{"a":`+other+`},"after_sensitive":{"a":`+marks+`}}`) + `,` +
		resource("d", `{"actions":["delete"],"before":{"a":`+value+`},"after":null,`+
			`"after_unknown":{},"before_sensitive":{"a":`+marks+`},"after_sensitive":false}`) + `],` +
		`"output_changes":{"o":{"actions":["create"],"before":null,"after":"output-value",` +
		`"after_unknown":false,"before_sensitive":false,"after_sensitive":` + marks + `}},` +
		`"planned_values":{"outputs":` + outputs + `},` +
		`"prior_state":{"format_version":"1.0","values":{"outputs":` + outputs + `,"root_module":{"resources":[` +
		`{"address":"terraform_data.d","mode":"managed","type":"terraform_data","name":"d",` +
		`"values":{"a":` + value + `},"sensitive_values":{"a":` + marks + `}}]}}}}`
}
