package plan_test

import (
	"bytes"
	"encoding/json/v2"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/plan"
)

// fixtures are every plan in testdata.
func fixtures(t *testing.T) []string {
	t.Helper()
	var names []string
	for _, pattern := range []string{"*.json", "demo/*.json", "tofu/*.json"} {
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

func TestMaskedHoldsNoSensitiveValue(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		secrets []string
	}{
		{"nested in lists, objects and sets, whole, in outputs and variables, and copied unmarked by the provider",
			"tofu/sensitive.json", []string{firstSecret, secondSecret}},
		{"in a sensitive output that changes", "tofu/outputs.json", []string{firstSecret, secondSecret}},
		{"in drift, the prior state and the planned values", "drift-update.json",
			[]string{"CONFIG-PASSWORD-1", "OUTSIDE-PASSWORD-2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := readFixture(t, tt.fixture)
			for _, s := range tt.secrets {
				if !bytes.Contains(raw, []byte(s)) {
					t.Fatalf("%s doesn't plant %q", tt.fixture, s)
				}
			}

			u := read(t, raw, plan.DataHolding{})

			for _, s := range tt.secrets {
				assertAbsent(t, u, s)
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
		{"marks of a list of another length", `{"input": ["SHAPE-SECRET", "x"]}`, `{"input": [true]}`},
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

func TestMaskedKeepsAPlanWithNothingSensitiveAsItWas(t *testing.T) {
	for _, name := range fixtures(t) {
		if slices.Contains([]string{"tofu/sensitive.json", "tofu/outputs.json", "drift-update.json"}, name) {
			continue
		}
		t.Run(name, func(t *testing.T) {
			raw := readFixture(t, name)
			u := read(t, raw, plan.DataHolding{})

			want, got := decode(t, raw), decode(t, u.Masked)
			delete(want, "variables")
			delete(want, "configuration")
			if !reflect.DeepEqual(got, want) {
				t.Errorf("masked %s differs beyond its variables and configuration:\ngot keys %q\nwant keys %q\n%s",
					name, slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)), u.Masked)
			}
		})
	}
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
