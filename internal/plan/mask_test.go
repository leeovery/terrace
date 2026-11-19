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

			assertAttributesExact(t, raw, u)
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

// A path into a resource is masked past a part any copy of it hides, never
// at the attribute it starts at: OpenTofu marks attributes, never a
// resource's object.
func TestMaskedMasksAPathPastAPartAnyCopyHides(t *testing.T) {
	change := func(deposed, marks string) string {
		return `{"address": "terraform_data.x", "mode": "managed", "type": "terraform_data", "name": "x",` + deposed + `
			"change": {"actions": ["delete", "create"], "before": {"input": {"PATHKEY-SECRET": "a"}},
				"after": {"input": {"PATHKEY-SECRET": "b"}}, "after_unknown": {},
				"before_sensitive": ` + marks + `, "after_sensitive": ` + marks + `,
				"replace_paths": [["input", "PATHKEY-SECRET"]]}}`
	}
	reads := `"relevant_attributes": [{"resource": "terraform_data.x", "attribute": ["input", "PATHKEY-SECRET"]}]`
	tests := []struct {
		name string
		doc  string
	}{
		{"an attribute its change marks", `{"format_version": "1.2", "resource_changes": [` +
			change("", `{"input": true}`) + `], ` + reads + `}`},
		{"a resource its change marks whole", `{"format_version": "1.2", "resource_changes": [` +
			change("", `true`) + `], ` + reads + `}`},
		{"an attribute a deposed object of it leaves unmarked", `{"format_version": "1.2", "resource_changes": [` +
			change("", `{"input": true}`) + `, ` + change(`"deposed": "abcd1234",`, `{}`) + `], ` + reads + `}`},
		{"an attribute only its prior state marks", `{"format_version": "1.2", "resource_changes": [` +
			change("", `{}`) + `], "prior_state": {"format_version": "1.0", "values": {"root_module": {"resources": [
				{"address": "terraform_data.x", "mode": "managed", "type": "terraform_data", "name": "x",
				"values": {"input": {"PATHKEY-SECRET": "a"}}, "sensitive_values": {"input": true}}]}}}, ` + reads + `}`},
	}
	paths := []struct {
		name  string
		steps []string
	}{
		{"forcing the replacement", []string{"resource_changes", "0", "change", "replace_paths", "0"}},
		{"the configuration reads", []string{"relevant_attributes", "0", "attribute"}},
	}
	for _, tt := range tests {
		for _, p := range paths {
			t.Run(tt.name+", "+p.name, func(t *testing.T) {
				u := read(t, []byte(tt.doc), plan.DataHolding{})

				if got, want := at(t, u.Masked, p.steps...), []any{"input", plan.Masked}; !reflect.DeepEqual(got, want) {
					t.Errorf("masked %v = %v, want %v", p.steps, got, want)
				}
			})
		}
	}
}

func TestMaskedMasksAPathIntoADataSourcePastAPartItsValuesHide(t *testing.T) {
	doc := `{"format_version": "1.2",
		"prior_state": {"format_version": "1.0", "values": {"root_module": {"resources": [
			{"address": "data.terraform_remote_state.d", "mode": "data", "type": "terraform_remote_state", "name": "d",
			"values": {"defaults": {"STEPKEY-SECRET": "v"}}, "sensitive_values": {"defaults": true}}]}}},
		"relevant_attributes": [{"resource": "data.terraform_remote_state.d", "attribute": ["defaults", "STEPKEY-SECRET"]}]}`

	u := read(t, []byte(doc), plan.DataHolding{})

	if got, want := at(t, u.Masked, "relevant_attributes", "0", "attribute"), []any{"defaults", plan.Masked}; !reflect.DeepEqual(got, want) {
		t.Errorf("masked path = %v, want %v", got, want)
	}
}

// Every copy of a value is hidden where any copy marks it: a value made
// sensitive or no longer, unchanged, in the prior state and the planned
// values alike; a value whose planned copy lacks the marks the provider's
// schema gives its change, and a change whose copy marks what it doesn't;
// and a drift its change marks. A part whose marks don't fit it is hidden
// whole, with every name under it, in its value, what's known after apply
// and the paths into it, and marks keep no name of a part the value lacks.
func TestMaskedHidesEveryCopyOfAValueWhereAnyCopyMarksIt(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		secrets []string
	}{
		{"a value made sensitive, in the prior state", "tofu/made-sensitive-trigger.json", []string{firstSecret}},
		{"a value no longer sensitive, in the planned values", "tofu/made-plain-trigger.json", []string{firstSecret}},
		{"a data source read during apply, in the planned values", "review/deferred-data.json", []string{"TLSKEYSECRET-1"}},
		{"a data source read during apply in a check, in the planned values", "review/check-data.json",
			[]string{"CHECKBASE-ONE"}},
		{"a deferred data source's sensitive setting, in the planned values", "review/helm-deferred.json",
			[]string{"HELMLATER-a", "HELMNOW-ONE"}},
		{"a list's element in a replacement's planned values", "review/webhook.json",
			[]string{"WEBHOOKSECRET-1", "https://hook.example.com/in"}},
		{"a nested block's in a replacement's planned values", "review/replace-nested.json", []string{"NESTEDPW-TWO"}},
		{"a change where only its planned copy marks it", "review/copy-marks.json", []string{"P5-SECRET"}},
		{"an output's prior copy, which holds its after", "review/prior-output-after.json", []string{"P4-NEW-SECRET"}},
		{"a name in marks under a part the value lacks", "review/names-under-absent.json",
			[]string{"P6-NAMELEAK", "OLD-SECRET-KEY"}},
		{"a drift its change marks", "review/drift-made-sensitive.json", []string{"DRIFTSECRET-9"}},
		{"a name in a path past a list of another length", "review/pathmisfit.json", []string{"PATHSECRET-3"}},
		{"a name in what's known after apply under a list of another length", "review/unkmisfit.json",
			[]string{"UNKNAME-5"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := readFile(t, tt.fixture, plan.DataHolding{})

			for _, s := range tt.secrets {
				assertAbsent(t, u, s)
			}
		})
	}
}

// An output's prior copy holds its after where that's known, its before
// where it isn't, so every copy of an output is hidden along both sides'
// marks, each where it fits the copy's value; and shows what neither hides.
func TestMaskedHidesAnOutputsCopiesAlongBothSidesMarks(t *testing.T) {
	tests := []struct {
		name                    string
		before, after           string
		beforeMarks, afterMarks string
		unknown, planned, prior string
		wantPlanned, wantPrior  any
	}{
		{
			name:   "made sensitive",
			before: `{"pw": "OLD-OUTPUT-SECRET", "open": "a"}`, after: `{"pw": "NEW-OUTPUT-SECRET", "open": "b"}`,
			beforeMarks: `false`, afterMarks: `{"pw": true}`, unknown: `false`,
			planned: `{"pw": "NEW-OUTPUT-SECRET", "open": "b"}`, prior: `{"pw": "NEW-OUTPUT-SECRET", "open": "b"}`,
			wantPlanned: map[string]any{"pw": plan.Masked, "open": "b"},
			wantPrior:   map[string]any{"pw": plan.Masked, "open": "b"},
		},
		{
			name:   "no longer sensitive",
			before: `{"pw": "OLD-OUTPUT-SECRET", "open": "a"}`, after: `{"pw": "NEW-OUTPUT-SECRET", "open": "b"}`,
			beforeMarks: `{"pw": true}`, afterMarks: `false`, unknown: `false`,
			planned: `{"pw": "NEW-OUTPUT-SECRET", "open": "b"}`, prior: `{"pw": "NEW-OUTPUT-SECRET", "open": "b"}`,
			wantPlanned: map[string]any{"pw": plan.Masked, "open": "b"},
			wantPrior:   map[string]any{"pw": plan.Masked, "open": "b"},
		},
		{
			name:   "a list grown, its before's marks fitting no copy",
			before: `["a", "OLD-OUTPUT-SECRET"]`, after: `["a", "NEW-OUTPUT-SECRET", "b"]`,
			beforeMarks: `[false, true]`, afterMarks: `[false, true, false]`, unknown: `false`,
			planned: `["a", "NEW-OUTPUT-SECRET", "b"]`, prior: `["a", "NEW-OUTPUT-SECRET", "b"]`,
			wantPlanned: []any{"a", plan.Masked, "b"},
			wantPrior:   []any{"a", plan.Masked, "b"},
		},
		{
			name:   "its after unknown, the prior copy holding its before",
			before: `{"pw": "OLD-OUTPUT-SECRET", "open": "a"}`, after: `null`,
			beforeMarks: `{"pw": true}`, afterMarks: `false`, unknown: `true`,
			planned: `null`, prior: `{"pw": "OLD-OUTPUT-SECRET", "open": "a"}`,
			wantPlanned: nil,
			wantPrior:   map[string]any{"pw": plan.Masked, "open": "a"},
		},
		{
			name:   "a list grown, its after in part unknown, its after's marks fitting no prior copy",
			before: `["a", "OLD-OUTPUT-SECRET"]`, after: `["b", null, "c"]`,
			beforeMarks: `[false, true]`, afterMarks: `[false, true, false]`, unknown: `[false, true, false]`,
			planned: `["b", null, "c"]`, prior: `["a", "OLD-OUTPUT-SECRET"]`,
			wantPlanned: []any{"b", nil, "c"},
			wantPrior:   []any{"a", plan.Masked},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := `{"format_version": "1.2",
				"output_changes": {"o": {"actions": ["update"], "before": ` + tt.before + `, "after": ` + tt.after + `,
					"after_unknown": ` + tt.unknown + `, "before_sensitive": ` + tt.beforeMarks + `,
					"after_sensitive": ` + tt.afterMarks + `}},
				"planned_values": {"outputs": {"o": {"sensitive": false, "value": ` + tt.planned + `}}},
				"prior_state": {"format_version": "1.0", "values": {"outputs": {"o": {"sensitive": false,
					"value": ` + tt.prior + `}}}}}`

			u := read(t, []byte(doc), plan.DataHolding{})

			assertAbsent(t, u, "OUTPUT-SECRET")
			if got := at(t, u.Masked, "planned_values", "outputs", "o", "value"); !reflect.DeepEqual(got, tt.wantPlanned) {
				t.Errorf("masked planned o = %v, want %v", got, tt.wantPlanned)
			}
			if got := at(t, u.Masked, "prior_state", "values", "outputs", "o", "value"); !reflect.DeepEqual(got, tt.wantPrior) {
				t.Errorf("masked prior o = %v, want %v", got, tt.wantPrior)
			}
		})
	}
}

// An output's change is hidden both sides where its prior copy, which may
// hold either, is sensitive.
func TestMaskedHidesAnOutputChangeWhereItsPriorCopyIsSensitive(t *testing.T) {
	doc := `{"format_version": "1.2",
		"output_changes": {"o": {"actions": ["update"], "before": "OLD-OUTPUT-SECRET", "after": "NEW-OUTPUT-SECRET",
			"after_unknown": false, "before_sensitive": false, "after_sensitive": false}},
		"prior_state": {"format_version": "1.0", "values": {"outputs": {"o": {"sensitive": true,
			"value": "NEW-OUTPUT-SECRET"}}}}}`

	u := read(t, []byte(doc), plan.DataHolding{})

	assertAbsent(t, u, "OUTPUT-SECRET")
}

// A change is hidden where a copy of it marks it, though the change
// doesn't, in its attributes too.
func TestReadHidesAChangeWhereACopyOfItMarksIt(t *testing.T) {
	u := readFile(t, "review/copy-marks.json", plan.DataHolding{})

	a := attribute(t, change(t, u, "acme_thing.r"), "a")

	if want := `["x","(sensitive)"]`; string(a.After) != want {
		t.Errorf("a After = %s, want %s", a.After, want)
	}
}

// A drift is hidden where its change will mark it, whatever marks of its
// own it carries.
func TestMaskedHidesADriftWhereItsChangeMarksIt(t *testing.T) {
	tests := []struct {
		name  string
		marks string
	}{
		{"marks of the drift's own that mark nothing", `{"tags": {}}`},
		{"no marks of the drift's own", `false`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resource := `"address": "aws_s3_bucket.b", "mode": "managed", "type": "aws_s3_bucket", "name": "b"`
			doc := `{"format_version": "1.2",
				"resource_drift": [{` + resource + `, "change": {"actions": ["update"],
					"before": {"tags": {"owner": "OLD-OWNER"}}, "after": {"tags": {"owner": "DRIFTSECRET-9"}},
					"after_unknown": {}, "before_sensitive": ` + tt.marks + `, "after_sensitive": ` + tt.marks + `}}],
				"resource_changes": [{` + resource + `, "change": {"actions": ["update"],
					"before": {"tags": {"owner": "DRIFTSECRET-9"}}, "after": {"tags": {"owner": "DRIFTSECRET-9"}},
					"after_unknown": {}, "before_sensitive": {"tags": {}}, "after_sensitive": {"tags": {"owner": true}}}}]}`

			u := read(t, []byte(doc), plan.DataHolding{})

			assertAbsent(t, u, "DRIFTSECRET-9")
		})
	}
}

// A resource marked whole has each attribute marked, sensitive in what Read
// gives, its name kept.
func TestReadMarksEachAttributeOfAResourceMarkedWhole(t *testing.T) {
	u := readFile(t, "review/toplevel.json", plan.DataHolding{})

	got := at(t, u.Masked, "resource_changes", "0", "change", "before")

	if want := map[string]any{"TOPNAME-1": plan.Masked, "b": plan.Masked}; !reflect.DeepEqual(got, want) {
		t.Errorf("masked before = %v, want %v", got, want)
	}
	for _, name := range []string{"TOPNAME-1", "b"} {
		if a := attribute(t, change(t, u, "terraform_data.x"), name); !a.Sensitive {
			t.Errorf("%s = %+v, want it sensitive", name, a)
		}
	}
}

// An attribute known only after apply, of a resource marked whole, is
// marked too, with no name its unknown marks hold under it.
func TestReadMarksAnUnknownAttributeOfAResourceMarkedWhole(t *testing.T) {
	doc := `{"format_version": "1.2", "resource_changes": [{
		"address": "terraform_data.x", "mode": "managed", "type": "terraform_data", "name": "x",
		"change": {"actions": ["create"], "before": null, "after": {"input": "SHOWN-SECRET"},
			"after_unknown": {"tags": {"UNKNOWN-NAME": true}},
			"before_sensitive": false, "after_sensitive": true}
	}]}`

	u := read(t, []byte(doc), plan.DataHolding{})

	if a := attribute(t, change(t, u, "terraform_data.x"), "tags"); !a.Sensitive || !a.KnownAfterApply {
		t.Errorf("tags = %+v, want it sensitive and known only after apply", a)
	}
	assertAbsent(t, u, "UNKNOWN-NAME")
	assertAbsent(t, u, "SHOWN-SECRET")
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
