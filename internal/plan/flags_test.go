package plan_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/seam"
)

// terraformDataHoldsData is terrace.hcl's data_holding as the demo world
// sets it.
var terraformDataHoldsData = plan.DataHolding{Added: []string{"terraform_data"}}

// flagLines are each flag as "level kind address" and the facts it carries.
func flagLines(flags []seam.Flag) []string {
	var out []string
	for _, f := range flags {
		parts := []string{string(f.Level), string(f.Kind)}
		if f.Address != "" {
			parts = append(parts, f.Address)
		}
		if f.Deposed != "" {
			parts = append(parts, "deposed "+f.Deposed)
		}
		if f.Then != "" {
			parts = append(parts, "then "+string(f.Then))
		}
		if f.From != "" {
			parts = append(parts, "from "+f.From)
		}
		if len(f.ForcedBy) > 0 {
			parts = append(parts, "forced by "+strings.Join(f.ForcedBy, ","))
		}
		if f.HoldsData {
			parts = append(parts, "holds data")
		}
		if f.Count > 0 {
			parts = append(parts, fmt.Sprintf("x%d", f.Count))
		}
		out = append(out, strings.Join(parts, " "))
	}
	return out
}

func TestReadFlagsTheChanges(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		holding plan.DataHolding
		want    []string
	}{
		{"a replacement amber", "demo/prod-api-database.json", plan.DataHolding{},
			[]string{"amber replace terraform_data.main forced by triggers_replace"}},
		{"a replacement of what holds data red", "demo/prod-api-database.json", terraformDataHoldsData,
			[]string{"red replace terraform_data.main forced by triggers_replace holds data"}},
		{"a destroy amber", "demo/prod-api-alb.json", plan.DataHolding{},
			[]string{"amber destroy terraform_data.legacy_redirect"}},
		{"a destroy of what holds data red", "demo/prod-api-alb.json", terraformDataHoldsData,
			[]string{"red destroy terraform_data.legacy_redirect holds data"}},
		{"a move noted", "demo/shared-iam-sso.json", plan.DataHolding{},
			[]string{"note move terraform_data.read_only from terraform_data.readonly"}},
		{"a removal from state noted", "demo/shared-logs-archive.json", plan.DataHolding{},
			[]string{"note forget terraform_data.cloudtrail_2019"}},
		{"adds raise nothing", "demo/prod-data-stream.json", plan.DataHolding{}, nil},
		{"an import replaced red, clean imports noted, most serious first", "tofu/state.json", plan.DataHolding{}, []string{
			"red import terraform_data.import_replaced then replace forced by triggers_replace",
			"amber destroy terraform_data.old",
			"note import terraform_data.clean",
			"note forget terraform_data.forgotten",
			"note import terraform_data.import_updated then change",
			"note move terraform_data.moved from terraform_data.mover",
		}},
		{"drift the apply puts back amber, drift it leaves alone nothing", "drift-update.json", plan.DataHolding{}, []string{
			"amber drift aws_db_instance.main",
			"amber drift aws_security_group.db",
		}},
		{"a resource deleted outside OpenTofu and created again is drift", "drift-deleted.json", plan.DataHolding{},
			[]string{"amber drift time_rotating.key"}},
		{"a deposed object's destroy beside its current one", "tofu/deposed.json", plan.DataHolding{},
			[]string{"amber destroy terraform_data.db deposed abcd1234"}},
		{"a deposed object's destroy names the object", "review/deposed-cbd.json", plan.DataHolding{}, []string{
			"amber destroy terraform_data.cbd deposed 00000001",
			"note forget terraform_data.keep",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := readFile(t, tt.fixture, tt.holding)

			if got := flagLines(u.Flags); !slices.Equal(got, tt.want) {
				t.Errorf("Read(%s) flags =\n%s\nwant\n%s", tt.fixture, strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}

func TestReadFlagsNameTheirUnit(t *testing.T) {
	u := readFile(t, "tofu/state.json", plan.DataHolding{})

	for _, f := range u.Flags {
		if f.Unit.String() != testUnit {
			t.Errorf("flag %+v names unit %q, want %q", f, f.Unit, testUnit)
		}
	}
}

func TestDataHoldingMatchesTheShippedListAndTerraceHclsAdditions(t *testing.T) {
	tests := []struct {
		name    string
		holding plan.DataHolding
		typ     string
		want    bool
	}{
		{"a database", plan.DataHolding{}, "aws_db_instance", true},
		{"a bucket", plan.DataHolding{}, "aws_s3_bucket", true},
		{"a DNS zone", plan.DataHolding{}, "aws_route53_zone", true},
		{"an FSx file system", plan.DataHolding{}, "aws_fsx_lustre_file_system", true},
		{"an FSx volume", plan.DataHolding{}, "aws_fsx_ontap_volume", true},
		{"an instance", plan.DataHolding{}, "aws_instance", false},
		{"a bucket's policy", plan.DataHolding{}, "aws_s3_bucket_policy", false},
		{"a type terrace.hcl adds", terraformDataHoldsData, "terraform_data", true},
		{"a type terrace.hcl doesn't add", plan.DataHolding{}, "terraform_data", false},
		{"an addition ending in *, matched as a prefix", plan.DataHolding{Added: []string{"terraform_*"}}, "terraform_data", true},
		{"an addition ending in *, matching only what it begins", plan.DataHolding{Added: []string{"aws_glue_*"}}, "aws_glacier_vault", false},
		{"an exact addition, matched exactly", plan.DataHolding{Added: []string{"terraform"}}, "terraform_data", false},
		{"an exact addition, matching itself", plan.DataHolding{Added: []string{"aws_glacier_vault"}}, "aws_glacier_vault", true},
		{"the shipped list beside the additions", terraformDataHoldsData, "aws_kms_key", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.holding.Holds(tt.typ); got != tt.want {
				t.Errorf("%+v.Holds(%q) = %v, want %v", tt.holding, tt.typ, got, tt.want)
			}
		})
	}
}

// A resource changed outside OpenTofu that the apply destroys has nothing
// put back (7.3.7).
func TestReadRaisesNoDriftForAResourceTheApplyDestroys(t *testing.T) {
	doc := `{"format_version": "1.2",
		"resource_drift": [{"address": "aws_security_group.db", "mode": "managed", "type": "aws_security_group", "name": "db",
			"change": {"actions": ["update"], "before": {"name": "db", "ingress": ["10.0.0.0/16"]},
				"after": {"name": "db", "ingress": ["0.0.0.0/0"]}, "after_unknown": {}, "before_sensitive": {}, "after_sensitive": {}}}],
		"resource_changes": [{"address": "aws_security_group.db", "mode": "managed", "type": "aws_security_group", "name": "db",
			"change": {"actions": ["delete"], "before": {"name": "db", "ingress": ["0.0.0.0/0"]}, "after": null,
				"after_unknown": {}, "before_sensitive": {}, "after_sensitive": false}}]}`

	u := read(t, []byte(doc), plan.DataHolding{})

	if want := []string{"amber destroy aws_security_group.db"}; !slices.Equal(flagLines(u.Flags), want) {
		t.Errorf("Read(a drifted resource destroyed) flags = %q, want %q", flagLines(u.Flags), want)
	}
}

// readUnits reads each fixture as the unit at its path, in the paths' order.
func readUnits(t *testing.T, holding plan.DataHolding, fixtures map[string]string) []plan.Unit {
	t.Helper()
	var units []plan.Unit
	for _, path := range slices.Sorted(maps.Keys(fixtures)) {
		u, err := plan.Read(mustPath(t, path), readFixture(t, fixtures[path]), holding)
		if err != nil {
			t.Fatal(err)
		}
		units = append(units, u)
	}
	return units
}

func TestSummarizeOrdersEveryUnitsFlagsMostSeriousFirst(t *testing.T) {
	units := readUnits(t, plan.DataHolding{}, map[string]string{
		"a/sso":      "demo/shared-iam-sso.json",
		"b/database": "demo/prod-api-database.json",
		"c/state":    "tofu/state.json",
	})

	s := plan.Summarize(config.VerbApply, units)

	var got []string
	for _, f := range s.Flags {
		got = append(got, string(f.Level)+" "+f.Unit.String()+" "+f.Address)
	}
	want := []string{
		"red c/state terraform_data.import_replaced",
		"amber b/database terraform_data.main",
		"amber c/state terraform_data.old",
		"note a/sso terraform_data.read_only",
		"note c/state terraform_data.clean",
		"note c/state terraform_data.forgotten",
		"note c/state terraform_data.import_updated",
		"note c/state terraform_data.moved",
	}
	if !slices.Equal(got, want) {
		t.Errorf("Summarize() flags =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestSummarizeSplitsUnitsWithChangesFromThoseWithout(t *testing.T) {
	units := readUnits(t, plan.DataHolding{}, map[string]string{
		"a/cdn":      "demo/prod-web-cdn.json",
		"b/database": "demo/prod-api-database.json",
		"c/alb":      "demo/prod-api-alb.json",
	})

	s := plan.Summarize(config.VerbApply, units)

	var changed []string
	for _, u := range s.Units {
		changed = append(changed, u.Unit.String())
	}
	if want := []string{"b/database", "c/alb"}; !slices.Equal(changed, want) {
		t.Errorf("Summarize() units = %q, want %q", changed, want)
	}
	if len(s.Unchanged) != 1 || s.Unchanged[0].String() != "a/cdn" {
		t.Errorf("Summarize() unchanged = %v, want [a/cdn]", s.Unchanged)
	}
	if got, want := s.Totals(), (seam.Totals{Add: 1, Change: 2, Replace: 1, Destroy: 1}); got != want {
		t.Errorf("Summarize().Totals() = %+v, want %+v", got, want)
	}
	if got := len(s.Deletions()); got != 2 {
		t.Errorf("Summarize().Deletions() = %d, want 2", got)
	}
}

// A plan changing outputs alone has changes to apply, which save the
// outputs' new values: the run isn't one of no changes (4.3.9).
func TestSummarizeListsAUnitChangingOutputsAloneAsChanged(t *testing.T) {
	units := readUnits(t, plan.DataHolding{}, map[string]string{
		"a/cdn":     "demo/prod-web-cdn.json",
		"b/outputs": "tofu/outputs.json",
	})

	s := plan.Summarize(config.VerbApply, units)

	if len(s.Units) != 1 || s.Units[0].Unit.String() != "b/outputs" ||
		!slices.Equal(s.Units[0].Outputs, []string{"endpoint", "token"}) || len(s.Units[0].Changes) != 0 {
		t.Errorf("Summarize() units = %+v, want b/outputs alone, changing endpoint and token", s.Units)
	}
	if len(s.Unchanged) != 1 || s.Unchanged[0].String() != "a/cdn" {
		t.Errorf("Summarize() unchanged = %v, want [a/cdn]", s.Unchanged)
	}
	if !s.Totals().IsZero() || len(s.Deletions()) != 0 {
		t.Errorf("Summarize() totals %+v, deletions %v, want none of either", s.Totals(), s.Deletions())
	}
}

func TestSummarizeFoldsADestroysAmberDestroys(t *testing.T) {
	destroy := map[string]string{
		"a/bucket": "demo/staging-data-bucket-destroy.json",
		"b/etl":    "demo/staging-data-etl-destroy.json",
	}
	tests := []struct {
		name    string
		verb    config.Verb
		holding plan.DataHolding
		want    []string
	}{
		{"a destroy folds its amber destroys into one", config.VerbDestroy, plan.DataHolding{},
			[]string{"amber destroy x4"}},
		{"a destroy lists its red destroys one by one", config.VerbDestroy, terraformDataHoldsData, []string{
			"red destroy terraform_data.raw holds data", "red destroy terraform_data.raw_policy holds data",
			"red destroy terraform_data.job holds data", "red destroy terraform_data.trigger holds data",
		}},
		{"an apply folds nothing", config.VerbApply, plan.DataHolding{}, []string{
			"amber destroy terraform_data.raw", "amber destroy terraform_data.raw_policy",
			"amber destroy terraform_data.job", "amber destroy terraform_data.trigger",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := plan.Summarize(tt.verb, readUnits(t, tt.holding, destroy))

			if got := flagLines(s.Flags); !slices.Equal(got, tt.want) {
				t.Errorf("Summarize(%s) flags = %q, want %q", tt.verb, got, tt.want)
			}
			if got := len(s.Deletions()); got != 4 {
				t.Errorf("Summarize(%s).Deletions() = %d, want every destroy listed, 4", tt.verb, got)
			}
		})
	}
}

func TestSummarizeFoldsAmongOtherFlagsWhereTheFirstDestroyStood(t *testing.T) {
	units := []plan.Unit{{
		Path:    mustPath(t, "a"),
		Changes: []seam.Change{{Kind: seam.ChangeKindDestroy, Address: "x"}},
		Flags: []seam.Flag{
			{Level: seam.FlagLevelRed, Kind: seam.FlagKindDestroy, Address: "db", HoldsData: true},
			{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDrift, Address: "sg"},
			{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDestroy, Address: "x"},
			{Level: seam.FlagLevelNote, Kind: seam.FlagKindMove, Address: "m", From: "n"},
			{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDestroy, Address: "y"},
		},
	}}

	s := plan.Summarize(config.VerbDestroy, units)

	want := []string{"red destroy db holds data", "amber drift sg", "amber destroy x2", "note move m from n"}
	if got := flagLines(s.Flags); !slices.Equal(got, want) {
		t.Errorf("Summarize(destroy) flags = %q, want %q", got, want)
	}
}

func TestSummarizeKeepsALoneAmberDestroyAsItIs(t *testing.T) {
	units := readUnits(t, plan.DataHolding{}, map[string]string{"a/alb": "demo/prod-api-alb.json"})

	s := plan.Summarize(config.VerbDestroy, units)

	if want := []string{"amber destroy terraform_data.legacy_redirect"}; !slices.Equal(flagLines(s.Flags), want) {
		t.Errorf("Summarize(destroy) flags = %q, want %q", flagLines(s.Flags), want)
	}
}
