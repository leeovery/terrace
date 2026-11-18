package plan_test

import (
	"bytes"
	"encoding/json/v2"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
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

func TestMaskedHoldsNoSensitiveValue(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		secrets []string
	}{
		{"nested in lists, objects and sets, whole, in outputs and variables, and copied unmarked by the provider",
			"tofu/sensitive.json", []string{firstSecret, secondSecret}},
		{"in a sensitive output that changes", "tofu/outputs.json", []string{firstSecret, secondSecret}},
		{"in drift, the prior state and the planned values", "drift-update.json", []string{"CONFIG-PASSWORD-1"}},
		{"a sensitive map's keys and values", "tofu/mapkey.json",
			[]string{"MAPKEY-USER-ONE", "MAPKEY-PASS-ONE", "MAPKEY-USER-TWO", "MAPKEY-PASS-TWO"}},
		{"a key from a sensitive variable", "tofu/conskey.json", []string{"CONSKEY-ONE", "CONSKEY-TWO"}},
		{"a sensitive key whose value is known after apply", "tofu/unkkey.json", []string{"UNKKEY-ONE", "UNKKEY-TWO"}},
		{"a key in a sensitive output's type", "tofu/outtype.json", []string{"OUTTYPE-ONE", "OUTTYPE-TWO"}},
		{"a deposed object's", "tofu/deposed.json", []string{"DEPOSED-SECRET-1"}},
		{"deep in child modules, and copied unmarked", "review/over.json", []string{"DEEPSECRETd4", "DEEPSECRETd5"}},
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

// A sensitive for_each key stands in its resource's address, which
// OpenTofu prints as it is; anywhere else it's hidden.
func TestMaskedHoldsASensitiveKeyOnlyInAnAddress(t *testing.T) {
	u := readFile(t, "review/keys.json", plan.DataHolding{})

	var tree any
	if err := json.Unmarshal(u.Masked, &tree); err != nil {
		t.Fatal(err)
	}
	for _, p := range pathsHolding(tree, "KEYSECRETk1", "") {
		if step := p[strings.LastIndex(p, ".")+1:]; step != "address" && step != "index" {
			t.Errorf("the masked plan holds the key at %s", p)
		}
	}
}

// pathsHolding are the paths in v of each string and member's name that
// holds s, from at.
func pathsHolding(v any, s, at string) []string {
	var out []string
	switch v := v.(type) {
	case string:
		if strings.Contains(v, s) {
			out = append(out, at)
		}
	case map[string]any:
		for name, sub := range v {
			if strings.Contains(name, s) {
				out = append(out, at+"."+name)
			}
			out = append(out, pathsHolding(sub, s, at+"."+name)...)
		}
	case []any:
		for i, sub := range v {
			out = append(out, pathsHolding(sub, s, at+"."+strconv.Itoa(i))...)
		}
	}
	return out
}

// Numbers, booleans and short strings OpenTofu hides in one place show
// where it shows them: a number is never a secret alone.
func TestMaskedShowsAValueEqualToAHiddenNumber(t *testing.T) {
	u := readFile(t, "overmask.json", plan.DataHolding{})

	a := attribute(t, change(t, u, "aws_security_group_rule.db"), "from_port")

	if a.Sensitive || string(a.Before) != "5432" || string(a.After) != "0" {
		t.Errorf("from_port = %+v, %s → %s, want 5432 → 0", a, a.Before, a.After)
	}
	if got := at(t, u.Masked, "resource_changes", "0", "change", "before", "secret_string"); got != plan.Masked {
		t.Errorf("masked secret_string = %v, want %q", got, plan.Masked)
	}
}

func TestMaskedHidesWholeAValueEqualToAHiddenOne(t *testing.T) {
	tests := []struct {
		name string
		path []string
	}{
		{"an object equal to a sensitive output, a resource whole",
			[]string{"resource_changes", "0", "change", "before"}},
		{"a string equal to a sensitive one, in a list", []string{"resource_changes", "4", "change", "before", "input", "0", "secret"}},
	}
	u := readFile(t, "review/over.json", plan.DataHolding{})
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := at(t, u.Masked, tt.path...); got != plan.Masked {
				t.Errorf("masked %v = %v, want %q", tt.path, got, plan.Masked)
			}
		})
	}
}

func TestMaskedHidesAnObjectWithASecretMemberName(t *testing.T) {
	u := readFile(t, "tofu/conskey.json", plan.DataHolding{})

	if got := at(t, u.Masked, "prior_state", "values", "root_module", "resources", "0", "values", "output"); got != plan.Masked {
		t.Errorf("masked terraform_data.c's output = %v, want %q", got, plan.Masked)
	}
}

func TestMaskedDropsASensitiveOutputsType(t *testing.T) {
	u := readFile(t, "tofu/outtype.json", plan.DataHolding{})

	for _, path := range [][]string{
		{"planned_values", "outputs", "creds", "type"},
		{"prior_state", "values", "outputs", "creds", "type"},
	} {
		if got := at(t, u.Masked, path...); got != nil {
			t.Errorf("masked %v = %v, want none", path, got)
		}
	}
}

func TestMaskedWritesTrueForEachHiddenPartOfWhatsKnownAfterApply(t *testing.T) {
	u := readFile(t, "tofu/unkkey.json", plan.DataHolding{})

	if got := at(t, u.Masked, "resource_changes", "0", "change", "after_unknown", "input"); got != true {
		t.Errorf("masked terraform_data.c after_unknown input = %v, want true", got)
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
			if !reflect.DeepEqual(got, want) {
				t.Errorf("masked %s differs beyond its variables and configuration:\ngot keys %q\nwant keys %q\n%s",
					name, slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)), u.Masked)
			}
		})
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
