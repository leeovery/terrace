package start_test

import (
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
	"github.com/leeovery/terrace/internal/unit"
)

// 4.1.1, 4.1.8, 2.4.6, 2.7.1, 2.S10: a clean start records the run's start,
// its units in run order and named from its target, the region they share
// named once, and its facts.
func TestStartRecordsTheRunsStartAndFacts(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI, prodDatabase)
	w.tg.SetRediscovery([]terragrunt.Unit{{Path: prodDatabase}, {Path: prodAPI, Dependencies: []unit.Path{prodDatabase}}}, nil)

	started := w.started(t, config.VerbApply, "acme-prod/production")

	st, err := started.Run.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := seam.RunStarted{
		Code:   started.Run.Code(),
		Verb:   config.VerbApply,
		Target: path("acme-prod/production"),
		By:     seam.ByAgent,
		Tier:   "production",
		Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelNever},
		Units:  []seam.Unit{{Path: prodDatabase, Name: "database"}, {Path: prodAPI, Name: "api"}},
		Region: "eu-west-1",
		Count:  2,
		Host:   here,
	}
	if !reflect.DeepEqual(st.RunStarted, want) {
		t.Errorf("the recorded start = %+v, want %+v", st.RunStarted, want)
	}
	facts, err := started.Run.Facts()
	if err != nil {
		t.Fatal(err)
	}
	wantFacts := record.Facts{
		Tools: []record.Tool{{Name: "Terragrunt", Version: "1.1.6"}, {Name: "OpenTofu", Version: "1.12.1"}},
		Phases: []record.PhaseFacts{
			{Phase: config.PhasePlan, Profile: "acme-prod"},
			{Phase: config.PhaseApply, Profile: "acme-prod-apply"},
		},
		Root: w.root,
	}
	if !reflect.DeepEqual(facts, wantFacts) {
		t.Errorf("the recorded facts = %+v, want %+v", facts, wantFacts)
	}
}

// 4.1.8: the facts name Terragrunt, then each tool the units run at each
// version, once, versions in their own order.
func TestStartRecordsEveryToolTheUnitsRun(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI, prodDatabase, sandboxApp, opsApp)
	w.tg.SetToolVersions(map[unit.Path]terragrunt.ToolVersion{
		prodAPI:      {Tool: terragrunt.ToolOpenTofu, Version: version(t, "1.10.0")},
		prodDatabase: {Tool: terragrunt.ToolOpenTofu, Version: version(t, "1.9.0")},
		sandboxApp:   {Tool: terragrunt.ToolTerraform, Version: version(t, "1.9.0")},
		opsApp:       {Tool: terragrunt.ToolOpenTofu, Version: version(t, "1.10.0")},
	}, nil)

	started := w.started(t, config.VerbPlan, "acme-prod")

	facts, err := started.Run.Facts()
	if err != nil {
		t.Fatal(err)
	}
	want := []record.Tool{
		{Name: "Terragrunt", Version: "1.1.6"}, {Name: "OpenTofu", Version: "1.9.0"}, {Name: "OpenTofu", Version: "1.10.0"}, {Name: "Terraform", Version: "1.9.0"},
	}
	if !reflect.DeepEqual(facts.Tools, want) {
		t.Errorf("the recorded tools = %+v, want %+v", facts.Tools, want)
	}
}

// What the run's process needs comes back with the run: its units as the
// run's own environment found them, the root, its policy, and the config's
// settings for its runs.
func TestStartGivesWhatTheRunsProcessNeeds(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI, prodDatabase)
	rediscovered := []terragrunt.Unit{{Path: prodDatabase}, {Path: prodAPI, Dependencies: []unit.Path{prodDatabase}}}
	w.tg.SetRediscovery(rediscovered, nil)

	started := w.started(t, config.VerbApply, "acme-prod/production")

	if !reflect.DeepEqual(started.Units, rediscovered) {
		t.Errorf("Started.Units = %+v, want the second find's %+v", started.Units, rediscovered)
	}
	if started.Root != w.root {
		t.Errorf("Started.Root = %q, want %q", started.Root, w.root)
	}
	wantProfiles := map[config.Phase]config.ProfileName{
		config.PhasePlan: "acme-prod", config.PhaseApply: "acme-prod-apply", config.PhaseDeleteSignin: "acme-prod-delete",
	}
	if p := started.Policy; p.Level != config.LevelHuman || !maps.Equal(p.Profiles, wantProfiles) {
		t.Errorf("Started.Policy = %+v, want human, with profiles %v", p, wantProfiles)
	}
	if started.Parallelism != 10 || !slices.Equal(started.DataHolding, []string{"terraform_data"}) || started.SourceMap != nil {
		t.Errorf("Started = parallelism %d, data holding %v, source map %v, want 10, [terraform_data], none without --local",
			started.Parallelism, started.DataHolding, started.SourceMap)
	}
	if started.Offer.Level != "" || started.OfferRefused != nil {
		t.Errorf("an apply's Offer = %+v, refused %v, want none", started.Offer, started.OfferRefused)
	}
}

// 4.1.1, decision 55: a start checks Terragrunt's version, finds the units,
// then validates their config, checks their tools and finds them again,
// in that order.
func TestStartAsksTerragruntInOrder(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI)

	w.started(t, config.VerbApply, prodAPI.String())

	want := []string{
		terragrunttest.CallTerragruntVersion, terragrunttest.CallDiscover,
		terragrunttest.CallValidate, terragrunttest.CallToolVersions, terragrunttest.CallRediscover,
	}
	if got := w.tg.Calls(); !slices.Equal(got, want) {
		t.Errorf("Start() asked Terragrunt %v, want %v", got, want)
	}
}

// Decision 55, 6.2: the units' config, their tools and their second find are
// read under the plan profile's clean environment, the second find of the
// units the first found.
func TestStartChecksTheUnitsUnderThePlanProfile(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodDatabase, prodAPI)

	w.started(t, config.VerbApply, "acme-prod/production")

	validated, versioned, rediscovered := w.tg.Validated(), w.tg.Versioned(), w.tg.Rediscovered()
	if len(validated) != 1 || len(versioned) != 1 || len(rediscovered) != 1 {
		t.Fatalf("Start() validated %d, versioned %d and rediscovered %d times, want once each", len(validated), len(versioned), len(rediscovered))
	}
	if validated[0].Profile != "acme-prod" || versioned[0].Profile != "acme-prod" || rediscovered[0].Profile != "acme-prod" {
		t.Errorf("Start() checked under profiles %q, %q and %q, want acme-prod for each",
			validated[0].Profile, versioned[0].Profile, rediscovered[0].Profile)
	}
	if found := rediscovered[0].Found; !slices.Equal(found, []unit.Path{prodDatabase, prodAPI}) {
		t.Errorf("Start() found again what %v found, want the first find's", found)
	}
	if validated[0].Root != w.root || rediscovered[0].Repo.Root != w.root {
		t.Errorf("Start() checked in %q and %q, want the root %q", validated[0].Root, rediscovered[0].Repo.Root, w.root)
	}
}

// 3.2.1–3.2.3: the flags narrow or widen the find as Terragrunt's filters
// do, and --local takes the config's source map; the run records them.
func TestStartFindsAndRecordsAsItsFlagsSay(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI)
	flags := seam.Flags{WithDeps: true, Local: true, Affected: true}

	started, err := w.starter().Start(t.Context(), start.Input{
		Verb: config.VerbPlan, Target: prodAPI.String(), Cwd: w.root, Flags: flags, By: seam.ByYou,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = started.Lease.Close() })

	wantMap := map[string]string{"git::https://github.com/acme/modules.git": "../modules"}
	if d := w.tg.Discovered(); len(d) != 1 || d[0].Flags != (terragrunt.Flags{WithDeps: true, Affected: true}) || d[0].Target != prodAPI {
		t.Errorf("Start() discovered %+v, want %s with deps and affected", d, prodAPI)
	}
	if v := w.tg.Validated(); len(v) != 1 || !maps.Equal(v[0].SourceMap, wantMap) {
		t.Errorf("Start() validated %+v, want the source map %v", v, wantMap)
	}
	if !maps.Equal(started.SourceMap, wantMap) {
		t.Errorf("Started.SourceMap = %v, want %v", started.SourceMap, wantMap)
	}
	st, err := started.Run.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if st.Flags != flags || st.By != seam.ByYou {
		t.Errorf("the recorded start = flags %+v, by %s, want %+v, by you", st.Flags, st.By, flags)
	}
}

// 2.4.1, 2.S3: a folder whose units need a person and none waits for a
// person, shown in the stricter tier.
func TestStartTakesTheStrictestTierAcrossTheUnits(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(sandboxApp, prodAPI)

	started := w.started(t, config.VerbApply, "acme-prod")

	if started.Policy.Level != config.LevelHuman || started.Policy.Tier != "production" {
		t.Errorf("Started.Policy = %s in %s, want human in production", started.Policy.Level, started.Policy.Tier)
	}
}

// 2.3.7, 2.S4: a unit in a tier that sets only destroy applies as the
// default allows, with no question.
func TestStartTakesTheDefaultsApplyForATierThatSetsOnlyDestroy(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(sharedDNS)

	started := w.started(t, config.VerbApply, "acme-shared/shared")

	st, err := started.Run.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if started.Policy.Level != config.LevelAllow || st.Levels.Apply != config.LevelAllow || st.Needs != seam.NeedNone {
		t.Errorf("an apply in a tier that sets only destroy = %s, recorded %+v, needs %q, want allow, needing none",
			started.Policy.Level, st.Levels, st.Needs)
	}
}

// 4.7.3: a plan's offer is approved at the apply's level across every unit,
// which the record keeps, though the tier a plan shows is the first in the
// file.
func TestStartGivesAPlanItsOffersPolicy(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(sandboxApp, prodAPI)

	started := w.started(t, config.VerbPlan, "acme-prod")

	st, err := started.Run.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if started.OfferRefused != nil || started.Offer.Level != config.LevelHuman || started.Offer.Profiles[config.PhaseApply] != "acme-prod-apply" {
		t.Errorf("a plan's Offer = %+v, refused %v, want human, applying as acme-prod-apply", started.Offer, started.OfferRefused)
	}
	if st.Tier != "sandbox" || st.Levels.Apply != config.LevelHuman {
		t.Errorf("the recorded plan = tier %s, levels %+v, want sandbox, apply human", st.Tier, st.Levels)
	}
}

// 2.3.8, 2.4.4, 2.S11: a plan runs over a tier that never applies, every
// tier's plan arguments its own, and its offer refused as the apply would be.
func TestStartPlansWhereTheApplyIsNeverAllowed(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(legacyDNS, prodAPI)

	started := w.started(t, config.VerbPlan, ".")

	if !slices.Equal(started.Policy.PlanArgs, []string{"-lock=false"}) {
		t.Errorf("the plan's arguments = %v, want [-lock=false]", started.Policy.PlanArgs)
	}
	if _, ok := errors.AsType[*config.NeverError](started.OfferRefused); !ok || started.Offer.Level != "" {
		t.Errorf("the plan's Offer = %+v, refused %v, want it refused with a *config.NeverError", started.Offer, started.OfferRefused)
	}
}

// 2.5.5: with the guard set, a plan of a unit with no guard file runs, with
// no account to check, and its offer is refused as the apply would be.
func TestStartPlansAUnitWithNoGuardFile(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(toolsCI)

	started := w.started(t, config.VerbPlan, toolsCI.String())

	if e, ok := errors.AsType[*config.NoAccountError](started.OfferRefused); !ok || !slices.Equal(e.Units, []unit.Path{toolsCI}) {
		t.Errorf("the plan's offer refused %v, want a *config.NoAccountError naming %s", started.OfferRefused, toolsCI)
	}
}

// 2.6.2, 2.S9: a stack's units are matched to tiers by their generated
// paths.
func TestStartMatchesAStacksUnitsByTheirGeneratedPaths(t *testing.T) {
	w := newWorld(t, estate)
	generated := path("acme-prod/production/eu-west-1/.terragrunt-stack/queue")
	w.discover(generated)

	started := w.started(t, config.VerbApply, "acme-prod/production")

	st, err := started.Run.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if st.Tier != "production" || len(st.Units) != 1 || st.Units[0].Path != generated {
		t.Errorf("the recorded start = tier %s, units %+v, want production, the generated %s", st.Tier, st.Units, generated)
	}
}

// 6.2.1, 6.S1: the record names the variables the plan's clean environment
// removes, never their values, a stray profile and keys among them; a
// plan's offer records nothing until it's taken.
func TestStartRecordsTheVariablesTheCleanEnvironmentRemoves(t *testing.T) {
	w := newWorld(t, estate)
	w.environ = append(w.environ, "AWS_ACCESS_KEY_ID=AKIAIOSFODNN7EXAMPLE", "AWS_PROFILE=admin", "TF_VAR_account_id=444455556666")
	w.discover(prodAPI)

	started := w.started(t, config.VerbPlan, prodAPI.String())

	facts, err := started.Run.Facts()
	if err != nil {
		t.Fatal(err)
	}
	want := []record.PhaseFacts{{Phase: config.PhasePlan, Profile: "acme-prod", Unset: []string{"AWS_ACCESS_KEY_ID", "AWS_PROFILE", "TF_VAR_account_id"}}}
	if !reflect.DeepEqual(facts.Phases, want) {
		t.Errorf("the recorded phases = %+v, want %+v", facts.Phases, want)
	}
}

// 6.1.3, 6.2.3, 6.S3: with no terrace.hcl, a plan runs with the
// environment's own credentials, which the clean environment keeps, and
// the record says so.
func TestStartPlansWithTheEnvironmentsCredentialsWhereNoProfileIsNamed(t *testing.T) {
	w := newWorld(t, "")
	w.environ = append(w.environ, "AWS_ACCESS_KEY_ID=AKIAIOSFODNN7EXAMPLE", "TF_VAR_region=eu-west-1")
	w.discover(prodAPI)

	started := w.started(t, config.VerbPlan, prodAPI.String())

	facts, err := started.Run.Facts()
	if err != nil {
		t.Fatal(err)
	}
	want := []record.PhaseFacts{{Phase: config.PhasePlan, Unset: []string{"TF_VAR_region"}}}
	if !reflect.DeepEqual(facts.Phases, want) {
		t.Errorf("the recorded phases = %+v, want %+v, the environment's credentials kept", facts.Phases, want)
	}
	if v := w.tg.Validated(); len(v) != 1 || v[0].Profile != "" {
		t.Errorf("Start() validated %+v, want once, under no profile", v)
	}
}

// 6.2.2, 6.2.6: a run that names no profile still goes without
// Terragrunt's IAM role and auth variables, which would move its account.
func TestStartRemovesTerragruntsRoleWhereNoProfileIsNamed(t *testing.T) {
	w := newWorld(t, "")
	w.environ = append(w.environ, "TG_IAM_ASSUME_ROLE=arn:aws:iam::444455556666:role/admin", "TERRAGRUNT_IAM_ROLE=arn:aws:iam::444455556666:role/admin")
	w.discover(prodAPI)

	started := w.started(t, config.VerbPlan, prodAPI.String())

	facts, err := started.Run.Facts()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"TERRAGRUNT_IAM_ROLE", "TG_IAM_ASSUME_ROLE"}; len(facts.Phases) != 1 || !slices.Equal(facts.Phases[0].Unset, want) {
		t.Errorf("the recorded phases = %+v, want the plan's removing %v", facts.Phases, want)
	}
}

// 5.1.3, 6.1.1: a destroy that waits for a person, in a tier that names a
// delete sign-in, runs under it, so its record names the plan's
// credentials alone; one in a tier that names none, or one its tier
// allows, names its apply's too.
func TestStartRecordsTheCredentialsEachPhaseOfADestroyRunsWith(t *testing.T) {
	tests := []struct {
		name   string
		config string
		target unit.Path
		want   []record.PhaseFacts
	}{
		{"waiting for a person and a sign-in", signedEstate, sharedDNS, []record.PhaseFacts{{Phase: config.PhasePlan, Profile: "acme-shared"}}},
		{"waiting for a person alone", estate, sharedDNS, []record.PhaseFacts{
			{Phase: config.PhasePlan, Profile: "acme-shared"}, {Phase: config.PhaseApply, Profile: "acme-shared-apply"},
		}},
		{"its tier allows", estate, sandboxApp, []record.PhaseFacts{
			{Phase: config.PhasePlan, Profile: "acme-prod"}, {Phase: config.PhaseApply, Profile: "acme-prod-apply"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, tt.config)
			w.discover(tt.target)

			started := w.started(t, config.VerbDestroy, tt.target.String())

			facts, err := started.Run.Facts()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(facts.Phases, tt.want) {
				t.Errorf("a destroy %s recorded phases %+v, want %+v", tt.name, facts.Phases, tt.want)
			}
		})
	}
}

// 4.1.12: the units --affected found removed on the branch come back with
// the run, which runs none of them.
func TestStartGivesTheUnitsRemovedOnTheBranch(t *testing.T) {
	w := newWorld(t, estate)
	gone := path("acme-prod/production/eu-west-1/queue")
	w.tg.SetDiscovery(terragrunt.Discovery{Units: tgUnits(prodAPI), Removed: []unit.Path{gone}}, nil)

	started := w.started(t, config.VerbPlan, "acme-prod/production")

	if !slices.Equal(started.Removed, []unit.Path{gone}) || len(started.Units) != 1 {
		t.Errorf("Started = removed %v, units %+v, want %s removed, %s alone run", started.Removed, started.Units, gone, prodAPI)
	}
}

// 2.6.5, 4.1.12: a target whose every changed unit was removed is refused,
// naming what was removed.
func TestStartRefusesATargetWhoseChangedUnitsWereAllRemoved(t *testing.T) {
	w := newWorld(t, estate)
	gone := path("acme-prod/production/eu-west-1/queue")
	w.tg.SetDiscovery(terragrunt.Discovery{Removed: []unit.Path{gone}},
		&terragrunt.NoUnitsError{Target: path("acme-prod/production"), Affected: true, Removed: []unit.Path{gone}})

	_, err := w.start(t, config.VerbPlan, "acme-prod/production")

	if e, ok := errors.AsType[*terragrunt.NoUnitsError](err); !ok || !slices.Equal(e.Removed, []unit.Path{gone}) {
		t.Errorf("Start() error = %v, want a *terragrunt.NoUnitsError naming %s removed", err, gone)
	}
}

// 2.5.7: a guard file at the root names its account after the repo, so
// every worktree's runs reach the same profile.
func TestStartNamesTheRootsAccountAfterTheRepo(t *testing.T) {
	tools := estate + "\ntier \"tools\" {\n  match        = [\"tools/**\"]\n  plan_profile = \"{account}\"\n}\n"
	w := newWorld(t, tools)
	second := w.checkout(t, "infra-agent", tools)
	write(t, filepath.Join(second, "account.hcl"), "locals {\n  account_id = \"777788889999\"\n}\n")
	w.cloud.SetIdentity(cloud.Identity{Credentials: profile("infra"), Account: "777788889999"})
	w.discover(toolsCI)

	_, err := w.startIn(t, second, config.VerbPlan, toolsCI.String())
	if err != nil {
		t.Fatal(err)
	}

	if got := w.cloud.IdentityCalls(profile("infra")); got != 1 {
		t.Errorf("a plan of %s from worktree infra-agent checked profile infra %d times, want once", toolsCI, got)
	}
}

// 4.1.4, 4.S19: a code a kept run has is never given again.
func TestStartNeverGivesAKeptRunsCode(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(sandboxApp)
	w.now = epoch.AddDate(0, 0, -20)
	w.codes = []seam.Code{"k7f2"}
	old := w.started(t, config.VerbPlan, sandboxApp.String())
	if err := old.Lease.Close(); err != nil {
		t.Fatal(err)
	}
	w.now = epoch
	w.codes = []seam.Code{"k7f2", "m5k3"}

	started := w.started(t, config.VerbPlan, sandboxApp.String())

	if got := started.Run.Code(); got != "m5k3" {
		t.Errorf("a new run beside k7f2, kept from 20 days ago, got code %s, want m5k3", got)
	}
}

// 4.1.7: who starts the run is the caller's to say.
func TestStartRecordsWhoStartedTheRun(t *testing.T) {
	for _, by := range seam.Bys() {
		t.Run(string(by), func(t *testing.T) {
			w := newWorld(t, estate)
			w.discover(sandboxApp)
			w.codes = []seam.Code{"k7f2"}

			started, err := w.starter().Start(t.Context(), start.Input{Verb: config.VerbPlan, Target: sandboxApp.String(), Cwd: w.root, By: by})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = started.Lease.Close() })

			st, err := started.Run.State(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if st.By != by {
				t.Errorf("a run started by %s is recorded by %s", by, st.By)
			}
		})
	}
}

func version(t *testing.T, s string) terragrunt.Version {
	t.Helper()
	v, err := terragrunt.ParseVersion(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
