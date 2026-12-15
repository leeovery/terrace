package start_test

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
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

// withPlanArgs is the estate with a tier for */ops/** that plans with args,
// written as HCL, and allows a destroy.
func withPlanArgs(args string) string {
	return estate + "\ntier \"ops\" {\n  match     = [\"*/ops/**\"]\n  destroy   = \"allow\"\n  plan_args = " + args + "\n}\n"
}

// 4.1.1, 4.1.2, decision 55: a check that fails refuses the run with its
// kind, before any later check runs, and the run gets no code and no
// record. A refused version runs no find, a refused tier checks no login,
// and a refused login reads no config. The refusal is its check's, with
// nothing of Start's round it: the CLI words it, knowing the command.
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
		{
			name: "2.6.5 a target with no units settles no tier",
			arrange: func(_ *testing.T, w *world) {
				w.tg.SetDiscovery(terragrunt.Discovery{}, &terragrunt.NoUnitsError{Target: prodAPI})
			},
			verb: config.VerbPlan, target: prodAPI.String(), wantKind: errkind.KindNoUnits, wantCalls: toFind,
		},
		{
			name:    "2.S1 a tier that never applies checks no login",
			arrange: func(_ *testing.T, w *world) { w.discover(legacyDNS, prodAPI) },
			verb:    config.VerbApply, target: ".", wantKind: errkind.KindNever, wantCalls: toFind,
		},
		{
			name:    "2.S7 units needing different profiles check no login",
			arrange: func(_ *testing.T, w *world) { w.discover(prodAPI, stagingAPI) },
			verb:    config.VerbApply, target: ".", wantKind: errkind.KindProfiles, wantCalls: toFind,
		},
		{
			name:    "2.5.5 an apply of a unit with no guard file checks no login",
			arrange: func(_ *testing.T, w *world) { w.discover(toolsCI) },
			verb:    config.VerbApply, target: toolsCI.String(), wantKind: errkind.KindNoAccount, wantCalls: toFind,
		},
		{
			name: "4.3.13 plan arguments that change what terrace reads check no login",
			arrange: func(t *testing.T, w *world) {
				write(t, filepath.Join(w.root, repo.ConfigFile), withPlanArgs(`["-json"]`))
				w.discover(opsApp)
			},
			verb: config.VerbPlan, target: opsApp.String(), wantKind: errkind.KindConfig, wantCalls: toFind,
		},
		{
			name: "4.3.13 a destroy whose plan arguments narrow it checks no login",
			arrange: func(t *testing.T, w *world) {
				write(t, filepath.Join(w.root, repo.ConfigFile), withPlanArgs(`["-target=aws_s3_bucket.logs"]`))
				w.discover(opsApp)
			},
			verb: config.VerbDestroy, target: opsApp.String(), wantKind: errkind.KindConfig, wantCalls: toFind,
		},
		{
			name: "6.S2 a signed-out login reads no config",
			arrange: func(_ *testing.T, w *world) {
				w.discover(prodAPI)
				w.cloud.SignOut(profile("acme-prod"))
			},
			verb: config.VerbApply, target: prodAPI.String(), wantKind: errkind.KindSignedOut, wantCalls: toFind, wantLogins: 2,
		},
		{
			name: "2.S6 credentials in another account than the guard expects read no config",
			arrange: func(_ *testing.T, w *world) {
				w.discover(prodAPI)
				w.cloud.SetIdentity(cloud.Identity{Credentials: profile("acme-prod"), Account: accountIDs["acme-staging"]})
			},
			verb: config.VerbApply, target: prodAPI.String(), wantKind: errkind.KindAccountMismatch, wantCalls: toFind, wantLogins: 2,
		},
		{
			name: "config Terragrunt can't read checks no tools",
			arrange: func(_ *testing.T, w *world) {
				w.discover(prodAPI)
				w.tg.SetValidation(&terragrunt.Error{Dir: w.root, Said: "Unsupported argument", Err: errors.New("exit status 1")})
			},
			verb: config.VerbApply, target: prodAPI.String(), wantKind: errkind.KindConfig, wantCalls: toValidate, wantLogins: 2,
		},
		{
			name: "1.3.4 a unit's tool below its minimum finds no units again",
			arrange: func(_ *testing.T, w *world) {
				w.discover(prodAPI)
				w.tg.SetToolVersions(nil, &terragrunt.VersionError{Tool: terragrunt.ToolOpenTofu, Found: "1.6.2", Unit: prodAPI})
			},
			verb: config.VerbApply, target: prodAPI.String(), wantKind: errkind.KindVersion, wantCalls: toTools, wantLogins: 2,
		},
		{
			name: "4.1.11 units found otherwise under the run's environment get no record",
			arrange: func(_ *testing.T, w *world) {
				w.discover(prodAPI)
				w.tg.SetRediscovery(tgUnits(prodAPI, prodDatabase), nil)
			},
			verb: config.VerbApply, target: prodAPI.String(), wantKind: errkind.KindConfig, wantCalls: toRefind, wantLogins: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, estate)
			tt.arrange(t, w)

			_, err := w.start(t, tt.verb, tt.target)

			if kind, _ := errkind.Of(err); kind != tt.wantKind {
				t.Errorf("Start(%s %s) error = %v, of kind %q, want kind %q", tt.verb, tt.target, err, kind, tt.wantKind)
			}
			if strings.HasPrefix(err.Error(), "start ") {
				t.Errorf("Start(%s %s) error = %q, want its check's own, unwrapped", tt.verb, tt.target, err)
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

	if kind, _ := errkind.Of(err); !errors.Is(err, start.ErrNotARun) || kind != errkind.KindUsage || len(w.tg.Calls()) != 0 {
		t.Errorf("Start(output) error = %v, of kind %q, asking Terragrunt %v, want ErrNotARun, of kind usage, asking nothing", err, kind, w.tg.Calls())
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

// 4.3.13: plan arguments that change what terrace reads, and those that
// narrow a destroy's plan, refuse the run, naming them.
func TestStartRefusesPlanArgumentsNamingThem(t *testing.T) {
	t.Run("that change what terrace reads", func(t *testing.T) {
		w := newWorld(t, withPlanArgs(`["-lock=false", "-out=plan.tfplan"]`))
		w.discover(opsApp)

		_, err := w.start(t, config.VerbPlan, opsApp.String())

		if e, ok := errors.AsType[*terragrunt.PlanArgsError](err); !ok || !slices.Equal(e.Args, []string{"-out=plan.tfplan"}) {
			t.Errorf("Start() error = %v, want a *terragrunt.PlanArgsError naming -out=plan.tfplan", err)
		}
	})
	t.Run("that narrow a destroy", func(t *testing.T) {
		w := newWorld(t, withPlanArgs(`["-target=aws_s3_bucket.logs"]`))
		w.discover(opsApp)

		_, err := w.start(t, config.VerbDestroy, opsApp.String())

		if e, ok := errors.AsType[*terragrunt.NarrowedDestroyError](err); !ok || !slices.Equal(e.Args, []string{"-target=aws_s3_bucket.logs"}) {
			t.Errorf("Start() error = %v, want a *terragrunt.NarrowedDestroyError naming -target=aws_s3_bucket.logs", err)
		}
	})
}

// 4.3.13: arguments that narrow a plan narrow it, where it's not a
// destroy's.
func TestStartPlansWithArgumentsThatNarrowIt(t *testing.T) {
	w := newWorld(t, withPlanArgs(`["-target=aws_s3_bucket.logs"]`))
	w.discover(opsApp)

	started := w.started(t, config.VerbPlan, opsApp.String())

	if !slices.Equal(started.Policy.PlanArgs, []string{"-target=aws_s3_bucket.logs"}) {
		t.Errorf("the plan's arguments = %v, want -target=aws_s3_bucket.logs", started.Policy.PlanArgs)
	}
}

// 4.1.11: units the run's own environment finds otherwise than the first
// find refuse the run, naming the difference.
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

	want := cloud.AccountMismatchError{Unit: prodAPI, Credentials: profile("acme-prod"), Expected: accountIDs["acme-prod"], Found: accountIDs["acme-staging"], GuardFile: "account.hcl"}
	if e, ok := errors.AsType[*cloud.AccountMismatchError](err); !ok || *e != want {
		t.Errorf("Start() error = %v, want %+v", err, want)
	}
}

// 2.5.3: every account the run reaches is checked: credentials that reach
// one of them are refused on the other's unit.
func TestStartRefusesCredentialsThatReachOneOfTheRunsAccounts(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(opsApp, stagingApp)

	_, err := w.start(t, config.VerbApply, ".")

	want := cloud.AccountMismatchError{
		Unit: stagingApp, Credentials: cloud.EnvironmentCredentials(), Expected: accountIDs["acme-staging"], Found: accountIDs["acme-prod"], GuardFile: "account.hcl",
	}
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

// 6.3.2, 6.3.5, 6.S2: a signed-out login refuses the run with the cloud's
// own refusal, which gives the login command where signing in helps.
func TestStartRefusesASignedOutLogin(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(sharedDNS)
	setup := cloud.Profile{Name: "acme-shared", IdentityCenter: &cloud.IdentityCenter{
		Profile: "acme-shared", StartURL: "https://acme.awsapps.com/start", Region: "eu-west-1", AccountID: "777788889999", RoleName: "Apply",
	}}
	w.cloud.SetProfile(setup)
	w.cloud.SignOut(profile("acme-shared"))

	_, err := w.start(t, config.VerbApply, "acme-shared/shared")

	e, ok := errors.AsType[*cloud.SignedOutError](err)
	if !ok || e.Credentials != profile("acme-shared") || e.Login != setup.LoginCommand() || e.Login == "" {
		t.Errorf("Start() error = %v, want a *cloud.SignedOutError of acme-shared, with its login %q", err, setup.LoginCommand())
	}
}

// 6.S2, decision 55: a signed-out login is refused as such before the
// units' config is read, which under it would fail as config.
func TestStartRefusesASignedOutLoginBeforeReadingTheConfig(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI)
	w.cloud.SignOut(profile("acme-prod"))
	w.tg.SetValidation(&terragrunt.Error{Dir: w.root, Said: "get_aws_account_id: no valid credential sources", Err: errors.New("exit status 1")})

	_, err := w.start(t, config.VerbPlan, prodAPI.String())

	if _, ok := errors.AsType[*cloud.SignedOutError](err); !ok {
		t.Errorf("Start() error = %v, want a *cloud.SignedOutError", err)
	}
}

// 6.3.3: where the run names no profile, a signed-out environment refuses
// it as the environment's own credentials.
func TestStartRefusesTheEnvironmentsCredentialsSignedOut(t *testing.T) {
	w := newWorld(t, "")
	w.discover(prodAPI)
	w.cloud.SignOut(cloud.EnvironmentCredentials())

	_, err := w.start(t, config.VerbPlan, prodAPI.String())

	if e, ok := errors.AsType[*cloud.SignedOutError](err); !ok || !e.Credentials.IsEnvironment() {
		t.Errorf("Start() error = %v, want a *cloud.SignedOutError of the environment's own credentials", err)
	}
}

// AWS out of reach says nothing of the login: the start fails with the
// cloud's error, of kind cloud, naming the login it couldn't check.
func TestStartFailsWhereTheCloudIsOutOfReach(t *testing.T) {
	w := newWorld(t, estate)
	w.discover(prodAPI)
	w.cloud.OutOfReach(profile("acme-prod"))

	_, err := w.start(t, config.VerbPlan, prodAPI.String())

	check, ok := errors.AsType[*start.LoginError](err)
	if kind, _ := errkind.Of(err); !errors.Is(err, cloud.ErrOutOfReach) || kind != errkind.KindCloud || !ok || check.Credentials != profile("acme-prod") {
		t.Errorf("Start() error = %v, want cloud.ErrOutOfReach in a *start.LoginError of profile acme-prod, of kind cloud", err)
	}
}

func equalNeeds(got, want []config.ProfileNeed) bool {
	return slices.EqualFunc(got, want, func(a, b config.ProfileNeed) bool {
		return a.Account == b.Account && a.Profile == b.Profile && slices.Equal(a.Units, b.Units)
	})
}

// 2.5.3, 5.1.3: a destroy a person approves checks the account of its apply
// profile where its tier names no delete sign-in, as it runs under it, and
// not where it names one.
func TestStartChecksADestroysApplyProfileAccountWhereNoSignInIsNamed(t *testing.T) {
	tests := []struct {
		name    string
		config  string
		refused bool
	}{
		{"no delete sign-in named", estate, true},
		{"a delete sign-in named", signedEstate, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, tt.config)
			w.discover(sharedDNS)
			w.cloud.SetIdentity(cloud.Identity{Credentials: profile("acme-shared-apply"), Account: accountIDs["acme-prod"]})

			_, err := w.start(t, config.VerbDestroy, sharedDNS.String())

			if _, ok := errors.AsType[*cloud.AccountMismatchError](err); ok != tt.refused {
				t.Errorf("Start(destroy %s) error = %v, want refused for the apply profile's account %t", sharedDNS, err, tt.refused)
			}
		})
	}
}
