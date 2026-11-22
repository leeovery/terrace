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
		DeleteSignIn: engine.DeleteSignIn{Profile: "acme-prod-delete", Account: "111122223333", PermissionSet: "DeleteAccess"},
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
// under names one, and the AWS config has that profile; a plan's is its
// offer's. Its keys must act as the permission set the profile's own
// Identity Center sign-in names, in its account: a profile with none has
// no role whose keys the run takes.
func TestSpecOfSaysWhetherTheDeleteSignInIsSetUp(t *testing.T) {
	unnamed := production()
	delete(unnamed.Profiles, config.PhaseDeleteSignin)
	setUp := engine.DeleteSignIn{Profile: "acme-prod-delete", Account: "111122223333", PermissionSet: "DeleteAccess"}
	tests := []struct {
		name     string
		started  start.Started
		profiles fakeProfiles
		want     engine.DeleteSignIn
	}{
		{"named, and in the AWS config", start.Started{Policy: production()}, profilesOf("acme-prod-delete"), setUp},
		{"named, and in the AWS config with no sign-in of its own", start.Started{Policy: production()},
			fakeProfiles{names: []config.ProfileName{"acme-prod-delete"}, keysOnly: true}, engine.DeleteSignIn{Profile: "acme-prod-delete"}},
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

// fakeProfiles is an AWS config holding the profiles it names, each an
// Identity Center profile of acme-prod's DeleteAccess permission set, or
// where keysOnly says, one with no sign-in of its own.
type fakeProfiles struct {
	names    []config.ProfileName
	keysOnly bool
	err      error
}

func profilesOf(names ...config.ProfileName) fakeProfiles { return fakeProfiles{names: names} }

func (f fakeProfiles) Profile(_ context.Context, name config.ProfileName) (cloud.Profile, bool, error) {
	if f.err != nil {
		return cloud.Profile{}, false, f.err
	}
	if !slices.Contains(f.names, name) {
		return cloud.Profile{}, false, nil
	}
	p := cloud.Profile{Name: name}
	if !f.keysOnly {
		p.IdentityCenter = &cloud.IdentityCenter{Profile: name, AccountID: "111122223333", RoleName: "DeleteAccess"}
	}
	return p, true, nil
}
