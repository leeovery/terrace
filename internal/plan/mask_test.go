package plan_test

import (
	"bytes"
	"encoding/json/v2"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/plan"
)

// fixtures are every plan in testdata Read reads: all but the plans that
// failed.
func fixtures(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, pattern := range []string{"*.json", "demo/*.json", "tofu/*.json", "review/*.json"} {
		matches, err := filepath.Glob(filepath.Join("testdata", pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range matches {
			rel, err := filepath.Rel("testdata", m)
			if err != nil {
				t.Fatal(err)
			}
			names = append(names, rel)
		}
	}
	if len(names) == 0 {
		t.Fatal("no fixtures in testdata")
	}
	return names
}

// Every value, its marks and its unknown marks read in the masked copy as
// the marks say: hidden where they hide it, as it was where they don't.
func TestMaskedMasksExactlyWhatTheMarksHide(t *testing.T) {
	for _, name := range fixtures(t) {
		t.Run(name, func(t *testing.T) {
			raw := readFixture(t, name)

			u := read(t, raw, plan.DataHolding{})

			assertMasksExactly(t, raw, u)
		})
	}
}

// No attribute holds what the marks hide, but where a value shows it
// unmarked too, as OpenTofu prints it.
func TestMaskedHoldsNoSensitiveValue(t *testing.T) {
	for _, name := range fixtures(t) {
		t.Run(name, func(t *testing.T) {
			raw := readFixture(t, name)

			u := read(t, raw, plan.DataHolding{})

			assertHoldsNoHiddenValue(t, raw, u)
		})
	}
}

// Every output loses its type, which names an object's members, as a
// sensitive key does, and which nothing reads.
func TestMaskedDropsEveryOutputsType(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		path    []string
	}{
		{"an output that isn't sensitive, keyed by a copied sensitive value", "tofu/copied-key.json",
			[]string{"planned_values", "outputs", "o", "type"}},
		{"a sensitive output, planned", "tofu/outtype.json", []string{"planned_values", "outputs", "creds", "type"}},
		{"a sensitive output, in the prior state", "tofu/outtype.json",
			[]string{"prior_state", "values", "outputs", "creds", "type"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := readFile(t, tt.fixture, plan.DataHolding{})

			if got := at(t, u.Masked, tt.path...); got != nil {
				t.Errorf("masked %v = %v, want none", tt.path, got)
			}
		})
	}
}

func TestMaskedWritesWhetherAnyOfAHiddenPartIsKnownOnlyAfterApply(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		want    bool
	}{
		{"a sensitive key, its value unknown", "tofu/unkkey.json", true},
		{"a sensitive map, all of it known", "tofu/mapkey.json", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := readFile(t, tt.fixture, plan.DataHolding{})

			if got := at(t, u.Masked, "resource_changes", "0", "change", "after_unknown", "input"); got != tt.want {
				t.Errorf("masked after_unknown input = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestMaskedMasksAPathPastAPartTheMarksHide(t *testing.T) {
	doc := `{"format_version": "1.2", "resource_changes": [{
		"address": "terraform_data.x", "mode": "managed", "type": "terraform_data", "name": "x",
		"change": {"actions": ["delete", "create"], "before": {"input": {"MAPKEY-SECRET": "a"}},
			"after": {"input": {"MAPKEY-SECRET": "b"}}, "after_unknown": {},
			"before_sensitive": {"input": true}, "after_sensitive": {"input": true},
			"replace_paths": [["input", "MAPKEY-SECRET"]]}
	}],
	"relevant_attributes": [{"resource": "terraform_data.x", "attribute": ["input", "MAPKEY-SECRET"]}]}`
	tests := []struct {
		name string
		path []string
	}{
		{"one forcing the replacement", []string{"resource_changes", "0", "change", "replace_paths", "0"}},
		{"one the configuration reads", []string{"relevant_attributes", "0", "attribute"}},
	}
	u := read(t, []byte(doc), plan.DataHolding{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, want := at(t, u.Masked, tt.path...), []any{"input", plan.Masked}; !reflect.DeepEqual(got, want) {
				t.Errorf("masked %v = %v, want %v", tt.path, got, want)
			}
		})
	}
}

func TestMaskedReadsEachSensitiveValueAsMasked(t *testing.T) {
	tests := []struct {
		name string
		path []string
	}{
		{"an output change's before", []string{"output_changes", "secret", "before"}},
		{"an output change's after", []string{"output_changes", "secret", "after"}},
		{"a planned output", []string{"planned_values", "outputs", "secret", "value"}},
		{"an output in the prior state", []string{"prior_state", "values", "outputs", "secret", "value"}},
	}
	u := readFile(t, "tofu/sensitive.json", plan.DataHolding{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := at(t, u.Masked, tt.path...); got != plan.Masked {
				t.Errorf("masked %v = %v, want %q", tt.path, got, plan.Masked)
			}
		})
	}
}

func TestMaskedKeepsWhatIsntSensitiveBesideIt(t *testing.T) {
	u := readFile(t, "tofu/sensitive.json", plan.DataHolding{})

	got := at(t, u.Masked, "resource_changes", "0", "change", "after", "input")

	want := map[string]any{
		"list": []any{plan.Masked, "public"},
		"obj":  map[string]any{"key": plan.Masked, "open": "visible"},
		"set":  plan.Masked,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("masked terraform_data.nested input = %v, want %v", got, want)
	}
}

func TestMaskedDropsWhatOpenTofuDoesntMark(t *testing.T) {
	doc := `{
		"format_version": "1.2",
		"variables": {"password": {"value": "VARIABLE-SECRET"}},
		"configuration": {"root_module": {"resources": [{"expressions": {"password": {"constant_value": "LITERAL-SECRET"}}}]}},
		"checks": [{"instances": [{"problems": [{"message": "CHECK-SECRET"}]}]}],
		"a_part_to_come": "FUTURE-SECRET",
		"resource_changes": [{
			"address": "aws_db_instance.main", "mode": "managed", "type": "aws_db_instance", "name": "main",
			"change": {
				"actions": ["create"], "before": null, "after": {"identifier": "acme"},
				"after_unknown": {}, "before_sensitive": false, "after_sensitive": {},
				"generated_config": "password = \"GENERATED-SECRET\"",
				"a_field_to_come": "FIELD-SECRET"
			}
		}]
	}`

	u := read(t, []byte(doc), plan.DataHolding{})

	for _, s := range []string{"VARIABLE-SECRET", "LITERAL-SECRET", "CHECK-SECRET", "FUTURE-SECRET", "GENERATED-SECRET", "FIELD-SECRET"} {
		assertAbsent(t, u, s)
	}
	if got := at(t, u.Masked, "resource_changes"); got == nil {
		t.Errorf("masked plan dropped its resource changes:\n%s", u.Masked)
	}
}

func TestMaskedMasksWholeAValueItsMarksDontFit(t *testing.T) {
	tests := []struct {
		name   string
		before string
		marks  string
	}{
		{"marks of an object on a string", `{"input": "SHAPE-SECRET"}`, `{"input": {"key": true}}`},
		{"marks of a list on a string", `{"input": "SHAPE-SECRET"}`, `{"input": [true]}`},
		{"marks of a list of another length", `{"input": ["public", "SHAPE-SECRET"]}`, `{"input": [true]}`},
		{"marks of a list on an object", `{"input": {"key": "SHAPE-SECRET"}}`, `{"input": [true]}`},
		{"marks that are no mark", `{"input": "SHAPE-SECRET"}`, `{"input": "true"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := `{"format_version": "1.2", "resource_changes": [{
				"address": "terraform_data.x", "mode": "managed", "type": "terraform_data", "name": "x",
				"change": {"actions": ["delete"], "before": ` + tt.before + `, "after": null,
					"after_unknown": {}, "before_sensitive": ` + tt.marks + `, "after_sensitive": false}
			}]}`

			u := read(t, []byte(doc), plan.DataHolding{})

			assertAbsent(t, u, "SHAPE-SECRET")
		})
	}
}

// destroyDoc is a plan destroying terraform_data.x, which held before,
// marked by marks, and terraform_data.y, which held other, unmarked.
func destroyDoc(before, marks, other string) string {
	resource := func(name, before, marks string) string {
		return `{"address": "terraform_data.` + name + `", "mode": "managed", "type": "terraform_data", "name": "` + name + `",
			"change": {"actions": ["delete"], "before": ` + before + `, "after": null,
				"after_unknown": {}, "before_sensitive": ` + marks + `, "after_sensitive": false}}`
	}
	return `{"format_version": "1.2", "resource_changes": [` +
		resource("x", before, marks) + `, ` + resource("y", other, `{}`) + `]}`
}

// Marks that mark nothing hide nothing, whatever their shape: OpenTofu
// marks an unknown list or map so.
func TestMaskedKeepsAValueItsMarksMarkNothingIn(t *testing.T) {
	tests := []struct {
		name   string
		before string
		marks  string
	}{
		{"marks of a list on a string", `{"input": "plain-value"}`, `{"input": []}`},
		{"marks of an object on a string", `{"input": "plain-value"}`, `{"input": {}}`},
		{"marks of a shorter list", `{"input": ["plain-value", "other-value"]}`, `{"input": [false]}`},
		{"marks of a map on a list", `{"input": ["plain-value"]}`, `{"input": {"k": false}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := read(t, []byte(destroyDoc(tt.before, tt.marks, `{}`)), plan.DataHolding{})

			if got, want := at(t, u.Masked, "resource_changes", "0", "change", "before"), at(t, []byte(tt.before)); !reflect.DeepEqual(got, want) {
				t.Errorf("masked before = %v, want %v as it was", got, want)
			}
		})
	}
}

func TestMaskedKeepsAPlanWithNothingSensitiveAsItWas(t *testing.T) {
	for _, name := range fixtures(t) {
		raw := readFixture(t, name)
		if marksAnything(decode(t, raw)) {
			continue
		}
		t.Run(name, func(t *testing.T) {
			u := read(t, raw, plan.DataHolding{})

			want, got := decode(t, raw), decode(t, u.Masked)
			delete(want, "variables")
			delete(want, "configuration")
			dropOutputTypes(want)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("masked %s differs beyond its variables, configuration and outputs' types:\ngot keys %q\nwant keys %q\n%s",
					name, slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)), u.Masked)
			}
		})
	}
}

// dropOutputTypes deletes the type of each output the decoded plan holds,
// planned and in its prior state.
func dropOutputTypes(plan map[string]any) {
	for _, path := range [][]any{{"planned_values", "outputs"}, {"prior_state", "values", "outputs"}} {
		outputs, _ := walkPath(plan, path).(map[string]any)
		for _, o := range outputs {
			if o, ok := o.(map[string]any); ok {
				delete(o, "type")
			}
		}
	}
}

// marksAnything reports whether the plan v marks any part of a value
// sensitive: a true under a member whose name ends "sensitive" or
// "sensitive_values".
func marksAnything(v any) bool {
	switch v := v.(type) {
	case map[string]any:
		for name, sub := range v {
			if strings.HasSuffix(name, "sensitive") || name == "sensitive_values" {
				if slices.Contains(leavesOfMarks(sub), true) {
					return true
				}
				continue
			}
			if marksAnything(sub) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(v, marksAnything)
	}
	return false
}

// leavesOfMarks are the booleans marks hold at any depth.
func leavesOfMarks(mk any) []bool {
	switch mk := mk.(type) {
	case bool:
		return []bool{mk}
	case map[string]any:
		var out []bool
		for _, sub := range mk {
			out = append(out, leavesOfMarks(sub)...)
		}
		return out
	case []any:
		var out []bool
		for _, sub := range mk {
			out = append(out, leavesOfMarks(sub)...)
		}
		return out
	}
	return nil
}

func decode(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestMaskingTheMaskedChangesNothing(t *testing.T) {
	for _, name := range fixtures(t) {
		t.Run(name, func(t *testing.T) {
			once := readFile(t, name, plan.DataHolding{})

			twice := read(t, once.Masked, plan.DataHolding{})

			if !bytes.Equal(twice.Masked, once.Masked) {
				t.Errorf("masking %s again changed it:\nonce  %s\ntwice %s", name, once.Masked, twice.Masked)
			}
		})
	}
}
