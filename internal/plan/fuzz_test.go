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

// FuzzReadMasksExactlyWhatTheMarksHide holds, for any resource before and
// after and any marks OpenTofu might give each side, whole or in part, any
// unknown marks, and any path into it, that the masked copy hides exactly
// what the marks hide: in every copy of the resource, its change, its drift,
// its planned values and its prior state; in their marks and unknown marks;
// and past a part they hide in a path. Every attribute reads as the masked
// copy says, and the masked copy reads back as the same facts and masks to
// itself.
func FuzzReadMasksExactlyWhatTheMarksHide(f *testing.F) {
	both := func(value, after, before, unknown string) [6]string {
		a := func(v string) string { return `{"a":` + v + `}` }
		return [6]string{a(value), a(value), a(before), a(after), a(unknown), `["a"]`}
	}
	for _, seed := range [][6]string{
		both(`"SHAPE-SECRET"`, `true`, `false`, `false`),
		both(`["public","SHAPE-SECRET"]`, `[true]`, `false`, `{}`),
		both(`{"MAPKEY-USER":"MAPKEY-PASS"}`, `true`, `{}`, `{"MAPKEY-USER":true}`),
		both(`{"from_port":5432,"to_port":5432}`, `{"from_port":true}`, `{"to_port":true}`, `{}`),
		both(`{"flag":true,"num":7919113}`, `{"flag":true}`, `{"num":true}`, `{"num":true}`),
		both(`[{"k":"v"},{"k":"v"}]`, `[true,{}]`, `[{},true]`, `[false,true]`),
		both(`"plain"`, `{"k":true}`, `false`, `false`),
		both(`{"a":{"b":"deep"}}`, `{"a":[true]}`, `{}`, `{"a":{}}`),
		both(`["alpha-one","SECRETEL-1"]`, `[false,true]`, `[true,false]`, `[]`),
		both(`{"parts":["a","b"]}`, `{"parts":[]}`, `{}`, `{"parts":true}`),
		both(`{"KEYSECRET-77":"later"}`, `{}`, `true`, `{"KEYSECRET-77":true}`),
		both(`{"k":{"INNER-NAME":"x"}}`, `{"k":true}`, `{"k":{"INNER-NAME":true}}`, `{}`),
		both(`"MADE-SECRET"`, `true`, `{}`, `false`),
		{`{"a":{"OLD-KEY":"OLD-SECRET"}}`, `{"a":{"new":"value"}}`, `{"a":{"OLD-KEY":true}}`, `{}`, `{}`, `["a","OLD-KEY"]`},
		{`{"a":["x","LIST-SECRET"]}`, `{"a":["x","LIST-SECRET","y"]}`, `{"a":[false,true]}`, `{"a":[false,true,false]}`,
			`{"a":[false,false,true]}`, `["a",1]`},
		{`{"TOP-NAME":"TOP-SECRET","b":"same"}`, `{"TOP-NAME":"changed","b":"same"}`, `true`, `{}`, `{}`, `["TOP-NAME"]`},
		{`{"a":[{"k":"a"},{"k":"b"},{"PATHSECRET":"v1"}]}`, `{"a":[{"k":"a"},{"k":"b"},{"PATHSECRET":"v2"}]}`,
			`{"a":[true,false]}`, `{"a":[true,false]}`, `{"a":[false,{"UNKNAME":true}]}`, `["a",2,"PATHSECRET"]`},
		{`{"a":["x"]}`, `{"a":["y"]}`, `{"a":[true]}`, `{"a":[true]}`, `{}`, `["a",-1]`},
		{`{"a":[{"K":"v"}]}`, `{"a":[{"K":"w"}]}`, `{"a":[true]}`, `{"a":[true]}`, `{}`, `["a",0.5,"K"]`},
	} {
		f.Add(seed[0], seed[1], seed[2], seed[3], seed[4], seed[5])
	}
	path, err := unit.ParsePath("a/b")
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, before, after, beforeMarks, afterMarks, unknown, steps string) {
		for _, s := range []string{before, after, beforeMarks, afterMarks, unknown, steps} {
			if !jsontext.Value(s).IsValid() {
				return
			}
		}
		raw := []byte(markedPlan{before, after, beforeMarks, afterMarks, unknown, steps}.doc())
		u, err := plan.Read(path, raw, plan.DataHolding{})
		if err != nil {
			return
		}

		assertMasksExactly(t, raw, u)
		assertAttributesExact(t, raw, u)
		again, err := plan.Read(path, u.Masked, plan.DataHolding{})
		if err != nil {
			t.Fatalf("Read(its own masked copy) error = %v\nmasked: %s", err, u.Masked)
		}
		if !bytes.Equal(again.Masked, u.Masked) {
			t.Errorf("masking again changed the masked copy:\nonce  %s\ntwice %s", u.Masked, again.Masked)
		}
		if diff := factsDiffer(t, raw, u, again); diff != "" {
			t.Errorf("%s\nplan:   %s\nmasked: %s", diff, raw, u.Masked)
		}
	})
}

// markedPlan is a resource's before and after, the marks of each, its
// unknown marks, and a path into it, each as JSON.
type markedPlan struct {
	before, after, beforeMarks, afterMarks, unknown, steps string
}

// doc is a plan that updates terraform_data.c from before, marked
// beforeMarks, to after, marked afterMarks, with unknown its unknown marks
// and steps a path into it, forcing the replacement and read by the
// configuration. It drifted to before from after. Its prior state holds
// before and its planned values after, each marked as the other side is, so
// a copy may lack marks its side has, and mark what it doesn't. It
// destroys terraform_data.d, which held before. Its output changes, and its
// outputs planned and prior, hold values of their own, one marked
// afterMarks.
func (m markedPlan) doc() string {
	before, after, beforeMarks, afterMarks, unknown, steps := m.before, m.after, m.beforeMarks, m.afterMarks, m.unknown, m.steps
	resource := func(name, change string) string {
		return `{"address":"terraform_data.` + name + `","mode":"managed","type":"terraform_data","name":"` + name +
			`","change":` + change + `}`
	}
	values := func(name, values, marks string) string {
		return `{"address":"terraform_data.` + name + `","mode":"managed","type":"terraform_data","name":"` + name +
			`","values":` + values + `,"sensitive_values":` + marks + `}`
	}
	outputs := `{"o":{"sensitive":true,"value":"output-value"},"p":{"sensitive":false,"value":"public-value"}}`
	return `{"format_version":"1.2","resource_changes":[` +
		resource("c", `{"actions":["update"],"before":`+before+`,"after":`+after+`,"after_unknown":`+unknown+
			`,"before_sensitive":`+beforeMarks+`,"after_sensitive":`+afterMarks+`,"replace_paths":[`+steps+`]}`) + `,` +
		resource("d", `{"actions":["delete"],"before":`+before+`,"after":null,`+
			`"after_unknown":{},"before_sensitive":`+beforeMarks+`,"after_sensitive":false}`) + `],` +
		`"resource_drift":[` +
		resource("c", `{"actions":["update"],"before":`+after+`,"after":`+before+`,"after_unknown":{}`+
			`,"before_sensitive":`+afterMarks+`,"after_sensitive":`+beforeMarks+`}`) + `],` +
		`"relevant_attributes":[{"resource":"terraform_data.c","attribute":` + steps + `}],` +
		`"output_changes":{"o":{"actions":["create"],"before":null,"after":"output-value",` +
		`"after_unknown":false,"before_sensitive":false,"after_sensitive":` + afterMarks + `}},` +
		`"planned_values":{"outputs":` + outputs + `,"root_module":{"resources":[` + values("c", after, beforeMarks) + `]}},` +
		`"prior_state":{"format_version":"1.0","values":{"outputs":` + outputs + `,"root_module":{"resources":[` +
		values("c", before, afterMarks) + `,` + values("d", before, beforeMarks) + `]}}}}`
}
