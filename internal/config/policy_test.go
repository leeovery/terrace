package config_test

import (
	"errors"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/unit"
)

func defaultAllows() string {
	return block("default", `apply = "allow"`, `destroy = "human"`)
}

// 2.S3, 2.4.1, 2.4.6: a run takes the strictest level across its units, and
// shows the strictest unit's tier, the first in the file between equals.
func TestPolicyTakesTheStrictest(t *testing.T) {
	cfg := parse(t, defaultAllows()+
		tier("production", "*/production/**", `apply = "human"`, `destroy = "never"`)+
		tier("staging", "*/staging/**", `apply = "human"`)+
		tier("sandbox", "*/sandbox/**"))
	tests := []struct {
		name      string
		verb      config.Verb
		units     []string
		level     config.Level
		tier      config.TierName
		strictest []string
	}{
		{
			name:  "2.S3: allow and human wait for a person",
			verb:  config.VerbApply,
			units: []string{"acme-prod/sandbox/app", "acme-prod/staging/app"},
			level: config.LevelHuman, tier: "staging", strictest: []string{"acme-prod/staging/app"},
		},
		{
			name:  "allow alone runs",
			verb:  config.VerbApply,
			units: []string{"acme-prod/sandbox/app", "acme-prod/tools"},
			level: config.LevelAllow, tier: "sandbox", strictest: []string{"acme-prod/sandbox/app", "acme-prod/tools"},
		},
		{
			name:  "equally strict tiers show the first in the file",
			verb:  config.VerbApply,
			units: []string{"acme-prod/staging/app", "acme-prod/production/api"},
			level: config.LevelHuman, tier: "production", strictest: []string{"acme-prod/staging/app", "acme-prod/production/api"},
		},
		{
			name:  "the default comes after every tier",
			verb:  config.VerbDestroy,
			units: []string{"acme-prod/tools", "acme-prod/staging/app"},
			level: config.LevelHuman, tier: "staging", strictest: []string{"acme-prod/tools", "acme-prod/staging/app"},
		},
		{
			name:  "plan is always allowed",
			verb:  config.VerbPlan,
			units: []string{"acme-prod/production/api", "acme-prod/staging/app"},
			level: config.LevelAllow, tier: "production", strictest: []string{"acme-prod/production/api", "acme-prod/staging/app"},
		},
		{
			name:  "output is always allowed",
			verb:  config.VerbOutput,
			units: []string{"acme-prod/production/api"},
			level: config.LevelAllow, tier: "production", strictest: []string{"acme-prod/production/api"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := policy(t, cfg, tt.verb, units(t, tt.units...))
			if p.Level != tt.level || p.Tier != tt.tier || !slices.Equal(p.Strictest, paths(t, tt.strictest...)) {
				t.Errorf("Policy(%s, %v) = level %s, tier %s, strictest %v; want %s, %s, %v",
					tt.verb, tt.units, p.Level, p.Tier, p.Strictest, tt.level, tt.tier, tt.strictest)
			}
		})
	}
}

// 2.S1: a never tier refuses the run before it starts, naming its units and
// the tier.
func TestPolicyRefusesANeverTier(t *testing.T) {
	cfg := example(t)
	us := units(t, "acme-prod/production/api", "legacy/dns", "acme-prod/tools", "legacy/vpc")

	got, err := cfg.Policy(config.VerbApply, us)

	never, ok := errors.AsType[*config.NeverError](err)
	if !ok {
		t.Fatalf("Policy(apply the root) = %+v, %v, want a NeverError", got, err)
	}
	want := config.NeverError{Verb: config.VerbApply, Tiers: []config.TierUnits{{Tier: "legacy", Units: paths(t, "legacy/dns", "legacy/vpc")}}}
	if !reflect.DeepEqual(*never, want) {
		t.Errorf("NeverError = %+v, want %+v", *never, want)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindNever {
		t.Errorf("kind = %q, want %q", kind, errkind.KindNever)
	}
	if !reflect.DeepEqual(got, config.Policy{}) {
		t.Errorf("refused Policy = %+v, want the zero Policy", got)
	}
}

// A refusal across tiers names each tier with its own units, in file order.
func TestPolicyRefusesEachNeverTierWithItsUnits(t *testing.T) {
	us := units(t, "legacy/vpc", "acme-prod/production/api", "legacy/common/global/dns-writer-a", "acme-prod/tools", "legacy/dns")

	_, err := example(t).Policy(config.VerbDestroy, us)

	never, ok := errors.AsType[*config.NeverError](err)
	if !ok {
		t.Fatalf("Policy(destroy across never tiers) = %v, want a NeverError", err)
	}
	want := []config.TierUnits{
		{Tier: "legacy-dns-writers", Units: paths(t, "legacy/common/global/dns-writer-a")},
		{Tier: "legacy", Units: paths(t, "legacy/vpc", "legacy/dns")},
		{Tier: "production", Units: paths(t, "acme-prod/production/api")},
	}
	if never.Verb != config.VerbDestroy || !reflect.DeepEqual(never.Tiers, want) {
		t.Errorf("NeverError = %+v, want destroy with %+v", *never, want)
	}
}

// 2.5.5: with the guard set, an apply or destroy over a unit with no guard
// file above it is refused, naming each such unit.
func TestPolicyRefusesChangingAUnitWithNoAccount(t *testing.T) {
	cfg := parse(t, block("account_guard", `file = "account.hcl"`, `attribute = "account_id"`)+defaultAllows())
	us := []config.Unit{{Path: path(t, "loose/app")}, prodUnit(t, "acme-prod/tools"), {Path: path(t, "loose/db")}}
	for _, v := range []config.Verb{config.VerbApply, config.VerbDestroy} {
		t.Run(string(v), func(t *testing.T) {
			_, err := cfg.Policy(v, us)

			refusal, ok := errors.AsType[*config.NoAccountError](err)
			if !ok {
				t.Fatalf("Policy(%s) = %v, want a NoAccountError", v, err)
			}
			want := config.NoAccountError{Verb: v, Units: paths(t, "loose/app", "loose/db"), GuardFile: "account.hcl"}
			if !reflect.DeepEqual(*refusal, want) {
				t.Errorf("NoAccountError = %+v, want %+v", *refusal, want)
			}
			if kind, _ := errkind.Of(err); kind != errkind.KindNoAccount {
				t.Errorf("kind = %q, want %q", kind, errkind.KindNoAccount)
			}
		})
	}
}

// 2.5.5: plans and outputs of a unit with no account run without the check,
// as does every verb with no guard set.
func TestPolicyRunsAUnitWithNoAccountWhereNoCheckIsNeeded(t *testing.T) {
	guarded := parse(t, block("account_guard", `file = "account.hcl"`, `attribute = "account_id"`)+defaultAllows())
	unguarded := parse(t, defaultAllows())
	tests := []struct {
		name string
		cfg  *config.Config
		verb config.Verb
	}{
		{"a plan with the guard set", guarded, config.VerbPlan},
		{"an output with the guard set", guarded, config.VerbOutput},
		{"an apply with no guard", unguarded, config.VerbApply},
		{"a destroy with no guard", unguarded, config.VerbDestroy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.cfg.Policy(tt.verb, units(t, "loose/app")); err != nil {
				t.Errorf("Policy(%s loose/app) = %v, want it to run", tt.verb, err)
			}
		})
	}
}

func TestPolicyRefusesNoAccountAheadOfProfiles(t *testing.T) {
	us := []config.Unit{prodUnit(t, "acme-prod/production/api"), {Path: path(t, "loose/production/api")}}

	_, err := example(t).Policy(config.VerbApply, us)

	if _, ok := errors.AsType[*config.NoAccountError](err); !ok {
		t.Errorf("Policy(apply with an accountless {account} profile) = %v, want the NoAccountError", err)
	}
}

// A unit with no path is a caller's mistake, never read as the root.
func TestPolicyRefusesAZeroPath(t *testing.T) {
	_, err := parse(t, defaultAllows()).Policy(config.VerbPlan, []config.Unit{{}})

	if !errors.Is(err, unit.ErrInvalidPath) {
		t.Errorf("Policy(a zero path) = %v, want unit.ErrInvalidPath", err)
	}
}

func TestPolicyRefusesNeverAheadOfProfiles(t *testing.T) {
	cfg := example(t)
	us := []config.Unit{
		{Path: path(t, "acme-prod/production/api"), Account: "acme-prod"},
		{Path: path(t, "acme-staging/production/api"), Account: "acme-staging"},
		{Path: path(t, "legacy/dns")},
	}

	_, err := cfg.Policy(config.VerbApply, us)

	if _, ok := errors.AsType[*config.NeverError](err); !ok {
		t.Errorf("Policy(never and profiles that differ) = %v, want the NeverError", err)
	}
}

func TestZeroPolicyReadsAsStrictest(t *testing.T) {
	var p config.Policy
	for _, l := range config.Levels() {
		t.Run(string(l), func(t *testing.T) {
			if !p.Level.StricterThan(l) {
				t.Errorf("the zero Policy's level is no stricter than %s", l)
			}
		})
	}
}

// 2.S4: a tier that sets only destroy takes the default block's allow for
// apply, and runs with no approval.
func TestPolicyAppliesWithTheDefaultBlocksAllow(t *testing.T) {
	cfg := parse(t, defaultAllows()+tier("networks", "*/network/**", `destroy = "never"`))

	p := policy(t, cfg, config.VerbApply, units(t, "acme-prod/network/vpc"))

	if p.Level != config.LevelAllow || p.Tier != "networks" {
		t.Errorf("Policy(apply acme-prod/network/vpc) = %s in %s, want allow in networks", p.Level, p.Tier)
	}
}

// 2.4.3, 2.3.10: a run's plans expire at the shortest expiry among its
// units' tiers, an hour where a tier sets none.
func TestPolicyTakesTheShortestExpiry(t *testing.T) {
	cfg := parse(t, tier("legacy", "legacy/**", `plan_expiry = "2h"`)+
		tier("production", "*/production/**", `plan_expiry = "30m"`)+
		tier("sandbox", "*/sandbox/**", `plan_expiry = "15m"`))
	tests := []struct {
		name  string
		units []string
		want  time.Duration
	}{
		{"takes a tier's own", []string{"legacy/dns"}, 2 * time.Hour},
		{"takes an hour where the tier sets none", []string{"acme-prod/tools"}, time.Hour},
		{"takes an hour over a longer one", []string{"legacy/dns", "acme-prod/tools"}, time.Hour},
		{"takes the shortest of three", []string{"legacy/dns", "acme-prod/production/api", "acme-prod/tools"}, 30 * time.Minute},
		{"takes the shortest of two set", []string{"acme-prod/production/api", "acme-prod/sandbox/app"}, 15 * time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := policy(t, cfg, config.VerbPlan, units(t, tt.units...)).Expiry; got != tt.want {
				t.Errorf("expiry of %v = %s, want %s", tt.units, got, tt.want)
			}
		})
	}
}

// The longest a plan can last is the longest expiry any tier sets, the
// default's included, and an hour where none sets one.
func TestLongestPlanExpiryIsTheLongestAnyTierSets(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want time.Duration
	}{
		{"no terrace.hcl", "", time.Hour},
		{"no tier sets one", tier("production", "*/production/**"), time.Hour},
		{"a tier's, longer", tier("legacy", "legacy/**", `plan_expiry = "72h"`) + tier("production", "*/production/**", `plan_expiry = "30m"`), 72 * time.Hour},
		{"the default's, longer", block("default", `plan_expiry = "3h"`) + tier("production", "*/production/**", `plan_expiry = "30m"`), 3 * time.Hour},
		{"shorter ones alone", tier("production", "*/production/**", `plan_expiry = "30m"`), time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parse(t, tt.src).LongestPlanExpiry(); got != tt.want {
				t.Errorf("LongestPlanExpiry() = %s, want %s", got, tt.want)
			}
		})
	}
}

// 2.S11, 2.4.4: a run's arguments are every tier's its units take, each
// tier's once, in file order.
func TestPolicyJoinsArgumentsInFileOrder(t *testing.T) {
	cfg := parse(t, tier("legacy", "legacy/**", `plan_args = ["-lock=false"]`, `output_args = ["-no-color"]`)+
		tier("production", "*/production/**", `plan_args = ["-parallelism=4", "-lock=false"]`)+
		tier("staging", "*/staging/**"))
	tests := []struct {
		name         string
		units        []string
		plan, output []string
	}{
		{
			name:  "2.S11: legacy's -lock=false reaches every unit",
			units: []string{"acme-prod/production/api", "legacy/dns", "legacy/vpc", "acme-prod/production/db"},
			plan:  []string{"-lock=false", "-parallelism=4", "-lock=false"}, output: []string{"-no-color"},
		},
		{
			name:  "tiers with none add none",
			units: []string{"acme-prod/staging/app", "acme-prod/tools"},
		},
		{
			name:  "one tier adds its own",
			units: []string{"acme-prod/production/api"},
			plan:  []string{"-parallelism=4", "-lock=false"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := policy(t, cfg, config.VerbPlan, units(t, tt.units...))
			if !slices.Equal(p.PlanArgs, tt.plan) || !slices.Equal(p.OutputArgs, tt.output) {
				t.Errorf("args of %v = plan %q, output %q; want %q, %q", tt.units, p.PlanArgs, p.OutputArgs, tt.plan, tt.output)
			}
		})
	}
}

func TestPolicyArgumentsTakeTheDefaultBlocksLast(t *testing.T) {
	cfg := parse(t, block("default", `plan_args = ["-refresh=false"]`)+tier("legacy", "legacy/**", `plan_args = ["-lock=false"]`))

	p := policy(t, cfg, config.VerbPlan, units(t, "acme-prod/tools", "legacy/dns"))

	if want := []string{"-lock=false", "-refresh=false"}; !slices.Equal(p.PlanArgs, want) {
		t.Errorf("PlanArgs = %q, want %q", p.PlanArgs, want)
	}
}

func TestPolicyRefusesNoUnits(t *testing.T) {
	_, err := config.Zero().Policy(config.VerbPlan, nil)

	if !errors.Is(err, config.ErrNoUnits) {
		t.Errorf("Policy(no units) = %v, want ErrNoUnits", err)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindNoUnits {
		t.Errorf("kind = %q, want %q", kind, errkind.KindNoUnits)
	}
}

func TestPolicyRefusesAnUnknownVerb(t *testing.T) {
	_, err := config.Zero().Policy("deploy", units(t, "acme-prod"))

	if !errors.Is(err, config.ErrUnknownVerb) {
		t.Errorf("Policy(deploy) = %v, want ErrUnknownVerb", err)
	}
}

func prodUnit(t *testing.T, p string) config.Unit {
	t.Helper()
	return config.Unit{Path: path(t, p), Account: "acme-prod"}
}

func TestPolicyFillsProfilesFromTheAccount(t *testing.T) {
	us := []config.Unit{prodUnit(t, "acme-prod/production/api"), prodUnit(t, "acme-prod/production/db")}

	p := policy(t, example(t), config.VerbApply, us)

	want := map[config.Phase]config.ProfileName{
		config.PhasePlan:         "acme-prod",
		config.PhaseApply:        "acme-prod-apply",
		config.PhaseDeleteSignin: "acme-prod-delete",
	}
	if !maps.Equal(p.Profiles, want) {
		t.Errorf("Profiles = %v, want %v", p.Profiles, want)
	}
}

// D3: a tier that names no profile sets no requirement, so plan acme-prod
// runs with production's profile.
func TestPolicyTakesTheOneProfileNamed(t *testing.T) {
	us := []config.Unit{prodUnit(t, "acme-prod/tools"), prodUnit(t, "acme-prod/production/api")}

	p := policy(t, example(t), config.VerbPlan, us)

	if want := map[config.Phase]config.ProfileName{config.PhasePlan: "acme-prod"}; !maps.Equal(p.Profiles, want) {
		t.Errorf("Profiles of plan acme-prod = %v, want %v", p.Profiles, want)
	}
}

// 6.1.2: output uses the plan profile.
func TestPolicyOutputsWithThePlanProfile(t *testing.T) {
	p := policy(t, example(t), config.VerbOutput, []config.Unit{prodUnit(t, "acme-prod/production/api")})

	if want := map[config.Phase]config.ProfileName{config.PhasePlan: "acme-prod"}; !maps.Equal(p.Profiles, want) {
		t.Errorf("Profiles of output = %v, want %v", p.Profiles, want)
	}
}

func TestPolicyLetsAccountsShareAProfile(t *testing.T) {
	cfg := parse(t, block("account_guard", `file = "account.hcl"`, `attribute = "account_id"`)+
		tier("shared", "*/shared/**", `plan_profile = "estate-read"`, `apply_profile = "estate-apply"`))
	us := []config.Unit{
		{Path: path(t, "acme-prod/shared/dns"), Account: "acme-prod"},
		{Path: path(t, "acme-staging/shared/dns"), Account: "acme-staging"},
	}

	p := policy(t, cfg, config.VerbApply, us)

	want := map[config.Phase]config.ProfileName{config.PhasePlan: "estate-read", config.PhaseApply: "estate-apply"}
	if !maps.Equal(p.Profiles, want) {
		t.Errorf("Profiles = %v, want %v", p.Profiles, want)
	}
}

func TestPolicyRunsWithNoProfileWhereNoneIsNamed(t *testing.T) {
	p := policy(t, config.Zero(), config.VerbApply, []config.Unit{prodUnit(t, "acme-prod/tools")})

	if len(p.Profiles) != 0 {
		t.Errorf("Profiles = %v, want none", p.Profiles)
	}
}

// 2.S7, 2.4.5: units that need different profiles for one phase refuse the
// run, naming each account and the profile it needs.
func TestPolicyRefusesProfilesThatDiffer(t *testing.T) {
	prodAPI, prodDB := prodUnit(t, "acme-prod/production/api"), prodUnit(t, "acme-prod/production/db")
	stagingAPI := config.Unit{Path: path(t, "acme-staging/production/api"), Account: "acme-staging"}
	// need is the need of us, units of one account, for profile.
	need := func(profile config.ProfileName, us ...config.Unit) config.ProfileNeed {
		n := config.ProfileNeed{Account: us[0].Account, Profile: profile}
		for _, u := range us {
			n.Units = append(n.Units, u.Path)
		}
		return n
	}
	want := []config.ProfileConflict{
		{Phase: config.PhasePlan, Needs: []config.ProfileNeed{need("acme-prod", prodAPI, prodDB), need("acme-staging", stagingAPI)}},
		{Phase: config.PhaseApply, Needs: []config.ProfileNeed{need("acme-prod-apply", prodAPI, prodDB), need("acme-staging-apply", stagingAPI)}},
		{Phase: config.PhaseDeleteSignin, Needs: []config.ProfileNeed{need("acme-prod-delete", prodAPI, prodDB), need("acme-staging-delete", stagingAPI)}},
	}

	_, err := example(t).Policy(config.VerbApply, []config.Unit{prodAPI, stagingAPI, prodDB})

	refusal, ok := errors.AsType[*config.ProfilesError](err)
	if !ok {
		t.Fatalf("Policy error = %v, want a ProfilesError", err)
	}
	if !reflect.DeepEqual(refusal.Conflicts, want) || len(refusal.Accountless) != 0 {
		t.Errorf("refusal = %+v, want conflicts %+v", refusal, want)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindProfiles {
		t.Errorf("kind = %q, want %q", kind, errkind.KindProfiles)
	}
}

func TestPolicyPlansWhereOnlyApplyProfilesDiffer(t *testing.T) {
	cfg := parse(t, block("account_guard", `file = "account.hcl"`, `attribute = "account_id"`)+
		tier("production", "*/production/**", `plan_profile = "estate-read"`, `apply_profile = "{account}-apply"`))
	us := []config.Unit{prodUnit(t, "acme-prod/production/api"), {Path: path(t, "acme-staging/production/api"), Account: "acme-staging"}}

	if p := policy(t, cfg, config.VerbPlan, us); p.Profiles[config.PhasePlan] != "estate-read" {
		t.Errorf("plan profile = %q, want estate-read", p.Profiles[config.PhasePlan])
	}
	if _, err := cfg.Policy(config.VerbApply, us); err == nil {
		t.Error("an apply needing two apply profiles ran, want a refusal")
	}
}

// A profile made from the account of a unit with none is refused: too
// strict, never too loose.
func TestPolicyRefusesAnAccountProfileWithoutAnAccount(t *testing.T) {
	us := []config.Unit{prodUnit(t, "acme-prod/production/api"), {Path: path(t, "loose/production/api")}}

	_, err := example(t).Policy(config.VerbPlan, us)

	refusal, ok := errors.AsType[*config.ProfilesError](err)
	if !ok {
		t.Fatalf("Policy error = %v, want a ProfilesError", err)
	}
	want := []config.AccountlessProfile{{Unit: path(t, "loose/production/api"), Phase: config.PhasePlan, Profile: "{account}"}}
	if !slices.Equal(refusal.Accountless, want) || len(refusal.Conflicts) != 0 {
		t.Errorf("refusal = %+v, want accountless %+v alone", refusal, want)
	}
	if refusal.GuardFile != "account.hcl" {
		t.Errorf("refusal's guard file = %q, want the account guard's, account.hcl", refusal.GuardFile)
	}
}

// A profile made from an account's name, its guard file's folder, that no
// AWS config could name is refused as the run starts, never met once it's
// approved.
func TestPolicyRefusesAProfileAnAccountsNameMakesInvalid(t *testing.T) {
	for _, account := range []account.Name{"acme-prod ", "acme\x1bprod", "acme{prod}"} {
		t.Run(string(account), func(t *testing.T) {
			u := config.Unit{Path: path(t, "acme-prod/production/api"), Account: account}

			_, err := example(t).Policy(config.VerbPlan, []config.Unit{u})

			refusal, ok := errors.AsType[*config.ProfilesError](err)
			if !ok {
				t.Fatalf("Policy error = %v, want a ProfilesError", err)
			}
			want := []config.InvalidProfile{{Unit: u.Path, Phase: config.PhasePlan, Profile: config.ProfileName(account)}}
			if !slices.Equal(refusal.Invalid, want) || len(refusal.Conflicts) != 0 || len(refusal.Accountless) != 0 {
				t.Errorf("refusal = %+v, want invalid %+v alone", refusal, want)
			}
		})
	}
}

// 2.5.6: each unit's profiles are those its tier names for each phase,
// made from its account's name, profiles that differ between units each
// kept, and a phase its tier names none for missing.
func TestUnitProfilesAreEachUnitsOwn(t *testing.T) {
	us := []config.Unit{
		prodUnit(t, "acme-prod/production/api"),
		{Path: path(t, "acme-staging/production/api"), Account: "acme-staging"},
		prodUnit(t, "acme-prod/tools"),
	}

	got, err := example(t).UnitProfiles(us)

	want := []map[config.Phase]config.ProfileName{
		{config.PhasePlan: "acme-prod", config.PhaseApply: "acme-prod-apply", config.PhaseDeleteSignin: "acme-prod-delete"},
		{config.PhasePlan: "acme-staging", config.PhaseApply: "acme-staging-apply", config.PhaseDeleteSignin: "acme-staging-delete"},
		{},
	}
	if err != nil || !slices.EqualFunc(got, want, maps.Equal) {
		t.Errorf("UnitProfiles() = %v, %v; want %v", got, err, want)
	}
}

// A unit's profiles are refused as a policy's are: one made from the
// account of a unit with none, or from an account's name no AWS config
// could name.
func TestUnitProfilesRefuseAsAPolicyDoes(t *testing.T) {
	invalid := config.Unit{Path: path(t, "acme-prod/production/api"), Account: "acme{prod}"}
	accountless := config.Unit{Path: path(t, "acme-prod/production/db")}

	_, err := example(t).UnitProfiles([]config.Unit{invalid, accountless})

	refusal, ok := errors.AsType[*config.ProfilesError](err)
	if !ok || len(refusal.Invalid) != 3 || refusal.Invalid[0].Unit != invalid.Path || len(refusal.Accountless) != 3 || refusal.Accountless[0].Unit != accountless.Path {
		t.Errorf("UnitProfiles() error = %+v, want each phase of each unit refused", err)
	}
}

// Level is a policy's level for any units, those a policy would refuse
// included.
func TestLevelIsTheStrictestAcrossTheUnits(t *testing.T) {
	cfg := example(t)
	tests := []struct {
		name  string
		verb  config.Verb
		units []string
		want  config.Level
	}{
		{"an apply its tiers allow", config.VerbApply, []string{"acme-shared/tools"}, config.LevelAllow},
		{"an apply where one unit needs a person", config.VerbApply, []string{"acme-shared/tools", "acme-prod/production/api"}, config.LevelHuman},
		{"an apply a tier never allows", config.VerbApply, []string{"acme-prod/production/api", "legacy/vpc"}, config.LevelNever},
		{"a destroy the default leaves to a person", config.VerbDestroy, []string{"acme-shared/tools"}, config.LevelHuman},
		{"a plan of units in a never tier", config.VerbPlan, []string{"legacy/vpc"}, config.LevelAllow},
		{"no units", config.VerbApply, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cfg.Level(tt.verb, units(t, tt.units...)); got != tt.want {
				t.Errorf("Level(%s %v) = %q, want %q", tt.verb, tt.units, got, tt.want)
			}
		})
	}
}

// 6.1.3: a run may take the environment's own credentials where a tier,
// the default among them, names no profile for a phase the run's verb runs
// in it, as its start knows them: the plan's for any verb, the apply's for
// an apply the tier allows at all, or a destroy it allows freely.
func TestRunsWithEnvironmentWhereATierNamesNoProfileForAPhaseItRuns(t *testing.T) {
	named := []string{`plan_profile = "acme-prod"`, `apply_profile = "acme-prod-apply"`}
	everyNamed := block("default", append([]string{`apply = "allow"`, `destroy = "allow"`}, named...)...)
	tests := []struct {
		name  string
		src   string
		verbs []config.Verb
		want  bool
	}{
		{"no terrace.hcl", "", []config.Verb{config.VerbPlan}, true},
		{"every tier naming every profile", everyNamed + tier("production", "*/production/**", append([]string{`apply = "human"`}, named...)...),
			[]config.Verb{config.VerbPlan, config.VerbOutput, config.VerbApply, config.VerbDestroy}, false},
		{"a tier naming no plan profile, output", everyNamed + tier("tools", "tools/**", `apply_profile = "tools-apply"`),
			[]config.Verb{config.VerbOutput}, true},
		{"a tier naming no apply profile, never applying", everyNamed + tier("legacy", "legacy/**", `apply = "never"`, `destroy = "never"`, `plan_profile = "legacy"`),
			[]config.Verb{config.VerbPlan, config.VerbApply, config.VerbDestroy}, false},
		{"a tier naming no apply profile, applying", everyNamed + tier("sandbox", "*/sandbox/**", `apply = "allow"`, `plan_profile = "acme-prod"`),
			[]config.Verb{config.VerbApply}, true},
		{"a tier naming no apply profile, destroying with a person and a sign-in", everyNamed + tier("sandbox", "*/sandbox/**", `destroy = "human"`, `plan_profile = "acme-prod"`, `delete_signin = "acme-prod-delete"`),
			[]config.Verb{config.VerbDestroy}, false},
		{"a tier naming no apply profile, destroying with a person alone", everyNamed + tier("sandbox", "*/sandbox/**", `destroy = "human"`, `plan_profile = "acme-prod"`),
			[]config.Verb{config.VerbDestroy}, true},
		{"a tier naming no apply profile, destroying freely, among verbs", everyNamed + tier("sandbox", "*/sandbox/**", `apply = "never"`, `plan_profile = "acme-prod"`),
			[]config.Verb{config.VerbApply, config.VerbDestroy}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.Zero()
			if tt.src != "" {
				cfg = parse(t, tt.src)
			}
			if got := cfg.RunsWithEnvironment(tt.verbs...); got != tt.want {
				t.Errorf("RunsWithEnvironment(%v) = %t, want %t", tt.verbs, got, tt.want)
			}
		})
	}
}
