package config_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
)

const runTiers = `
default {
  apply   = "allow"
  destroy = "human"
}

tier "legacy" {
  match       = ["legacy/**"]
  apply       = "never"
  destroy     = "never"
  plan_args   = ["-lock=false"]
  output_args = ["-no-color"]
  plan_expiry = "2h"
}

tier "production" {
  match       = ["*/production/**"]
  apply       = "human"
  destroy     = "never"
  plan_args   = ["-parallelism=4"]
  plan_expiry = "30m"
}

tier "staging" {
  match = ["*/staging/**"]
  apply = "human"
}

tier "sandbox" {
  match       = ["*/sandbox/**"]
  plan_expiry = "15m"
}
`

func units(paths ...string) []config.Unit {
	us := make([]config.Unit, len(paths))
	for i, p := range paths {
		us[i] = config.Unit{Path: p}
	}
	return us
}

func policy(t *testing.T, cfg *config.Config, v config.Verb, us []config.Unit) config.Policy {
	t.Helper()
	p, err := cfg.Policy(v, us)
	if err != nil {
		t.Fatalf("Policy(%s): %v", v, err)
	}
	return p
}

// 2.S1, 2.S3, 2.4.1, 2.4.6: a run takes the strictest level across its
// units, and shows the strictest unit's tier, the first in the file between
// equals.
func TestPolicyTakesTheStrictest(t *testing.T) {
	cfg := parse(t, runTiers)
	tests := []struct {
		name      string
		verb      config.Verb
		units     []string
		level     config.Level
		tier      string
		strictest []string
	}{
		{
			name:  "2.S1: legacy refuses an apply of the root",
			verb:  config.Apply,
			units: []string{"acme-prod/production/api", "legacy/dns", "acme-prod/sandbox/app", "legacy/vpc"},
			level: config.Never, tier: "legacy", strictest: []string{"legacy/dns", "legacy/vpc"},
		},
		{
			name:  "2.S3: allow and human wait for a person",
			verb:  config.Apply,
			units: []string{"acme-prod/sandbox/app", "acme-prod/staging/app"},
			level: config.Human, tier: "staging", strictest: []string{"acme-prod/staging/app"},
		},
		{
			name:  "allow alone runs",
			verb:  config.Apply,
			units: []string{"acme-prod/sandbox/app", "acme-prod/tools"},
			level: config.Allow, tier: "sandbox", strictest: []string{"acme-prod/sandbox/app", "acme-prod/tools"},
		},
		{
			name:  "equally strict tiers show the first in the file",
			verb:  config.Apply,
			units: []string{"acme-prod/staging/app", "acme-prod/production/api"},
			level: config.Human, tier: "production", strictest: []string{"acme-prod/staging/app", "acme-prod/production/api"},
		},
		{
			name:  "the default comes after every tier",
			verb:  config.Destroy,
			units: []string{"acme-prod/tools", "acme-prod/staging/app"},
			level: config.Human, tier: "staging", strictest: []string{"acme-prod/tools", "acme-prod/staging/app"},
		},
		{
			name:  "destroy takes the destroy levels",
			verb:  config.Destroy,
			units: []string{"acme-prod/staging/app", "acme-prod/production/api"},
			level: config.Never, tier: "production", strictest: []string{"acme-prod/production/api"},
		},
		{
			name:  "plan is always allowed",
			verb:  config.Plan,
			units: []string{"acme-prod/production/api", "legacy/dns"},
			level: config.Allow, tier: "legacy", strictest: []string{"acme-prod/production/api", "legacy/dns"},
		},
		{
			name:  "output is always allowed",
			verb:  config.Output,
			units: []string{"legacy/dns"},
			level: config.Allow, tier: "legacy", strictest: []string{"legacy/dns"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := policy(t, cfg, tt.verb, units(tt.units...))
			if p.Level != tt.level || p.Tier != tt.tier || !reflect.DeepEqual(p.Strictest, tt.strictest) {
				t.Errorf("Policy = level %s, tier %s, strictest %v; want %s, %s, %v",
					p.Level, p.Tier, p.Strictest, tt.level, tt.tier, tt.strictest)
			}
		})
	}
}

// 2.4.3, 2.3.10: a run's plans expire at the shortest expiry among its
// units' tiers, an hour where a tier sets none.
func TestPolicyTakesTheShortestExpiry(t *testing.T) {
	cfg := parse(t, runTiers)
	tests := []struct {
		units []string
		want  time.Duration
	}{
		{[]string{"legacy/dns"}, 2 * time.Hour},
		{[]string{"acme-prod/tools"}, time.Hour},
		{[]string{"legacy/dns", "acme-prod/tools"}, time.Hour},
		{[]string{"legacy/dns", "acme-prod/production/api", "acme-prod/tools"}, 30 * time.Minute},
		{[]string{"acme-prod/production/api", "acme-prod/sandbox/app"}, 15 * time.Minute},
	}
	for _, tt := range tests {
		if got := policy(t, cfg, config.Plan, units(tt.units...)).Expiry; got != tt.want {
			t.Errorf("expiry of %v = %s, want %s", tt.units, got, tt.want)
		}
	}
}

// 2.S11, 2.4.4: a run's arguments are every tier's its units take, each
// tier's once, in file order.
func TestPolicyJoinsArgumentsInFileOrder(t *testing.T) {
	cfg := parse(t, runTiers)
	tests := []struct {
		name         string
		units        []string
		plan, output []string
	}{
		{
			name:  "2.S11: legacy's -lock=false reaches every unit",
			units: []string{"acme-prod/production/api", "legacy/dns", "legacy/vpc", "acme-prod/production/db"},
			plan:  []string{"-lock=false", "-parallelism=4"}, output: []string{"-no-color"},
		},
		{
			name:  "tiers with none add none",
			units: []string{"acme-prod/staging/app", "acme-prod/tools"},
		},
		{
			name:  "one tier",
			units: []string{"acme-prod/production/api"},
			plan:  []string{"-parallelism=4"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := policy(t, cfg, config.Plan, units(tt.units...))
			if !reflect.DeepEqual(p.PlanArgs, tt.plan) || !reflect.DeepEqual(p.OutputArgs, tt.output) {
				t.Errorf("args = plan %q, output %q; want %q, %q", p.PlanArgs, p.OutputArgs, tt.plan, tt.output)
			}
		})
	}
}

func TestPolicyArgumentsIncludeTheDefaultBlocksLast(t *testing.T) {
	cfg := parse(t, `
default {
  plan_args = ["-refresh=false"]
}
tier "legacy" {
  match     = ["legacy/**"]
  plan_args = ["-lock=false"]
}
`)
	p := policy(t, cfg, config.Plan, units("acme-prod/tools", "legacy/dns"))
	if want := []string{"-lock=false", "-refresh=false"}; !reflect.DeepEqual(p.PlanArgs, want) {
		t.Errorf("PlanArgs = %q, want %q", p.PlanArgs, want)
	}
}

func TestPolicyRefusesNoUnits(t *testing.T) {
	_, err := config.Zero().Policy(config.Plan, nil)
	if !errors.Is(err, config.ErrNoUnits) {
		t.Errorf("Policy(no units) error = %v, want ErrNoUnits", err)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindNoUnits {
		t.Errorf("kind = %q, want %q", kind, errkind.KindNoUnits)
	}
}

const profileTiers = `
tier "production" {
  match         = ["*/production/**"]
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
  delete_signin = "{account}-delete"
}

tier "shared" {
  match         = ["*/shared/**"]
  plan_profile  = "estate-read"
  apply_profile = "estate-apply"
}
`

func TestPolicyProfiles(t *testing.T) {
	cfg := parse(t, profileTiers)
	tests := []struct {
		name  string
		verb  config.Verb
		units []config.Unit
		want  config.Profiles
	}{
		{
			name:  "{account} filled by the unit's account",
			verb:  config.Apply,
			units: []config.Unit{{Path: "acme-prod/production/api", Account: "acme-prod"}, {Path: "acme-prod/production/db", Account: "acme-prod"}},
			want:  config.Profiles{Plan: "acme-prod", Apply: "acme-prod-apply", DeleteSignin: "acme-prod-delete"},
		},
		{
			name:  "one profile across accounts",
			verb:  config.Apply,
			units: []config.Unit{{Path: "acme-prod/shared/dns", Account: "acme-prod"}, {Path: "acme-staging/shared/dns", Account: "acme-staging"}},
			want:  config.Profiles{Plan: "estate-read", Apply: "estate-apply"},
		},
		{
			name:  "a plan needs the plan profile alone",
			verb:  config.Plan,
			units: []config.Unit{{Path: "acme-prod/production/api", Account: "acme-prod"}},
			want:  config.Profiles{Plan: "acme-prod"},
		},
		{
			name:  "no profile named",
			verb:  config.Apply,
			units: []config.Unit{{Path: "acme-prod/tools"}, {Path: "acme-staging/tools", Account: "acme-staging"}},
			want:  config.Profiles{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := policy(t, cfg, tt.verb, tt.units).Profiles; got != tt.want {
				t.Errorf("Profiles = %+v, want %+v", got, tt.want)
			}
		})
	}
}

// 2.S7, 2.4.5: units that need different profiles for one phase refuse the
// run, naming each account and the profile it needs.
func TestPolicyRefusesProfilesThatDiffer(t *testing.T) {
	cfg := parse(t, profileTiers)
	prodAPI := config.Unit{Path: "acme-prod/production/api", Account: "acme-prod"}
	prodDB := config.Unit{Path: "acme-prod/production/db", Account: "acme-prod"}
	stagingAPI := config.Unit{Path: "acme-staging/production/api", Account: "acme-staging"}
	tools := config.Unit{Path: "acme-prod/tools", Account: "acme-prod"}
	tests := []struct {
		name  string
		verb  config.Verb
		units []config.Unit
		want  []config.ProfileConflict
	}{
		{
			name:  "2.S7: an apply across two accounts",
			verb:  config.Apply,
			units: []config.Unit{prodAPI, stagingAPI, prodDB},
			want: []config.ProfileConflict{
				{Phase: config.PlanPhase, Needs: []config.ProfileNeed{
					{Account: "acme-prod", Profile: "acme-prod", Units: []string{prodAPI.Path, prodDB.Path}},
					{Account: "acme-staging", Profile: "acme-staging", Units: []string{stagingAPI.Path}},
				}},
				{Phase: config.ApplyPhase, Needs: []config.ProfileNeed{
					{Account: "acme-prod", Profile: "acme-prod-apply", Units: []string{prodAPI.Path, prodDB.Path}},
					{Account: "acme-staging", Profile: "acme-staging-apply", Units: []string{stagingAPI.Path}},
				}},
				{Phase: config.DeleteSigninPhase, Needs: []config.ProfileNeed{
					{Account: "acme-prod", Profile: "acme-prod-delete", Units: []string{prodAPI.Path, prodDB.Path}},
					{Account: "acme-staging", Profile: "acme-staging-delete", Units: []string{stagingAPI.Path}},
				}},
			},
		},
		{
			name:  "no profile against a named one",
			verb:  config.Plan,
			units: []config.Unit{tools, prodAPI},
			want: []config.ProfileConflict{
				{Phase: config.PlanPhase, Needs: []config.ProfileNeed{
					{Account: "acme-prod", Profile: "", Units: []string{tools.Path}},
					{Account: "acme-prod", Profile: "acme-prod", Units: []string{prodAPI.Path}},
				}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := cfg.Policy(tt.verb, tt.units)
			refusal, ok := errors.AsType[*config.ProfilesError](err)
			if !ok {
				t.Fatalf("Policy error = %v, want a ProfilesError", err)
			}
			if !reflect.DeepEqual(refusal.Conflicts, tt.want) || len(refusal.Accountless) != 0 {
				t.Errorf("refusal = %+v, want conflicts %+v", refusal, tt.want)
			}
			if kind, _ := errkind.Of(err); kind != errkind.KindProfiles {
				t.Errorf("kind = %q, want %q", kind, errkind.KindProfiles)
			}
		})
	}
}

func TestPolicyAllowsAPlanWhoseApplyProfilesDiffer(t *testing.T) {
	cfg := parse(t, `
tier "production" {
  match         = ["*/production/**"]
  plan_profile  = "estate-read"
  apply_profile = "{account}-apply"
}
`)
	us := []config.Unit{
		{Path: "acme-prod/production/api", Account: "acme-prod"},
		{Path: "acme-staging/production/api", Account: "acme-staging"},
	}
	if p := policy(t, cfg, config.Plan, us); p.Profiles.Plan != "estate-read" {
		t.Errorf("plan profile = %q, want estate-read", p.Profiles.Plan)
	}
	if _, err := cfg.Policy(config.Apply, us); err == nil {
		t.Error("an apply needing two apply profiles ran, want a refusal")
	}
}

// A profile made from the account of a unit with none is refused: too
// strict, never too loose.
func TestPolicyRefusesAnAccountProfileWithoutAnAccount(t *testing.T) {
	cfg := parse(t, profileTiers)
	_, err := cfg.Policy(config.Plan, []config.Unit{
		{Path: "acme-prod/production/api", Account: "acme-prod"},
		{Path: "loose/production/api"},
	})
	refusal, ok := errors.AsType[*config.ProfilesError](err)
	if !ok {
		t.Fatalf("Policy error = %v, want a ProfilesError", err)
	}
	want := []config.AccountlessProfile{{Unit: "loose/production/api", Phase: config.PlanPhase, Profile: "{account}"}}
	if !reflect.DeepEqual(refusal.Accountless, want) || len(refusal.Conflicts) != 0 {
		t.Errorf("refusal = %+v, want accountless %+v alone", refusal, want)
	}
}
