package launch

import (
	"context"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/engine"
	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

var update = flag.Bool("update", false, "write testdata/spec.json from what the tests encode")

func mustPath(s string) unit.Path {
	p, err := unit.ParsePath(s)
	if err != nil {
		panic(err)
	}
	return p
}

var (
	vpc      = mustPath("acme-prod/production/vpc")
	database = mustPath("acme-prod/production/database")
)

// production is the policy of a tier that needs a person, naming a
// profile for each phase.
func production() config.Policy {
	return config.Policy{
		Level:      config.LevelHuman,
		Tier:       "production",
		Strictest:  []unit.Path{vpc, database},
		Expiry:     time.Hour,
		PlanArgs:   []string{"-lock=false"},
		OutputArgs: []string{"-no-color"},
		Profiles: map[config.Phase]config.ProfileName{
			config.PhasePlan:         "acme-prod",
			config.PhaseApply:        "acme-prod-apply",
			config.PhaseDeleteSignin: "acme-prod-delete",
		},
	}
}

// fullSpec is a spec with every field set: a plan, whose offer applies at
// production's level.
func fullSpec() engine.Spec {
	acmeProd := account.Account{Name: "acme-prod", Dir: mustPath("acme-prod"), File: mustPath("acme-prod/account.hcl"), ID: "111122223333"}
	return engine.Spec{
		Root:  "/home/acme/infra",
		Units: []terragrunt.Unit{{Path: vpc}, {Path: database, Dependencies: []unit.Path{vpc}}},
		Policy: config.Policy{
			Level: config.LevelAllow, Tier: "production", Strictest: []unit.Path{vpc}, Expiry: 30 * time.Minute,
			Profiles: map[config.Phase]config.ProfileName{config.PhasePlan: "acme-prod"},
		},
		Apply:        production(),
		Accounts:     map[unit.Path]account.Account{vpc: acmeProd, database: acmeProd},
		SourceMap:    map[string]string{"git::https://github.com/acme/modules.git": "/home/acme/modules"},
		Parallelism:  4,
		Holding:      plan.DataHolding{Added: []string{"terraform_data"}},
		DeleteSignIn: engine.DeleteSignIn{Profile: "acme-prod-delete", Account: "111122223333", PermissionSet: "DeleteAccess", Region: "eu-west-2"},
	}
}

// The spec's stored form is pinned: a run's process reads what its start
// wrote, and a field whose form changes shows here.
func TestSpecKeepsItsStoredForm(t *testing.T) {
	got, err := encodeSpec(fullSpec())
	if err != nil {
		t.Fatalf("encodeSpec() error = %v", err)
	}
	golden := filepath.Join("testdata", "spec.json")
	if *update {
		if err := os.WriteFile(golden, append(got, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(got)+"\n" != string(want) {
		t.Errorf("encodeSpec() =\n%s\nwant\n%s", got, want)
	}
}

// A spec reads back as it was written, an apply's with no offer too.
func TestSpecReadsBackAsWritten(t *testing.T) {
	apply := fullSpec()
	apply.Policy, apply.Apply = production(), config.Policy{}
	apply.Accounts, apply.SourceMap, apply.Holding, apply.DeleteSignIn = nil, nil, plan.DataHolding{}, engine.DeleteSignIn{}
	tests := []struct {
		name string
		spec engine.Spec
	}{
		{"a plan with every field set", fullSpec()},
		{"an apply with no offer, accounts or settings", apply},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := encodeSpec(tt.spec)
			if err != nil {
				t.Fatal(err)
			}

			got, err := decodeSpec(b)

			if err != nil || !reflect.DeepEqual(got, tt.spec) {
				t.Errorf("decodeSpec(encodeSpec()) = %+v, %v, want %+v", got, err, tt.spec)
			}
		})
	}
}

func TestDecodeSpecRefusesWhatDoesntRead(t *testing.T) {
	stored, err := encodeSpec(fullSpec())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name, from, to string
	}{
		{"a unit path that isn't one", `"path":"acme-prod/production/vpc"`, `"path":"../vpc"`},
		{"a dependency that isn't one", `"dependencies":["acme-prod/production/vpc"]`, `"dependencies":["/vpc"]`},
		{"a level that isn't one", `"level":"human"`, `"level":"maybe"`},
		{"an expiry that isn't one", `"expiry":"1h0m0s"`, `"expiry":"an hour"`},
		{"a phase that isn't one", `"delete_signin":"acme-prod-delete"`, `"deletes":"acme-prod-delete"`},
		{"an account's folder that isn't one", `"dir":"acme-prod"`, `"dir":"/acme-prod"`},
		{"not JSON", `{`, `[`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			broken := strings.Replace(string(stored), tt.from, tt.to, 1)
			if broken == string(stored) {
				t.Fatalf("the stored spec holds no %s", tt.from)
			}

			if _, err := decodeSpec([]byte(broken)); err == nil {
				t.Errorf("decodeSpec(%s) = nil error, want one", broken)
			}
		})
	}
}

// specOf maps the start's facts into what the engine runs with: a plan's
// offer is its apply's policy, and the data-holding types added to the
// list terrace ships.
func TestSpecOfMapsTheStart(t *testing.T) {
	want := fullSpec()
	s := start.Started{
		Root:        want.Root,
		Units:       want.Units,
		Policy:      want.Policy,
		Offer:       want.Apply,
		Accounts:    want.Accounts,
		SourceMap:   want.SourceMap,
		Parallelism: want.Parallelism,
		DataHolding: want.Holding.Added,
	}

	got, err := specOf(t.Context(), profilesOf("acme-prod-delete"), s)

	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("specOf() = %+v, %v, want %+v", got, err, want)
	}
}

// 5.1.6, 5.5.1: the delete sign-in is set up where the tier its apply runs
// under names one, and the AWS config makes that profile an Identity
// Center sign-in of its own; a plan's is its offer's. A profile with no
// sign-in, one that assumes a role on top, one that signs in through
// another's, or one whose sign-in is incomplete, isn't set up, so nothing
// can approve the run's deletes, rather than its sign-in failing after the
// click. The keys act in the apply profile's
// region, as a normal apply does, or failing that the profile's own.
func TestSpecOfSaysWhetherTheDeleteSignInIsSetUp(t *testing.T) {
	unnamed := production()
	delete(unnamed.Profiles, config.PhaseDeleteSignin)
	setUp := engine.DeleteSignIn{Profile: "acme-prod-delete", Account: "111122223333", PermissionSet: "DeleteAccess", Region: "eu-west-2"}
	tests := []struct {
		name     string
		started  start.Started
		profiles fakeProfiles
		want     engine.DeleteSignIn
	}{
		{"named, and in the AWS config", start.Started{Policy: production()}, profilesOf("acme-prod-delete"), setUp},
		{"named, and in the AWS config with no sign-in of its own", start.Started{Policy: production()},
			profilesOf("acme-prod-delete").as(func(p *cloud.Profile) { p.IdentityCenter = nil }), engine.DeleteSignIn{}},
		{"named, assuming a role on top", start.Started{Policy: production()},
			profilesOf("acme-prod-delete").as(func(p *cloud.Profile) { p.RoleARN = "arn:aws:iam::111122223333:role/Delete" }), engine.DeleteSignIn{}},
		{"named, signing in through another profile's", start.Started{Policy: production()},
			profilesOf("acme-prod-delete").as(func(p *cloud.Profile) { p.IdentityCenter.Profile = "acme-sso" }), engine.DeleteSignIn{}},
		{"named, with a sign-in that names no permission set", start.Started{Policy: production()},
			profilesOf("acme-prod-delete").as(func(p *cloud.Profile) { p.IdentityCenter.RoleName = "" }), engine.DeleteSignIn{}},
		{"named, beside an apply profile naming a region, in the apply profile's", start.Started{Policy: production()},
			profilesOf("acme-prod-delete", "acme-prod-apply"), engine.DeleteSignIn{Profile: "acme-prod-delete", Account: "111122223333", PermissionSet: "DeleteAccess", Region: "eu-west-1"}},
		{"named, beside an apply profile naming none, in its own", start.Started{Policy: production()},
			profilesOf("acme-prod-delete", "acme-prod-apply").as(func(p *cloud.Profile) {
				if p.Name == "acme-prod-apply" {
					p.Region = ""
				}
			}), setUp},
		{"named, and not in the AWS config", start.Started{Policy: production()}, profilesOf("acme-prod"), engine.DeleteSignIn{}},
		{"named by none", start.Started{Policy: unnamed}, profilesOf("acme-prod-delete"), engine.DeleteSignIn{}},
		{"a plan's offer's", start.Started{Policy: config.Policy{Level: config.LevelAllow}, Offer: production()}, profilesOf("acme-prod-delete"), setUp},
		{"a plan whose offer is refused", start.Started{Policy: config.Policy{Level: config.LevelAllow}}, profilesOf("acme-prod-delete"), engine.DeleteSignIn{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := specOf(t.Context(), tt.profiles, tt.started)

			if err != nil || got.DeleteSignIn != tt.want {
				t.Errorf("specOf().DeleteSignIn = %+v, %v, want %+v", got.DeleteSignIn, err, tt.want)
			}
		})
	}
}

// An AWS config that can't be read keeps the run from starting: whether
// its deletes can be approved can't be told.
func TestSpecOfFailsWhereTheAWSConfigCantBeRead(t *testing.T) {
	profiles := fakeProfiles{err: cloud.ErrBadProfile}

	_, err := specOf(t.Context(), profiles, start.Started{Policy: production()})

	if !errors.Is(err, cloud.ErrBadProfile) {
		t.Errorf("specOf() error = %v, want cloud.ErrBadProfile", err)
	}
}

// fakeProfiles is an AWS config holding the profiles it names: the delete
// sign-in's an Identity Center profile of acme-prod's DeleteAccess
// permission set in eu-west-2, and any other in eu-west-1; each as changed
// by shape, where it's set.
type fakeProfiles struct {
	names []config.ProfileName
	shape func(*cloud.Profile)
	err   error
}

func profilesOf(names ...config.ProfileName) fakeProfiles { return fakeProfiles{names: names} }

// as is f, its profiles changed by shape.
func (f fakeProfiles) as(shape func(*cloud.Profile)) fakeProfiles {
	f.shape = shape
	return f
}

func (f fakeProfiles) Profile(_ context.Context, name config.ProfileName) (cloud.Profile, bool, error) {
	if f.err != nil {
		return cloud.Profile{}, false, f.err
	}
	if !slices.Contains(f.names, name) {
		return cloud.Profile{}, false, nil
	}
	p := cloud.Profile{Name: name, Region: "eu-west-1"}
	if name == "acme-prod-delete" {
		p.Region = "eu-west-2"
		p.IdentityCenter = &cloud.IdentityCenter{Profile: name, Session: "acme", StartURL: "https://my-sso-portal.awsapps.com/start", Region: "eu-west-1", AccountID: "111122223333", RoleName: "DeleteAccess"}
	}
	if f.shape != nil {
		f.shape(&p)
	}
	return p, true, nil
}
