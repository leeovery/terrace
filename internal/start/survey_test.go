package start_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// A survey finds the units under its folder as a start does, each with its
// account, and starts nothing: it runs no unit, asks the cloud nothing and
// records no run.
func TestSurveyFindsTheUnitsAsAStartDoes(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI, prodDatabase)

	got, err := w.starter().Survey(t.Context(), start.SurveyInput{Cwd: w.root, Target: "acme-prod/production"})

	if err != nil {
		t.Fatalf("Survey() error = %v", err)
	}
	if !slices.Equal(got.Paths(), []unit.Path{prodAPI, prodDatabase}) || got.Root != w.root || got.Accounts[prodAPI].ID != accountIDs["acme-prod"] {
		t.Errorf("Survey() = %+v, want acme-prod's two units, each in acme-prod", got)
	}
	if got.Target != path("acme-prod/production") {
		t.Errorf("Survey() target = %s, want acme-prod/production, as the target was found", got.Target)
	}
	if d := w.tg.Discovered(); len(d) != 1 || d[0].Target != path("acme-prod/production") || d[0].Flags != (terragrunt.Flags{}) {
		t.Errorf("Survey() discovered %+v, want acme-prod/production alone, with no flags", d)
	}
	if calls := w.tg.Calls(); !slices.Equal(calls, toFind) || w.logins() != 0 || len(w.runs(t)) != 0 {
		t.Errorf("Survey() called %v, asked %d logins and recorded %d runs; want %v and nothing else", calls, w.logins(), len(w.runs(t)), toFind)
	}
}

// A survey of the whole repo surveys its root, wherever it runs from.
func TestSurveyOfTheWholeRepoSurveysTheRoot(t *testing.T) {
	w := newWorld(t, estate)

	_, err := w.starter().Survey(t.Context(), start.SurveyInput{Cwd: filepath.Join(w.root, "acme-prod"), Whole: true})

	if d := w.tg.Discovered(); err != nil || len(d) != 1 || !d[0].Target.IsRoot() {
		t.Errorf("Survey() = %v, discovering %+v; want the root", err, d)
	}
}

// A survey refuses as a start does, at the first check that fails.
func TestSurveyRefusesAsAStartDoes(t *testing.T) {
	tests := []struct {
		name      string
		arrange   func(*testing.T, *world)
		wantKind  errkind.Kind
		wantCalls []string
	}{
		{name: "of a Terragrunt below its minimum", arrange: func(t *testing.T, w *world) {
			w.tg.SetTerragruntVersion(version(t, "1.0.0"), &terragrunt.VersionError{Tool: terragrunt.ToolTerragrunt, Found: "1.0.0"})
		}, wantKind: errkind.KindVersion, wantCalls: toVersion},
		{name: "of a config terrace can't read", arrange: func(t *testing.T, w *world) {
			write(t, filepath.Join(w.root, repo.ConfigFile), "default {\n  apply = \"alow\"\n}\n")
		}, wantKind: errkind.KindConfig, wantCalls: toVersion},
		{name: "of a folder with no units", arrange: func(_ *testing.T, w *world) {
			w.tg.SetDiscovery(terragrunt.Discovery{}, &terragrunt.NoUnitsError{Target: prodAPI})
		}, wantKind: errkind.KindNoUnits, wantCalls: toFind},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, estate)
			tt.arrange(t, w)

			_, err := w.starter().Survey(t.Context(), start.SurveyInput{Cwd: w.root, Target: prodAPI.String()})

			if kind, _ := errkind.Of(err); kind != tt.wantKind || !slices.Equal(w.tg.Calls(), tt.wantCalls) {
				t.Errorf("Survey() = %v (kind %q), calling %v; want kind %q, calling %v", err, kind, w.tg.Calls(), tt.wantKind, tt.wantCalls)
			}
		})
	}
}

// withOutputArgs is the estate with a tier for */reports/** that gives
// output its own arguments.
const withOutputArgs = estate + `
tier "reports" {
  match       = ["*/reports/**"]
  output_args = ["-no-color"]
}
`

// 4.1.10: output makes a plan's every check before it reads, as a start
// makes them: its units are those the plan profile's environment finds
// again, in their order with their dependencies, read with the plan profile
// (6.1.2) and every output_args of the tiers its units take (2.3.9), once
// its login is checked (6.3.2). It records no run.
func TestReadMakesAPlansChecks(t *testing.T) {
	w := newWorld(t, withOutputArgs)
	reports := path("acme-prod/reports/eu-west-1/daily")
	w.discover(prodAPI, reports)
	again := []terragrunt.Unit{{Path: reports}, {Path: prodAPI, Dependencies: []unit.Path{reports}}}
	w.tg.SetRediscovery(again, nil)

	got, err := w.starter().Read(t.Context(), start.SurveyInput{Cwd: w.root, Target: "acme-prod"})

	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if got.Target != path("acme-prod") || got.Identity.Name() == "" {
		t.Errorf("Read() target = %s, identity %+v; want acme-prod, as the target was found, and the repo's identity", got.Target, got.Identity)
	}
	if got.Policy.Profiles[config.PhasePlan] != "acme-prod" || !slices.Equal(got.Policy.OutputArgs, []string{"-no-color"}) {
		t.Errorf("Read() policy = %+v, want acme-prod's plan profile and -no-color", got.Policy)
	}
	if got.Input.Profile != "acme-prod" || got.Input.Root != w.root || fmt.Sprint(got.Input.Units) != fmt.Sprint(again) {
		t.Errorf("Read() input = %+v, want the units found again, under acme-prod, from %s", got.Input, w.root)
	}
	if calls := w.tg.Calls(); !slices.Equal(calls, toRefind) || w.tg.Validated()[0].Profile != "acme-prod" {
		t.Errorf("Read() called %v, validating %+v; want %v, under acme-prod", calls, w.tg.Validated(), toRefind)
	}
	if n := w.cloud.IdentityCalls(profile("acme-prod")); n != 1 || w.logins() != 1 || len(w.runs(t)) != 0 {
		t.Errorf("Read() asked acme-prod's login %d times, %d logins in all, and recorded %d runs; want one, one and none",
			n, w.logins(), len(w.runs(t)))
	}
}

// Output refuses what a plan of its units would refuse before it plans,
// at the check that refuses it: profiles that differ, which one Terragrunt
// call can't read with; a login signed out; credentials in another account
// than the guard expects; config Terragrunt can't validate; and a unit's
// tool below its minimum.
func TestReadRefusesWhatAPlanWould(t *testing.T) {
	tests := []struct {
		name      string
		arrange   func(*world)
		units     []unit.Path
		wantKind  errkind.Kind
		wantCalls []string
	}{
		{"2.4.5 of profiles that differ", func(*world) {}, []unit.Path{prodAPI, stagingAPI}, errkind.KindProfiles, toFind},
		{"6.3.2 of a login signed out", func(w *world) { w.cloud.SignOut(profile("acme-prod")) }, []unit.Path{prodAPI}, errkind.KindSignedOut, toFind},
		{"2.5.3 of another account", func(w *world) {
			w.cloud.SetIdentity(cloud.Identity{Credentials: profile("acme-prod"), Account: accountIDs["acme-staging"]})
		}, []unit.Path{prodAPI}, errkind.KindAccountMismatch, toFind},
		{"4.1.10 of config Terragrunt can't validate", func(w *world) {
			w.tg.SetValidation(&terragrunt.Error{Dir: w.root, Said: "Unsupported argument", Err: errors.New("exit status 1")})
		}, []unit.Path{prodAPI}, errkind.KindConfig, toValidate},
		{"1.3.4 of a unit's tool below its minimum", func(w *world) {
			w.tg.SetToolVersions(nil, &terragrunt.VersionError{Tool: terragrunt.ToolOpenTofu, Found: "1.6.2", Unit: prodAPI})
		}, []unit.Path{prodAPI}, errkind.KindVersion, toTools},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, estate)
			w.discover(tt.units...)
			tt.arrange(w)

			got, err := w.starter().Read(t.Context(), start.SurveyInput{Cwd: w.root, Target: "."})

			if kind, _ := errkind.Of(err); kind != tt.wantKind || !slices.Equal(w.tg.Calls(), tt.wantCalls) {
				t.Errorf("Read() = %v (kind %q), calling %v; want kind %q, calling %v", err, kind, w.tg.Calls(), tt.wantKind, tt.wantCalls)
			}
			if len(got.Accounts) != len(tt.units) {
				t.Errorf("Read() refused gives accounts %v, want each of %v's, for the refusal's next steps", got.Accounts, tt.units)
			}
		})
	}
}

// 2.5.5: an output of a unit with no guard file above it runs without the
// account check.
func TestReadOfAUnitWithNoAccountChecksNoAccount(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(toolsCI)
	w.cloud.SetIdentity(cloud.Identity{Credentials: cloud.EnvironmentCredentials(), Account: accountIDs["acme-shared"]})

	_, err := w.starter().Read(t.Context(), start.SurveyInput{Cwd: w.root, Target: toolsCI.String()})

	if err != nil {
		t.Errorf("Read() of %s = %v, want no account check", toolsCI, err)
	}
}

// An empty target is a usage error, before anything is checked, for a run
// of any verb, a read and a survey alike: the root is named by a path, as
// any folder is, never by nothing.
func TestAnEmptyTargetIsAUsageError(t *testing.T) {
	tests := []struct {
		name string
		ask  func(*testing.T, *world, string) error
	}{
		{"a plan", startOf(config.VerbPlan)},
		{"an apply", startOf(config.VerbApply)},
		{"a destroy", startOf(config.VerbDestroy)},
		{"a read", func(t *testing.T, w *world, cwd string) error {
			t.Helper()
			_, err := w.starter().Read(t.Context(), start.SurveyInput{Cwd: cwd})
			return err
		}},
		{"a survey", func(t *testing.T, w *world, cwd string) error {
			t.Helper()
			_, err := w.starter().Survey(t.Context(), start.SurveyInput{Cwd: cwd})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, estate)
			w.discover(prodAPI)

			err := tt.ask(t, w, filepath.Join(w.root, "acme-prod"))

			if kind, _ := errkind.Of(err); !errors.Is(err, start.ErrNoTarget) || kind != errkind.KindUsage {
				t.Errorf("error = %v, kind %q; want ErrNoTarget, of kind usage", err, kind)
			}
			if calls := w.tg.Calls(); len(calls) != 0 || w.logins() != 0 || len(w.runs(t)) != 0 {
				t.Errorf("called %v, asked %d logins and recorded %d runs; want nothing", calls, w.logins(), len(w.runs(t)))
			}
		})
	}
}

// startOf starts a run of verb with an empty target from cwd.
func startOf(verb config.Verb) func(*testing.T, *world, string) error {
	return func(t *testing.T, w *world, cwd string) error {
		t.Helper()
		_, err := w.startIn(t, cwd, verb, "")
		return err
	}
}
