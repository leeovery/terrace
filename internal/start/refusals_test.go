package start_test

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
	"github.com/leeovery/terrace/internal/unit"
)

// The calls a start makes of Terragrunt, by name, in order, up to each
// check.
var (
	toVersion  = []string{terragrunttest.CallTerragruntVersion}
	toFind     = append(slices.Clone(toVersion), terragrunttest.CallDiscover)
	toValidate = append(slices.Clone(toFind), terragrunttest.CallValidate)
	toTools    = append(slices.Clone(toValidate), terragrunttest.CallToolVersions)
	toRefind   = append(slices.Clone(toTools), terragrunttest.CallRediscover)
)

// 4.1.1, 4.1.2, decision 55: a check that fails refuses the run with its
// kind, before any later check runs, and the run gets no code and no
// record. A refused version runs no find, and a refused tier checks no
// login.
func TestStartRefusesAtTheFirstCheckThatFails(t *testing.T) {
	tests := []struct {
		name       string
		arrange    func(*testing.T, *world)
		verb       config.Verb
		target     string
		wantKind   errkind.Kind
		wantCalls  []string
		wantLogins int
	}{
		{
			name: "1.3.3 a Terragrunt below its minimum runs no find",
			arrange: func(t *testing.T, w *world) {
				w.tg.SetTerragruntVersion(version(t, "1.0.0"), &terragrunt.VersionError{
					Tool: terragrunt.ToolTerragrunt, Found: "1.0.0", Minimum: terragrunt.ToolTerragrunt.Minimum(),
				})
			},
			verb: config.VerbPlan, target: prodAPI.String(), wantKind: errkind.KindVersion, wantCalls: toVersion,
		},
		{
			name: "2.S5 a config terrace can't read runs no find",
			arrange: func(t *testing.T, w *world) {
				write(t, filepath.Join(w.root, repo.ConfigFile), "default {\n  apply = \"alow\"\n}\n")
			},
			verb: config.VerbPlan, target: prodAPI.String(), wantKind: errkind.KindConfig, wantCalls: toVersion,
		},
		{"2.6.5 a target with no units settles no tier", func(_ *testing.T, w *world) {
			w.tg.SetDiscovery(terragrunt.Discovery{}, &terragrunt.NoUnitsError{Target: prodAPI})
		}, config.VerbPlan, prodAPI.String(), errkind.KindNoUnits, toFind, 0},
		{"2.S1 a tier that never applies checks no config and no login", func(_ *testing.T, w *world) {
			w.discover(legacyDNS, prodAPI)
		}, config.VerbApply, ".", errkind.KindNever, toFind, 0},
		{"2.S7 units needing different profiles check no config and no login", func(_ *testing.T, w *world) {
			w.discover(prodAPI, stagingAPI)
		}, config.VerbApply, ".", errkind.KindProfiles, toFind, 0},
		{"2.5.5 an apply of a unit with no guard file checks no config and no login", func(_ *testing.T, w *world) {
			w.discover(toolsCI)
		}, config.VerbApply, toolsCI.String(), errkind.KindNoAccount, toFind, 0},
		{"config Terragrunt can't read checks no tools", func(_ *testing.T, w *world) {
			w.discover(prodAPI)
			w.tg.SetValidation(&terragrunt.Error{Dir: w.root, Said: "Unsupported argument", Err: errors.New("exit status 1")})
		}, config.VerbApply, prodAPI.String(), errkind.KindConfig, toValidate, 0},
		{"1.3.4 a unit's tool below its minimum finds no units again", func(_ *testing.T, w *world) {
			w.discover(prodAPI)
			w.tg.SetToolVersions(nil, &terragrunt.VersionError{Tool: terragrunt.ToolOpenTofu, Found: "1.6.2", Unit: prodAPI})
		}, config.VerbApply, prodAPI.String(), errkind.KindVersion, toTools, 0},
		{"decision 55 units found otherwise under the run's environment check no login", func(_ *testing.T, w *world) {
			w.discover(prodAPI)
			w.tg.SetRediscovery(tgUnits(prodAPI, prodDatabase), nil)
		}, config.VerbApply, prodAPI.String(), errkind.KindConfig, toRefind, 0},
		{"6.S2 a signed-out login checks no other", func(_ *testing.T, w *world) {
			w.discover(prodAPI)
			w.cloud.SignOut(profile("acme-prod"))
		}, config.VerbApply, prodAPI.String(), errkind.KindSignedOut, toRefind, 1},
		{"2.S6 credentials in another account than the guard expects", func(_ *testing.T, w *world) {
			w.discover(prodAPI)
			w.cloud.SetIdentity(cloud.Identity{Credentials: profile("acme-prod"), Account: accountIDs["acme-staging"]})
		}, config.VerbApply, prodAPI.String(), errkind.KindAccountMismatch, toRefind, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, estate)
			tt.arrange(t, w)

			_, err := w.start(t, tt.verb, tt.target)

			if kind, _ := errkind.Of(err); kind != tt.wantKind {
				t.Errorf("Start(%s %s) error = %v, of kind %q, want kind %q", tt.verb, tt.target, err, kind, tt.wantKind)
			}
			if got := w.tg.Calls(); !slices.Equal(got, tt.wantCalls) {
				t.Errorf("Start(%s %s) asked Terragrunt %v, want %v", tt.verb, tt.target, got, tt.wantCalls)
			}
			if got := w.logins(); got != tt.wantLogins {
				t.Errorf("Start(%s %s) checked %d logins, want %d", tt.verb, tt.target, got, tt.wantLogins)
			}
			if runs := w.runs(t); len(runs) != 0 {
				t.Errorf("Start(%s %s), refused, left %d runs, want none", tt.verb, tt.target, len(runs))
			}
		})
	}
}

// 2.1.2: a folder in no repo is refused before anything is found.
func TestStartRefusesAFolderInNoRepo(t *testing.T) {
	w := newWorld(t, estate)
	elsewhere := filepath.Join(w.base, "elsewhere")
	mkdir(t, elsewhere)

	_, err := w.startIn(t, elsewhere, config.VerbPlan, ".")

	if _, ok := errors.AsType[*repo.NoRepoError](err); !ok {
		t.Errorf("Start() in a folder in no repo error = %v, want a *repo.NoRepoError", err)
	}
	if got := w.tg.Calls(); !slices.Equal(got, toVersion) {
		t.Errorf("Start() in a folder in no repo asked Terragrunt %v, want %v", got, toVersion)
	}
}

func TestStartRefusesAVerbThatStartsNoRun(t *testing.T) {
	w := newWorld(t, estate)

	_, err := w.start(t, config.VerbOutput, prodAPI.String())

	if !errors.Is(err, start.ErrNotARun) || len(w.tg.Calls()) != 0 {
		t.Errorf("Start(output) error = %v, asking Terragrunt %v, want ErrNotARun, asking nothing", err, w.tg.Calls())
	}
}

// 2.3.6, 2.S1: a tier that never allows the verb refuses the run, naming
// the tier and its units.
func TestStartRefusesANeverTierNamingItsUnits(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(legacyDNS, prodAPI)

	_, err := w.start(t, config.VerbApply, ".")

	e, ok := errors.AsType[*config.NeverError](err)
	if !ok {
		t.Fatalf("Start(apply .) error = %v, want a *config.NeverError", err)
	}
	if len(e.Tiers) != 1 || e.Tiers[0].Tier != "legacy" || !slices.Equal(e.Tiers[0].Units, []unit.Path{legacyDNS}) {
		t.Errorf("Start(apply .) refused %+v, want the legacy tier with %s", e.Tiers, legacyDNS)
	}
}

// Decision 50: a unit its exclude block leaves out still counts toward the
// run's tiers.
func TestStartCountsAUnitItsExcludeBlockLeavesOut(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(legacyDNS, sandboxApp)
	w.tg.Exclude("all", legacyDNS)

	_, err := w.start(t, config.VerbApply, ".")

	if _, ok := errors.AsType[*config.NeverError](err); !ok {
		t.Errorf("Start(apply .) of an excluded unit in a never tier error = %v, want a *config.NeverError", err)
	}
}

// 2.4.5, 2.S7: units that need different profiles for one phase refuse
// the run, naming each account and the profile it needs.
func TestStartRefusesUnitsThatNeedDifferentProfiles(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI, stagingAPI)

	_, err := w.start(t, config.VerbApply, ".")

	e, ok := errors.AsType[*config.ProfilesError](err)
	if !ok {
		t.Fatalf("Start(apply .) error = %v, want a *config.ProfilesError", err)
	}
	want := []config.ProfileNeed{
		{Account: "acme-prod", Profile: "acme-prod-apply", Units: []unit.Path{prodAPI}},
		{Account: "acme-staging", Profile: "acme-staging-apply", Units: []unit.Path{stagingAPI}},
	}
	i := slices.IndexFunc(e.Conflicts, func(c config.ProfileConflict) bool { return c.Phase == config.PhaseApply })
	if i < 0 || !equalNeeds(e.Conflicts[i].Needs, want) {
		t.Errorf("Start(apply .) refused %+v, want the apply phase needing %+v", e.Conflicts, want)
	}
}

// 2.5.5: with the guard set, an apply of a unit with no guard file is
// refused, naming the unit.
func TestStartRefusesAnApplyOfAUnitWithNoGuardFile(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(sandboxApp, toolsCI)

	_, err := w.start(t, config.VerbApply, ".")

	if e, ok := errors.AsType[*config.NoAccountError](err); !ok || !slices.Equal(e.Units, []unit.Path{toolsCI}) {
		t.Errorf("Start(apply .) error = %v, want a *config.NoAccountError naming %s", err, toolsCI)
	}
}

// Decision 55: units the run's own environment finds otherwise than the
// first find refuse the run, naming the difference.
func TestStartRefusesUnitsFoundOtherwiseUnderTheRunsEnvironment(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI, prodDatabase)
	w.tg.SetRediscovery(tgUnits(prodAPI, stagingAPI), nil)

	_, err := w.start(t, config.VerbPlan, "acme-prod/production")

	e, ok := errors.AsType[*terragrunt.ChangedUnitsError](err)
	if !ok || !slices.Equal(e.Added, []unit.Path{stagingAPI}) || !slices.Equal(e.Gone, []unit.Path{prodDatabase}) {
		t.Errorf("Start() error = %v, want a *terragrunt.ChangedUnitsError adding %s and losing %s", err, stagingAPI, prodDatabase)
	}
}

// 2.5.3, 2.S6: credentials in another account than the units' guard file
// expects refuse the run, naming the unit, both IDs and the profile.
func TestStartRefusesCredentialsInAnotherAccount(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI)
	w.cloud.SetIdentity(cloud.Identity{Credentials: profile("acme-prod"), Account: accountIDs["acme-staging"]})

	_, err := w.start(t, config.VerbPlan, prodAPI.String())

	want := cloud.AccountMismatchError{Unit: prodAPI, Credentials: profile("acme-prod"), Expected: accountIDs["acme-prod"], Found: accountIDs["acme-staging"]}
	if e, ok := errors.AsType[*cloud.AccountMismatchError](err); !ok || *e != want {
		t.Errorf("Start() error = %v, want %+v", err, want)
	}
}

// 2.5.3: an apply checks the account of its apply profile too.
func TestStartRefusesAnApplyProfileInAnotherAccount(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI)
	w.cloud.SetIdentity(cloud.Identity{Credentials: profile("acme-prod-apply"), Account: accountIDs["acme-shared"]})

	_, err := w.start(t, config.VerbApply, prodAPI.String())

	if e, ok := errors.AsType[*cloud.AccountMismatchError](err); !ok || e.Credentials != profile("acme-prod-apply") {
		t.Errorf("Start() error = %v, want a *cloud.AccountMismatchError of acme-prod-apply", err)
	}
}

// 6.3.2, 6.3.5, 6.S2: a signed-out login refuses the run with what its
// login command is made from: the profile, and whether it's set up for
// Identity Center.
func TestStartRefusesASignedOutLogin(t *testing.T) {
	tests := []struct {
		name               string
		setup              *cloud.IdentityCenter
		wantIdentityCenter bool
	}{
		{"set up for Identity Center", &cloud.IdentityCenter{Profile: "acme-shared", StartURL: "https://acme.awsapps.com/start", Region: "eu-west-1", AccountID: "777788889999", RoleName: "Apply"}, true},
		{"set up otherwise", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, estate)
			w.discover(sharedDNS)
			w.cloud.SetProfile(cloud.Profile{Name: "acme-shared", IdentityCenter: tt.setup})
			w.cloud.SignOut(profile("acme-shared"))

			_, err := w.start(t, config.VerbApply, "acme-shared/shared")

			e, ok := errors.AsType[*start.SignedOutError](err)
			if !ok {
				t.Fatalf("Start() error = %v, want a *start.SignedOutError", err)
			}
			if e.Credentials != profile("acme-shared") || e.IdentityCenter != tt.wantIdentityCenter || !errors.Is(e, cloud.ErrExpired) {
				t.Errorf("Start() refused %+v, want acme-shared, Identity Center %v, expired", e, tt.wantIdentityCenter)
			}
		})
	}
}

// 6.3.3: where the run names no profile, a signed-out environment refuses
// it as the environment's own credentials, asking the AWS config nothing.
func TestStartRefusesTheEnvironmentsCredentialsSignedOut(t *testing.T) {
	w := newWorld(t, "")
	w.discover(prodAPI)
	w.cloud.SignOut(cloud.EnvironmentCredentials())

	_, err := w.start(t, config.VerbPlan, prodAPI.String())

	if e, ok := errors.AsType[*start.SignedOutError](err); !ok || !e.Credentials.IsEnvironment() || e.IdentityCenter {
		t.Errorf("Start() error = %v, want a *start.SignedOutError of the environment's own credentials", err)
	}
}

// A cloud out of reach says nothing of the login: the start fails with the
// cloud's error, not a refusal of a kind.
func TestStartFailsWhereTheCloudIsOutOfReach(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI)
	w.cloud.OutOfReach(profile("acme-prod"))

	_, err := w.start(t, config.VerbPlan, prodAPI.String())

	if _, kinded := errkind.Of(err); !errors.Is(err, cloud.ErrOutOfReach) || kinded {
		t.Errorf("Start() error = %v, want cloud.ErrOutOfReach, of no kind", err)
	}
}

func equalNeeds(got, want []config.ProfileNeed) bool {
	return slices.EqualFunc(got, want, func(a, b config.ProfileNeed) bool {
		return a.Account == b.Account && a.Profile == b.Profile && slices.Equal(a.Units, b.Units)
	})
}
