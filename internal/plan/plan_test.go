package plan_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/seam"
)

// changeLine is a change as "kind address", with its deposed key, where a
// move takes it from, and an import beside another kind.
func changeLine(c seam.Change) string {
	line := string(c.Kind) + " " + c.Address
	if c.Deposed != "" {
		line += " (deposed " + c.Deposed + ")"
	}
	if c.From != "" {
		line += " from " + c.From
	}
	if c.Imports && c.Kind != seam.ChangeKindImport {
		line += " + import"
	}
	return line
}

func changeLines(changes []seam.Change) []string {
	var out []string
	for _, c := range changes {
		out = append(out, changeLine(c))
	}
	return out
}

func TestReadChangesByKind(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		want    []string
	}{
		{"a replacement, an add and a change", "demo/prod-api-database.json", []string{
			"replace terraform_data.main", "add terraform_data.parameter_group_pg16", "change terraform_data.security_group",
		}},
		{"a destroy, leaving out a no-op", "demo/prod-api-alb.json", []string{
			"change terraform_data.https_listener", "destroy terraform_data.legacy_redirect",
		}},
		{"a move, and a change", "demo/shared-iam-sso.json", []string{
			"move terraform_data.read_only from terraform_data.readonly", "change terraform_data.read_only_policy",
		}},
		{"a removal from state", "demo/shared-logs-archive.json", []string{"forget terraform_data.cloudtrail_2019"}},
		{"no changes", "demo/prod-web-cdn.json", nil},
		{"outputs alone", "tofu/outputs.json", nil},
		{"values made sensitive, unchanged", "tofu/made-sensitive.json", []string{
			"change terraform_data.s", "change terraform_data.u",
		}},
		{"imports, clean, replaced and updated, a move, a removal and a destroy", "tofu/state.json", []string{
			"import terraform_data.clean", "forget terraform_data.forgotten",
			"replace terraform_data.import_replaced + import", "change terraform_data.import_updated + import",
			"move terraform_data.moved from terraform_data.mover", "destroy terraform_data.old",
		}},
		{"a resource deleted outside OpenTofu, created again", "drift-deleted.json", []string{"add time_rotating.key"}},
		{"a replacement created before it's destroyed", "review/life.json", []string{
			"replace terraform_data.cbd", "forget terraform_data.keep",
		}},
		{"a deposed object destroyed, its current one left", "tofu/deposed.json", []string{
			"destroy terraform_data.db (deposed abcd1234)",
		}},
		{"a destroy plan", "review/state-destroy.json", []string{
			"destroy terraform_data.forgotten", "destroy terraform_data.moved", "destroy terraform_data.old",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := readFile(t, tt.fixture, plan.DataHolding{})

			if got := changeLines(u.Changes); !slices.Equal(got, tt.want) {
				t.Errorf("Read(%s) changes = %q, want %q", tt.fixture, got, tt.want)
			}
		})
	}
}

func TestReadKeepsOpenTofusReason(t *testing.T) {
	u := readFile(t, "demo/prod-api-database.json", plan.DataHolding{})

	if got := u.Changes[0].Why; got != "replace_because_cannot_update" {
		t.Errorf("Read() replacement's Why = %q, want replace_because_cannot_update", got)
	}
}

func TestReadNamesTheAttributesThatChange(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		address string
		want    []string
	}{
		{"a replacement: forced, new, and known only after apply", "demo/prod-api-database.json", "terraform_data.main",
			[]string{"id (known after apply)", "input", "output (known after apply)", "triggers_replace forces_replacement"}},
		{"a change, its output known after apply", "demo/prod-api-database.json", "terraform_data.security_group",
			[]string{"input", "output (known after apply)"}},
		{"an add, its null attribute left out", "demo/prod-api-database.json", "terraform_data.parameter_group_pg16",
			[]string{"id (known after apply)", "input", "output (known after apply)"}},
		{"a destroy: everything it held", "demo/prod-api-alb.json", "terraform_data.legacy_redirect",
			[]string{"id", "input", "output"}},
		{"a move that changes nothing", "demo/shared-iam-sso.json", "terraform_data.read_only", nil},
		{"a removal from state, which changes nothing", "demo/shared-logs-archive.json", "terraform_data.cloudtrail_2019", nil},
		{"a clean import", "tofu/state.json", "terraform_data.clean", nil},
		{"an import that updates", "tofu/state.json", "terraform_data.import_updated",
			[]string{"input", "output (known after apply)"}},
		{"sensitive by its marks, and hidden by its value alone", "tofu/sensitive.json", "terraform_data.whole",
			[]string{"input (sensitive)", "output (known after apply)"}},
		{"a value partly known after apply", "review/partial.json", "terraform_data.partial",
			[]string{"input", "output (known after apply)"}},
		{"drift put back", "drift-update.json", "aws_security_group.db", []string{"ingress drift"}},
		{"drift put back beside a sensitive attribute", "drift-update.json", "aws_db_instance.main",
			[]string{"allocated_storage drift"}},
		{"drift left alone", "drift-update.json", "aws_s3_bucket.logs", []string{"tags"}},
		{"a value made sensitive, unchanged", "tofu/made-sensitive.json", "terraform_data.s", []string{"input (sensitive)"}},
		{"a part made sensitive, unchanged", "tofu/made-sensitive.json", "terraform_data.u", []string{"input"}},
		{"a sensitive value forcing a replacement", "tofu/list-shift.json", "terraform_data.f",
			[]string{"id (known after apply)", "output (known after apply)", "triggers_replace (sensitive) forces_replacement"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := readFile(t, tt.fixture, plan.DataHolding{})

			c := change(t, u, tt.address)
			if got := attributeLines(c.Attributes); !slices.Equal(got, tt.want) {
				t.Errorf("Read(%s) %s attributes = %q, want %q", tt.fixture, tt.address, got, tt.want)
			}
		})
	}
}

func attributeLines(attrs []seam.Attribute) []string {
	var out []string
	for _, a := range attrs {
		line := a.Name
		if a.Sensitive {
			line += " (sensitive)"
		}
		if a.KnownAfterApply {
			line += " (known after apply)"
		}
		if a.Why != "" {
			line += " " + string(a.Why)
		}
		out = append(out, line)
	}
	return out
}

func change(t *testing.T, u plan.Unit, address string) seam.Change {
	t.Helper()
	for _, c := range u.Changes {
		if c.Address == address {
			return c
		}
	}
	t.Fatalf("no change to %s in %q", address, changeLines(u.Changes))
	return seam.Change{}
}

func attribute(t *testing.T, c seam.Change, name string) seam.Attribute {
	t.Helper()
	for _, a := range c.Attributes {
		if a.Name == name {
			return a
		}
	}
	t.Fatalf("%s changes no attribute %s", c.Address, name)
	return seam.Attribute{}
}

func TestReadGivesAnAttributesValuesAsThePlanDoes(t *testing.T) {
	u := readFile(t, "demo/prod-api-database.json", plan.DataHolding{})

	a := attribute(t, change(t, u, "terraform_data.main"), "triggers_replace")

	if string(a.Before) != `"15.4"` || string(a.After) != `"16.1"` {
		t.Errorf("triggers_replace = %s → %s, want \"15.4\" → \"16.1\"", a.Before, a.After)
	}
}

func TestReadGivesNoValueKnownOnlyAfterApply(t *testing.T) {
	u := readFile(t, "demo/prod-api-database.json", plan.DataHolding{})

	a := attribute(t, change(t, u, "terraform_data.security_group"), "output")

	if a.After != nil || a.Before == nil {
		t.Errorf("output = %s → %s, want its value before and none after", a.Before, a.After)
	}
}

func TestReadGivesAPartKnownOnlyAfterApplyAsOpenTofuPrintsIt(t *testing.T) {
	tests := []struct {
		name             string
		fixture, address string
		want             map[string]any
	}{
		{"a string", "review/partial.json", "terraform_data.partial",
			map[string]any{"keep": "same", "upstream": plan.KnownAfterApply}},
		{"a list and a map, whose marks hide nothing", "tofu/partly-unknown.json", "terraform_data.y",
			map[string]any{"plain": "shown", "parts": plan.KnownAfterApply, "obj": plan.KnownAfterApply}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := attribute(t, change(t, readFile(t, tt.fixture, plan.DataHolding{}), tt.address), "input")

			if got := at(t, a.After); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("%s input After = %s, want %v", tt.address, a.After, tt.want)
			}
		})
	}
}

// A part the marks hide that's known only after apply, whole or in part,
// reads as sensitive, as OpenTofu prints it, with no name its unknown marks
// hold under it.
func TestReadShowsAHiddenPartKnownAfterApplyAsSensitive(t *testing.T) {
	tests := []struct {
		name                  string
		after, unknown, marks string
		want                  string
	}{
		{"a member the after leaves out", `{"plain": "shown"}`, `{"tags": {"HIDDEN-KEY": true}}`, `{"tags": true}`,
			`{"plain":"shown","tags":"(sensitive)"}`},
		{"an element the after holds null", `["shown", null]`, `[false, true]`, `[false, true]`,
			`["shown","(sensitive)"]`},
		{"a member marked within that the after leaves out", `{"plain": "shown"}`, `{"tags": {"HIDDEN-KEY": true}}`,
			`{"tags": {"HIDDEN-KEY": true}}`, `{"plain":"shown","tags":"(sensitive)"}`},
		{"a member marked within that the after holds null", `{"plain": "shown", "tags": null}`,
			`{"tags": {"HIDDEN-KEY": true}}`, `{"tags": {"HIDDEN-KEY": true}}`, `{"plain":"shown","tags":"(sensitive)"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := `{"format_version": "1.2", "resource_changes": [{
				"address": "terraform_data.x", "mode": "managed", "type": "terraform_data", "name": "x",
				"change": {"actions": ["create"], "before": null, "after": {"input": ` + tt.after + `},
					"after_unknown": {"input": ` + tt.unknown + `},
					"before_sensitive": false, "after_sensitive": {"input": ` + tt.marks + `}}
			}]}`

			a := attribute(t, change(t, read(t, []byte(doc), plan.DataHolding{}), "terraform_data.x"), "input")

			if string(a.After) != tt.want {
				t.Errorf("input After = %s, want %s", a.After, tt.want)
			}
		})
	}
}

// A resource a sensitive output exports whole shows as OpenTofu prints it:
// its id and triggers_replace as they are, and its output, which
// terraform_data copies from its input unmarked, password and all. Only
// what its marks hide, the input's password, is hidden.
func TestReadShowsAResourceASensitiveOutputExportsAsOpenTofuPrintsIt(t *testing.T) {
	tests := []struct {
		attr                  string
		wantBefore, wantAfter string
	}{
		{"id", `"85d14b64-447c-412d-85df-c09ccd8072cc"`, ``},
		{"output", `{"engine":"postgres","password":"hunter2-long","port":5432}`, ``},
		{"triggers_replace", `"15.4"`, `"16.1"`},
	}
	u := readFile(t, "tofu/exported.json", plan.DataHolding{})
	for _, tt := range tests {
		t.Run(tt.attr, func(t *testing.T) {
			a := attribute(t, change(t, u, "terraform_data.db"), tt.attr)

			if string(a.Before) != tt.wantBefore || string(a.After) != tt.wantAfter {
				t.Errorf("%s = %s → %s, want %s → %s", tt.attr, a.Before, a.After, tt.wantBefore, tt.wantAfter)
			}
		})
	}
}

// A key copied unmarked from a sensitive value shows, as OpenTofu prints
// it, beside a value known only after apply.
func TestReadShowsAKeyOpenTofuLeavesUnmarked(t *testing.T) {
	tests := []struct {
		name             string
		fixture, address string
		want             map[string]any
	}{
		{"its value known after apply", "tofu/copied-key-later.json", "terraform_data.dst",
			map[string]any{"KEYSECRET-77": plan.KnownAfterApply}},
		{"beside others", "tofu/copied-keys-unknown.json", "terraform_data.dst",
			map[string]any{"TYPESECRET-9": plan.KnownAfterApply}},
		{"in a map and a list", "tofu/copied-keys-unknown.json", "terraform_data.nested", map[string]any{
			"list": []any{"TYPESECRET-9", plan.KnownAfterApply}, "tags": map[string]any{"TYPESECRET-9": "v"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := attribute(t, change(t, readFile(t, tt.fixture, plan.DataHolding{}), tt.address), "input")

			if got := at(t, a.After); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("%s input After = %s, want %v", tt.address, a.After, tt.want)
			}
		})
	}
}

// OpenTofu 1.12.1's terraform_data copies a sensitive input into its
// output unmarked, and prints it.
func TestReadShowsTheCopyOfASensitiveValueOpenTofuLeavesUnmarked(t *testing.T) {
	u := readFile(t, "tofu/sensitive.json", plan.DataHolding{})

	a := attribute(t, change(t, u, "terraform_data.whole"), "output")

	if string(a.Before) != `"`+firstSecret+`"` {
		t.Errorf("output Before = %s, want %q as OpenTofu prints it", a.Before, firstSecret)
	}
}

// A list grown before its sensitive element shows its public elements
// both sides: the other side's marks aren't followed into a list, whose
// elements OpenTofu pairs by value.
func TestReadShowsAListsPublicElementsBothSides(t *testing.T) {
	u := readFile(t, "tofu/list-shift.json", plan.DataHolding{})

	a := attribute(t, change(t, u, "terraform_data.l"), "input")

	wantBefore, wantAfter := `["alpha-one","(sensitive)","gamma-three"]`, `["new-zero","alpha-one","(sensitive)","gamma-three"]`
	if string(a.Before) != wantBefore || string(a.After) != wantAfter {
		t.Errorf("input = %s → %s, want %s → %s", a.Before, a.After, wantBefore, wantAfter)
	}
}

// A value made sensitive, unchanged, reads masked both sides, as OpenTofu
// prints "(sensitive value)" for it.
func TestReadMasksBothSidesOfAPartMadeSensitive(t *testing.T) {
	u := readFile(t, "tofu/made-sensitive.json", plan.DataHolding{})

	a := attribute(t, change(t, u, "terraform_data.u"), "input")

	want := `{"keep":"same","n":"(sensitive)"}`
	if string(a.Before) != want || string(a.After) != want {
		t.Errorf("input = %s → %s, want %s both sides", a.Before, a.After, want)
	}
}

func TestReadGivesNoValueOfASensitiveAttribute(t *testing.T) {
	u := readFile(t, "tofu/sensitive.json", plan.DataHolding{})

	a := attribute(t, change(t, u, "terraform_data.whole"), "input")

	if !a.Sensitive || a.Before != nil || a.After != nil {
		t.Errorf("input = %+v, want sensitive with no value either side", a)
	}
}

func TestReadMasksASensitivePartOfAnAttribute(t *testing.T) {
	u := readFile(t, "tofu/sensitive.json", plan.DataHolding{})

	a := attribute(t, change(t, u, "terraform_data.nested"), "input")

	want := `{"list":["(sensitive)","public"],"obj":{"key":"(sensitive)","open":"visible"},"set":"(sensitive)"}`
	if a.Sensitive || string(a.After) != want {
		t.Errorf("input = %+v, After %s, want not sensitive whole, After %s", a, a.After, want)
	}
}

func TestReadNamesTheAttributesForcingAReplacement(t *testing.T) {
	u := readFile(t, "demo/prod-api-database.json", plan.DataHolding{})

	if got := change(t, u, "terraform_data.main").ForcedBy(); !slices.Equal(got, []string{"triggers_replace"}) {
		t.Errorf("ForcedBy() = %q, want [triggers_replace]", got)
	}
}

// The totals count as OpenTofu's "Plan:" line does.
func TestReadTotalsTheChanges(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		want    seam.Totals
	}{
		{"add, change and replace", "demo/prod-api-database.json", seam.Totals{Add: 1, Change: 1, Replace: 1}},
		{"a move and a change", "demo/shared-iam-sso.json", seam.Totals{Change: 1, Move: 1}},
		{"forget", "demo/shared-logs-archive.json", seam.Totals{Forget: 1}},
		{"imports beside a replace and a change", "tofu/state.json",
			seam.Totals{Change: 1, Replace: 1, Destroy: 1, Import: 3, Move: 1, Forget: 1}},
		{"an import the apply replaces", "tofu/import-replaced.json", seam.Totals{Replace: 1, Import: 1}},
		{"a deposed object", "tofu/deposed.json", seam.Totals{Destroy: 1}},
		{"no changes", "demo/prod-web-cdn.json", seam.Totals{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := readFile(t, tt.fixture, plan.DataHolding{}).Totals(); got != tt.want {
				t.Errorf("Read(%s).Totals() = %+v, want %+v", tt.fixture, got, tt.want)
			}
		})
	}
}

func TestReadsCountsAgreeWithItsFlagsAndDeletions(t *testing.T) {
	for _, name := range fixtures(t) {
		t.Run(name, func(t *testing.T) {
			u := readFile(t, name, plan.DataHolding{})

			moves := 0
			for _, f := range u.Flags {
				if f.Kind == seam.FlagKindMove {
					moves++
				}
			}
			totals, deletions := u.Totals(), len(u.Deletions())
			if totals.Move != moves {
				t.Errorf("Totals().Move = %d, want the %d move flags", totals.Move, moves)
			}
			if totals.Replace+totals.Destroy != deletions || u.Deletes() != (deletions > 0) {
				t.Errorf("Totals() = %+v, Deletes() = %v, want both to agree with %d deletions", totals, u.Deletes(), deletions)
			}
		})
	}
}

func TestReadListsEveryDeletionReplacementsFirst(t *testing.T) {
	u := readFile(t, "tofu/state.json", plan.DataHolding{})

	var got []string
	for _, d := range u.Deletions() {
		got = append(got, string(d.Change.Kind)+" "+d.Change.Address+" in "+d.Unit.String())
	}

	want := []string{
		"replace terraform_data.import_replaced in " + testUnit,
		"destroy terraform_data.old in " + testUnit,
	}
	if !slices.Equal(got, want) {
		t.Errorf("Deletions() = %q, want %q", got, want)
	}
}

func TestDeletesOnlyForADeleteOrAReplace(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		want    bool
	}{
		{"a replacement", "demo/prod-api-database.json", true},
		{"a replacement created before it's destroyed", "review/life.json", true},
		{"a destroy", "demo/prod-api-alb.json", true},
		{"a deposed object's destroy", "tofu/deposed.json", true},
		{"an import the apply replaces", "tofu/import-replaced.json", true},
		{"a move and a change", "demo/shared-iam-sso.json", false},
		{"a removal from state", "demo/shared-logs-archive.json", false},
		{"adds alone", "demo/prod-data-stream.json", false},
		{"outputs alone", "tofu/outputs.json", false},
		{"no changes", "demo/prod-web-cdn.json", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := readFile(t, tt.fixture, plan.DataHolding{}).Deletes(); got != tt.want {
				t.Errorf("Read(%s).Deletes() = %v, want %v", tt.fixture, got, tt.want)
			}
		})
	}
}

func TestDeletesNotForACleanImportAMoveOrAForget(t *testing.T) {
	u := plan.Unit{Changes: []seam.Change{
		{Kind: seam.ChangeKindImport, Address: "aws_s3_bucket.logs", Imports: true},
		{Kind: seam.ChangeKindMove, Address: "aws_s3_bucket.new", From: "aws_s3_bucket.old"},
		{Kind: seam.ChangeKindForget, Address: "aws_s3_bucket.gone"},
	}}

	if u.Deletes() {
		t.Error("Deletes() = true for a clean import, a move and a removal from state, want false")
	}
}

func TestReadNamesTheOutputsThatChange(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		want    []string
	}{
		{"a new output", "demo/prod-data-stream.json", []string{"stream_arn"}},
		{"an output the destroy deletes", "demo/staging-data-bucket-destroy.json", []string{"bucket"}},
		{"a sensitive output that changes, by its name alone", "tofu/sensitive.json", []string{"secret"}},
		{"outputs alone, sorted, not one only made sensitive", "tofu/outputs.json", []string{"endpoint", "token"}},
		{"outputs made sensitive, and no longer, but not changed", "tofu/sensitivity-flips.json", nil},
		{"an output left as it was", "demo/prod-api-database.json", nil},
		{"no outputs", "demo/prod-api-alb.json", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := readFile(t, tt.fixture, plan.DataHolding{}).Outputs; !slices.Equal(got, tt.want) {
				t.Errorf("Read(%s).Outputs = %q, want %q", tt.fixture, got, tt.want)
			}
		})
	}
}

func TestHasChangesOnlyWithAResourceOrAnOutputToChange(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		want    bool
	}{
		{"resources", "demo/prod-api-database.json", true},
		{"outputs alone", "tofu/outputs.json", true},
		{"neither", "demo/prod-web-cdn.json", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := readFile(t, tt.fixture, plan.DataHolding{}).HasChanges(); got != tt.want {
				t.Errorf("Read(%s).HasChanges() = %v, want %v", tt.fixture, got, tt.want)
			}
		})
	}
}

// resourceDoc is a plan of one resource whose change has actions.
func resourceDoc(actions string) string {
	return `{"format_version": "1.2", "resource_changes": [{"address": "aws_db_instance.main", "mode": "managed",
		"type": "aws_db_instance", "name": "main", "change": {"actions": ` + actions + `, "before": {"identifier": "acme"},
		"after": {"identifier": "acme"}, "after_unknown": {}, "before_sensitive": {}, "after_sensitive": {}}}]}`
}

// unreadable are plans Read refuses, each as the tools writing what this
// terrace can't take.
func unreadable(t *testing.T) []struct{ name, data string } {
	t.Helper()
	return []struct{ name, data string }{
		{"not JSON", `{"format_version": `},
		{"not in OpenTofu's form", `{"format_version": "1.2", "resource_changes": {}}`},
		{"no format version", `{}`},
		{"a format to come", `{"format_version": "2.0"}`},
		{"a prior state of a format to come", `{"format_version": "1.2", "prior_state": {"format_version": "2.0"}}`},
		{"an action to come", resourceDoc(`["frobnicate"]`)},
		{"a removal from state with a create", resourceDoc(`["forget", "create"]`)},
		{"a delete beside an action to come", resourceDoc(`["delete", "frobnicate"]`)},
		{"no actions", resourceDoc(`[]`)},
		{"an output's action to come", `{"format_version": "1.2", "output_changes": {"x": {"actions": ["frobnicate"]}}}`},
		{"a plan that failed", string(readFixture(t, "errored/precondition.json"))},
	}
}

func TestReadRefusesAPlanItCantReadAsAVersionError(t *testing.T) {
	for _, tt := range unreadable(t) {
		t.Run(tt.name, func(t *testing.T) {
			_, err := plan.Read(mustPath(t, testUnit), []byte(tt.data), plan.DataHolding{})

			if kind, ok := errkind.Of(err); !ok || kind != errkind.KindVersion {
				t.Errorf("Read() error = %v, of kind %q, want one of kind version", err, kind)
			}
		})
	}
}

func TestReadRefusesAPlanItCantReadNamingItsUnit(t *testing.T) {
	for _, tt := range unreadable(t) {
		t.Run(tt.name, func(t *testing.T) {
			_, err := plan.Read(mustPath(t, testUnit), []byte(tt.data), plan.DataHolding{})

			if e, ok := errors.AsType[*plan.UnreadableError](err); !ok || e.Unit.String() != testUnit {
				t.Errorf("Read() error = %v, want an *UnreadableError naming %s", err, testUnit)
			}
		})
	}
}

func TestReadRefusesActionsItDoesntKnow(t *testing.T) {
	_, err := plan.Read(mustPath(t, testUnit), []byte(resourceDoc(`["forget", "create"]`)), plan.DataHolding{})

	if !errors.Is(err, plan.ErrUnknownActions) {
		t.Errorf("Read([forget create]) error = %v, want ErrUnknownActions", err)
	}
}

func TestReadRefusesAnotherFormatAsUnknown(t *testing.T) {
	tests := []struct {
		name string
		data string
	}{
		{"the plan's", `{"format_version": "2.0"}`},
		{"its prior state's", `{"format_version": "1.2", "prior_state": {"format_version": "2.0"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := plan.Read(mustPath(t, testUnit), []byte(tt.data), plan.DataHolding{})

			if !errors.Is(err, plan.ErrUnknownFormat) {
				t.Errorf("Read(%s) error = %v, want ErrUnknownFormat", tt.data, err)
			}
		})
	}
}

func TestReadRefusesAPlanThatFailed(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
	}{
		{"a failed precondition, with the changes planned before it", "errored/precondition.json"},
		{"an import id that's sensitive", "errored/import-id.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := plan.Read(mustPath(t, testUnit), readFixture(t, tt.fixture), plan.DataHolding{})

			if !errors.Is(err, plan.ErrErrored) {
				t.Errorf("Read(%s) error = %v, want ErrErrored", tt.fixture, err)
			}
		})
	}
}

// What Read gives of the masked copy is what it gives of the plan, but
// where a value both sides of a change hide changes: masked, the two read
// alike, so the attribute, or the output, reads unchanged.
func TestReadGivesTheSameFactsOfTheMaskedCopy(t *testing.T) {
	for _, name := range fixtures(t) {
		t.Run(name, func(t *testing.T) {
			raw := readFixture(t, name)
			u := read(t, raw, plan.DataHolding{})

			again := read(t, u.Masked, plan.DataHolding{})

			if diff := factsDiffer(t, raw, u, again); diff != "" {
				t.Error(diff)
			}
		})
	}
}
