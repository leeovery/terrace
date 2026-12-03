package lists_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/cloudtest"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// guarded is a survey of the estate: acme-prod's production units, its
// sandbox, acme-staging's staging unit, and a unit with no account.
func guarded(t *testing.T) *surveyor {
	t.Helper()
	return &surveyor{survey: surveyOf(t, estate,
		map[unit.Path]account.Account{prodAPI: prod, prodDB: prod, sandboxApp: prod, stagingAPI: staging},
		prodAPI, stagingAPI, prodDB, sandboxApp, toolsCI)}
}

// everyday is guarded's cloud: signedIn's, with acme-prod's apply and
// sandbox profiles signed in to acme-prod, and the environment's own
// credentials there too; acme-prod's everyday credentials can delete, and
// acme-staging's can't.
func everyday() *cloudtest.Fake {
	c := signedIn()
	for _, creds := range []cloud.Credentials{
		cloud.ProfileCredentials("acme-prod-apply"), cloud.ProfileCredentials("acme-prod-sandbox"), cloud.EnvironmentCredentials(),
	} {
		c.SetIdentity(cloud.Identity{Credentials: creds, Account: prod.ID})
	}
	c.SetWriteAccess(cloud.WriteAccess{Account: prod.ID, CanDelete: cloud.CanDeleteYes, Deleters: []string{"ApplyAccess"}, CheckedAt: epoch})
	c.SetWriteAccess(cloud.WriteAccess{Account: staging.ID, CanDelete: cloud.CanDeleteNo, CheckedAt: epoch})
	return c
}

func accounts(t *testing.T, s *surveyor, c cloud.Cloud) []lists.Account {
	t.Helper()
	got, err := lister(s, &tg{}, c, records(t, nil)).Accounts(t.Context(), root, nil)
	if err != nil {
		t.Fatalf("Accounts() error = %v", err)
	}
	return got
}

var (
	canDelete = lists.Write{CanDelete: cloud.CanDeleteYes, Deleters: []string{"ApplyAccess"}, CheckedAt: epoch}
	noGate    = lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedNoGate}}
)

// design/terminal-ui.md, "The delete sign-in and write access": a delete
// sign-in not set up names the sso-session its account's everyday profile
// signs in with, the Identity Center it would sign in through; one set up
// names none, as it needs no setting up.
func TestADeleteSigninNotSetUpNamesItsAccountsSession(t *testing.T) {
	c := everyday()
	c.SetProfile(cloud.Profile{Name: "acme-staging", IdentityCenter: &cloud.IdentityCenter{
		Profile: "acme-staging", Session: "acme", StartURL: "https://my-sso-portal.awsapps.com/start", Region: "eu-west-1",
		AccountID: staging.ID, RoleName: "ReadOnlyAccess",
	}})

	got := accounts(t, guarded(t), c)

	if d := got[1].DeleteSignins; len(d) != 1 || d[0].SetUp() || d[0].Session != "acme" {
		t.Errorf("acme-staging's delete sign-ins = %+v, want one not set up, in the acme session", d)
	}
	if d := got[0].DeleteSignins; len(d) != 1 || !d[0].SetUp() || d[0].Session != "" {
		t.Errorf("acme-prod's delete sign-ins = %+v, want one set up, naming no session", d)
	}
}

// 5.1.7: a delete sign-in is set up only where its profile is an Identity
// Center sign-in of its own, and says why where it isn't: a profile the
// config doesn't have; one that assumes a role, chained from another
// profile's sign-in or on top of its own, which the device sign-in can't
// unlock though its keys come from Identity Center; or one that names no
// whole sign-in.
func TestADeleteSigninSaysWhyItIsntSetUp(t *testing.T) {
	const deleting = "acme-staging-delete"
	signIn := func(profile config.ProfileName, role string) *cloud.IdentityCenter {
		return &cloud.IdentityCenter{Profile: profile, Session: "acme", StartURL: "https://my-sso-portal.awsapps.com/start",
			Region: "eu-west-1", AccountID: staging.ID, RoleName: role}
	}
	const role = cloud.ARN("arn:aws:iam::444455556666:role/Delete")
	tests := []struct {
		name    string
		profile *cloud.Profile
		want    lists.SigninGap
	}{
		{"a profile the config doesn't have", nil, lists.SigninMissing},
		{"a role chained from another profile's sign-in",
			&cloud.Profile{Name: deleting, RoleARN: role, IdentityCenter: signIn("acme-staging", "ReadOnlyAccess")}, lists.SigninAssumesRole},
		{"a role on top of its own sign-in",
			&cloud.Profile{Name: deleting, RoleARN: role, IdentityCenter: signIn(deleting, "DeleteAccess")}, lists.SigninAssumesRole},
		{"a sign-in that names no permission set",
			&cloud.Profile{Name: deleting, IdentityCenter: signIn(deleting, "")}, lists.SigninIncomplete},
		{"static keys", &cloud.Profile{Name: deleting}, lists.SigninIncomplete},
		{"a sign-in of its own", &cloud.Profile{Name: deleting, IdentityCenter: signIn(deleting, "DeleteAccess")}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := everyday()
			if tt.profile != nil {
				c.SetProfile(*tt.profile)
			}

			got := accounts(t, guarded(t), c)

			if d := got[1].DeleteSignins; len(d) != 1 || d[0].NotSetUp != tt.want {
				t.Errorf("acme-staging's delete sign-ins = %+v, want one not set up for %q", d, tt.want)
			}
		})
	}
}

// 2.5.6, 3.4.13, 5.7: with the guard set, each account is listed once, in
// the order its units come, with every everyday profile its tiers plan and
// apply with, the environment's own credentials where a tier names none,
// each with its login and, where a tier where a human approves names it,
// the write-access check of it; and its delete sign-ins, and whether each
// is set up, the whole repo surveyed. A unit with no guard file above it is
// no account's, and credentials that reach another account than the guard
// expects say so.
func TestAccountsListsEachAccountWithEveryProfile(t *testing.T) {
	s := guarded(t)
	got := accounts(t, s, everyday())

	until := epoch.Add(8 * time.Hour)
	want := []lists.Account{
		{
			Name: "acme-prod", Dir: prod.Dir, ID: prod.ID, Tiers: []config.TierName{"production", "sandbox"}, Gated: []config.TierName{"production"}, Units: 3,
			Profiles: []lists.Profile{
				{Profile: "acme-prod", Phases: []config.Phase{config.PhasePlan},
					Login: lists.Login{SignedIn: true, Renews: true, Command: "aws sso login --profile acme-prod"}, Write: canDelete},
				{Profile: "acme-prod-apply", Phases: []config.Phase{config.PhaseApply}, Login: lists.Login{SignedIn: true}, Write: canDelete},
				{Profile: "acme-prod-sandbox", Phases: []config.Phase{config.PhasePlan}, Login: lists.Login{SignedIn: true}, Write: noGate},
				{Profile: "", Phases: []config.Phase{config.PhaseApply}, Login: lists.Login{SignedIn: true}, Write: noGate},
			},
			DeleteSignins: []lists.DeleteSignin{{Profile: "acme-prod-delete"}},
		},
		{
			Name: "acme-staging", Dir: staging.Dir, ID: staging.ID, Tiers: []config.TierName{"staging"}, Gated: []config.TierName{"staging"}, Units: 1,
			Profiles: []lists.Profile{
				{Profile: "acme-staging", Phases: []config.Phase{config.PhasePlan},
					Login: lists.Login{SignedIn: true, Until: until, Command: "aws sso login --profile acme-staging"},
					Write: lists.Write{CanDelete: cloud.CanDeleteNo, CheckedAt: epoch}},
				{Profile: "", Phases: []config.Phase{config.PhaseApply}, Login: lists.Login{SignedIn: true, Reaches: prod.ID},
					Write: lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedAccountMismatch, Detail: string(prod.ID)}}},
			},
			DeleteSignins: []lists.DeleteSignin{{Profile: "acme-staging-delete", NotSetUp: lists.SigninMissing}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Accounts() =\n%+v\nwant\n%+v", got, want)
	}
	if len(s.asked) != 1 || !s.asked[0].Whole || s.asked[0].Cwd != root {
		t.Errorf("Accounts() surveyed %+v, want the whole repo, from %s", s.asked, root)
	}
	if got[0].CanDelete() != cloud.CanDeleteYes || got[1].CanDelete() != cloud.CanDeleteUnknown {
		t.Errorf("can delete = %q and %q, want yes for acme-prod, unknown for acme-staging", got[0].CanDelete(), got[1].CanDelete())
	}
}

// 2.4.2, 3.4.13, 5.1.3, 6.1.1: accounts lists the credentials a tier's
// units run under, as config.Tier.Phases says: the apply profile where an
// apply may run or a destroy runs with no person, and the delete sign-in
// where a person approves an apply or a destroy; a tier that allows
// neither lists its plan profile alone.
func TestAccountsListsTheCredentialsATiersLevelsUse(t *testing.T) {
	tests := []struct {
		apply, destroy string
		profiles       []config.ProfileName
		deletes        []config.ProfileName
	}{
		{"never", "human", []config.ProfileName{"acme-prod"}, []config.ProfileName{"acme-prod-delete"}},
		{"human", "never", []config.ProfileName{"acme-prod", "acme-prod-apply"}, []config.ProfileName{"acme-prod-delete"}},
		{"never", "allow", []config.ProfileName{"acme-prod", "acme-prod-apply"}, nil},
		{"never", "never", []config.ProfileName{"acme-prod"}, nil},
	}
	u := path("acme-prod/legacy/eu-west-1/ftp")
	for _, tt := range tests {
		t.Run(tt.apply+"/"+tt.destroy, func(t *testing.T) {
			conf := `
tier "legacy" {
  match         = ["*/legacy/**"]
  apply         = "` + tt.apply + `"
  destroy       = "` + tt.destroy + `"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
  delete_signin = "{account}-delete"
}

account_guard {
  file      = "account.hcl"
  attribute = "locals.account_id"
}
`

			got := accounts(t, &surveyor{survey: surveyOf(t, conf, map[unit.Path]account.Account{u: prod}, u)}, everyday())

			if len(got) != 1 {
				t.Fatalf("Accounts() = %+v, want acme-prod alone", got)
			}
			var profiles, deletes []config.ProfileName
			for _, p := range got[0].Profiles {
				profiles = append(profiles, p.Profile)
			}
			for _, d := range got[0].DeleteSignins {
				deletes = append(deletes, d.Profile)
			}
			if !slices.Equal(profiles, tt.profiles) || !slices.Equal(deletes, tt.deletes) {
				t.Errorf("Accounts() lists profiles %q and delete sign-ins %q, want %q and %q", profiles, deletes, tt.profiles, tt.deletes)
			}
		})
	}
}

// 5.7.4, 5.S17: the write-access check is asked with each distinct
// everyday profile a tier where a human approves names, plan and apply,
// and never one no such tier names.
func TestAccountsChecksEachProfileAGatedTierNames(t *testing.T) {
	c := everyday()

	accounts(t, guarded(t), c)

	if n := c.WriteAccessCalls(prod.ID); n != 2 {
		t.Errorf("acme-prod's write access was asked %d times, want twice, for acme-prod and acme-prod-apply", n)
	}
}

// 6.3.4: each credentials' login costs one question of whose they are,
// which the write-access check, through Daily, asks no more.
func TestAccountsAsksEachLoginOnceThroughDaily(t *testing.T) {
	c := everyday()
	d, err := cloud.NewDaily(cloud.DailyInput{Cloud: c, Dir: t.TempDir(), Now: func() time.Time { return epoch }})
	if err != nil {
		t.Fatal(err)
	}

	accounts(t, guarded(t), d)

	for _, creds := range []cloud.Credentials{
		cloud.ProfileCredentials("acme-prod"), cloud.ProfileCredentials("acme-prod-apply"),
		cloud.ProfileCredentials("acme-staging"), cloud.EnvironmentCredentials(),
	} {
		if n := c.IdentityCalls(creds); n != 1 {
			t.Errorf("%s's login was asked %d times, want once", creds, n)
		}
	}
}

// 3.4.13, 6.3.5: a login signed out is a fact of its profile's, with the
// command that signs it in, never a refusal, an apply profile's as much as
// a plan profile's; its write access can't be asked.
func TestAccountsGivesASignedOutLoginOnItsProfile(t *testing.T) {
	c := everyday()
	c.SetProfile(cloud.Profile{Name: "acme-prod-apply", IdentityCenter: &cloud.IdentityCenter{
		Profile: "acme-prod-apply", StartURL: "https://my-sso-portal.awsapps.com/start", Region: "eu-west-1",
		AccountID: prod.ID, RoleName: "ApplyAccess",
	}})
	c.SignOut(cloud.ProfileCredentials("acme-prod-apply"))
	s := &surveyor{survey: surveyOf(t, estate, map[unit.Path]account.Account{prodAPI: prod}, prodAPI)}

	got := accounts(t, s, c)

	want := lists.Profile{Profile: "acme-prod-apply", Phases: []config.Phase{config.PhaseApply},
		Login: lists.Login{Command: "aws sso login --profile acme-prod-apply"},
		Write: lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedSignedOut}}}
	if len(got) != 1 || len(got[0].Profiles) != 2 || !reflect.DeepEqual(got[0].Profiles[1], want) {
		t.Errorf("Accounts() = %+v, want acme-prod-apply signed out: %+v", got, want)
	}
	if n := c.WriteAccessCalls(prod.ID); n != 1 {
		t.Errorf("acme-prod's write access was asked %d times, want once, for acme-prod alone", n)
	}
}

// failingCheck is a cloud whose write-access check fails with err, ending
// cancel's context first where it's set.
type failingCheck struct {
	*cloudtest.Fake
	err    error
	cancel context.CancelFunc
}

func (f failingCheck) WriteAccess(context.Context, cloud.WriteAccessQuery) (cloud.WriteAccess, error) {
	if f.cancel != nil {
		f.cancel()
	}
	return cloud.WriteAccess{}, f.err
}

// 5.7.3, 5.7.5: where the check couldn't tell, or failed, the profile says
// why, and the list goes on; only the command's own end ends it.
func TestAccountsSaysWhyTheWriteAccessCheckCouldntTell(t *testing.T) {
	s := &surveyor{survey: surveyOf(t, estate, map[unit.Path]account.Account{prodAPI: prod}, prodAPI)}

	t.Run("couldn't tell", func(t *testing.T) {
		c := everyday()
		c.SetWriteAccess(cloud.WriteAccess{Account: prod.ID, CanDelete: cloud.CanDeleteUnknown,
			Unchecked: cloud.Unchecked{Reason: cloud.UncheckedDenied, Detail: "iam:SimulatePrincipalPolicy"}})

		got := accounts(t, s, c)

		want := lists.Write{CanDelete: cloud.CanDeleteUnknown, Unchecked: lists.Unchecked{Reason: "denied", Detail: "iam:SimulatePrincipalPolicy"}}
		if len(got) != 1 || !reflect.DeepEqual(got[0].Profiles[0].Write, want) {
			t.Errorf("Accounts() write access = %+v, want %+v", got, want)
		}
	})

	t.Run("failed", func(t *testing.T) {
		got := accounts(t, s, failingCheck{Fake: everyday(), err: errors.New("throttled")})

		want := lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedOutOfReach, Detail: "throttled"}}
		if len(got) != 1 || !reflect.DeepEqual(got[0].Profiles[0].Write, want) || got[0].CanDelete() != cloud.CanDeleteUnknown {
			t.Errorf("Accounts() write access = %+v, want %+v", got, want)
		}
	})

	t.Run("its command ended", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		c := failingCheck{Fake: everyday(), err: context.Canceled, cancel: cancel}

		_, err := lister(s, &tg{}, c, records(t, nil)).Accounts(ctx, root, nil)

		if !errors.Is(err, context.Canceled) {
			t.Errorf("Accounts() as its command ends = %v, want its context's error", err)
		}
	})
}

// failingLogin is a cloud whose question of whose credentials they are
// fails with err, ending cancel's context first where it's set.
type failingLogin struct {
	*cloudtest.Fake
	err    error
	cancel context.CancelFunc
}

func (f failingLogin) Identity(context.Context, cloud.Credentials) (cloud.Identity, error) {
	if f.cancel != nil {
		f.cancel()
	}
	return cloud.Identity{}, f.err
}

// 5.7.5, 3.4.13: a login that couldn't be told, as with the cloud out of
// reach, is a fact of its profile's, unchecked with its error, as is its
// write-access check, and the list goes on; only an AWS config that can't
// be read and the command's own end end it.
func TestAccountsSaysWhyALoginCouldntBeTold(t *testing.T) {
	s := &surveyor{survey: surveyOf(t, estate, map[unit.Path]account.Account{prodAPI: prod}, prodAPI)}

	t.Run("out of reach", func(t *testing.T) {
		c := everyday()
		c.OutOfReach(cloud.ProfileCredentials("acme-prod"))

		got := accounts(t, s, c)

		unchecked := lists.Unchecked{Reason: lists.UncheckedOutOfReach, Detail: "profile acme-prod: the cloud is out of reach"}
		if len(got) != 1 || len(got[0].Profiles) == 0 || got[0].Profiles[0].Login != (lists.Login{Unchecked: unchecked}) ||
			!reflect.DeepEqual(got[0].Profiles[0].Write, lists.Write{Unchecked: unchecked}) {
			t.Errorf("Accounts() = %+v, want acme-prod's login and write access unchecked, %+v", got, unchecked)
		}
	})

	t.Run("an AWS config that can't be read", func(t *testing.T) {
		bad := fmt.Errorf("profile acme-prod: %w", cloud.ErrBadProfile)

		_, err := lister(s, &tg{}, failingLogin{Fake: everyday(), err: bad}, records(t, nil)).Accounts(t.Context(), root, nil)

		if !errors.Is(err, cloud.ErrBadProfile) {
			t.Errorf("Accounts() with an AWS config that can't be read = %v, want its error", err)
		}
	})

	t.Run("its command ended", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		c := failingLogin{Fake: everyday(), err: context.Canceled, cancel: cancel}

		_, err := lister(s, &tg{}, c, records(t, nil)).Accounts(ctx, root, nil)

		if !errors.Is(err, context.Canceled) {
			t.Errorf("Accounts() as its command ends = %v, want its context's error", err)
		}
	})
}

// 6.3.6, 3.4.35: with no account guard, the environment holding no
// credentials for a tier naming no profile is a login that couldn't be
// told, as a start passes it, and so is its write-access check; with the
// guard set, a start refuses it, and it's signed out.
func TestAccountsSaysTheEnvironmentHoldsNoCredentials(t *testing.T) {
	const tiers = `
tier "production" {
  match = ["*/production/**"]
  apply = "human"
}
`
	const guard = `
account_guard {
  file      = "account.hcl"
  attribute = "locals.account_id"
}
`
	empty := lists.Unchecked{Reason: lists.UncheckedEnvironmentEmpty}
	tests := []struct {
		name      string
		conf      string
		wantLogin lists.Login
		wantWrite lists.Write
	}{
		{name: "no guard", conf: tiers, wantLogin: lists.Login{Unchecked: empty}, wantWrite: lists.Write{Unchecked: empty}},
		{name: "the guard set", conf: tiers + guard,
			wantLogin: lists.Login{}, wantWrite: lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedSignedOut}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := signedIn()
			c.EmptyEnvironment()
			s := &surveyor{survey: surveyOf(t, tt.conf, map[unit.Path]account.Account{prodAPI: prod}, prodAPI)}

			got := accounts(t, s, c)

			if len(got) != 1 || len(got[0].Profiles) != 1 || got[0].Profiles[0].Login != tt.wantLogin ||
				!reflect.DeepEqual(got[0].Profiles[0].Write, tt.wantWrite) || got[0].CanDelete() != cloud.CanDeleteUnknown {
				t.Errorf("Accounts() = %+v, want the environment's login %+v, its write access %+v, and can delete unknown",
					got, tt.wantLogin, tt.wantWrite)
			}
		})
	}
}

// unguarded is an estate's config with no account guard: production's
// units planned with acme-prod, the rest with the environment's own
// credentials.
const unguarded = `
tier "production" {
  match         = ["*/production/**"]
  apply         = "human"
  plan_profile  = "acme-prod"
}
`

// unguardedEstate is a survey of unguarded's units, and its cloud, which
// knows the environment's credentials as acme-staging's.
func unguardedEstate(t *testing.T) (*surveyor, *cloudtest.Fake) {
	t.Helper()
	c := signedIn()
	c.SetIdentity(cloud.Identity{Credentials: cloud.EnvironmentCredentials(), Account: staging.ID})
	return &surveyor{survey: surveyOf(t, unguarded, nil, prodAPI, toolsCI)}, c
}

// 2.5.6: with no guard, accounts lists the everyday profiles the units'
// tiers name, each with the account it reaches; the environment's own
// credentials where a tier names none.
func TestAccountsWithNoGuardListsTheProfiles(t *testing.T) {
	s, c := unguardedEstate(t)

	got := accounts(t, s, c)

	if len(got) != 2 || got[0].Name != "" || got[0].ID != prod.ID || len(got[0].Profiles) != 1 || got[0].Profiles[0].Profile != "acme-prod" ||
		got[1].ID != staging.ID || len(got[1].Profiles) != 1 || got[1].Profiles[0].Profile != "" ||
		!reflect.DeepEqual(got[1].Tiers, []config.TierName{"production", config.DefaultTier}) {
		t.Errorf("Accounts() = %+v, want acme-prod in %s, then the environment's credentials in %s", got, prod.ID, staging.ID)
	}
}

// A profile made from an account's name that no AWS config could name is
// refused as a run's is, asking the cloud nothing.
func TestAccountsRefusesAProfileTheConfigCantMake(t *testing.T) {
	odd := account.Account{Name: "acme{prod}", Dir: path("acme-prod"), ID: prod.ID}
	s := &surveyor{survey: surveyOf(t, estate, map[unit.Path]account.Account{prodAPI: odd}, prodAPI)}
	c := everyday()

	_, err := lister(s, &tg{}, c, records(t, nil)).Accounts(t.Context(), root, nil)

	_, refused := errors.AsType[*lists.RefusedError](err)
	if _, ok := errors.AsType[*config.ProfilesError](err); !ok || !refused || c.IdentityCalls(cloud.ProfileCredentials("acme{prod}")) != 0 {
		t.Errorf("Accounts() = %v, want a refused *config.ProfilesError, asking the cloud nothing", err)
	}
}

// A repo with no units has no accounts.
func TestAccountsOfNoUnitsIsNone(t *testing.T) {
	s := &surveyor{err: &terragrunt.NoUnitsError{Target: unit.Root()}}

	got := accounts(t, s, signedIn())

	if got == nil || len(got) != 0 {
		t.Errorf("Accounts() = %#v, want none", got)
	}
}

// 3.4.13, 3.4.35: an account is signed out where any of its profiles is,
// signed in where every one is, and untold where a login couldn't be told
// and none is signed out.
func TestAnAccountIsSignedInAsItsProfilesSay(t *testing.T) {
	var (
		in      = lists.Login{SignedIn: true}
		out     = lists.Login{}
		unknown = lists.Login{Unchecked: lists.Unchecked{Reason: lists.UncheckedOutOfReach}}
		empty   = lists.Login{Unchecked: lists.Unchecked{Reason: lists.UncheckedEnvironmentEmpty}}
	)
	tests := []struct {
		name         string
		logins       []lists.Login
		wantSignedIn bool
		wantTold     bool
	}{
		{"every one signed in", []lists.Login{in, in}, true, true},
		{"one signed out", []lists.Login{in, out}, false, true},
		{"one unknown, then one signed out", []lists.Login{unknown, out}, false, true},
		{"one unknown beside one signed in", []lists.Login{in, unknown}, false, false},
		{"the environment empty", []lists.Login{empty}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var a lists.Account
			for _, l := range tt.logins {
				a.Profiles = append(a.Profiles, lists.Profile{Login: l})
			}

			if signedIn, told := a.SignedIn(); signedIn != tt.wantSignedIn || told != tt.wantTold {
				t.Errorf("SignedIn() of %+v = %t, %t; want %t, %t", tt.logins, signedIn, told, tt.wantSignedIn, tt.wantTold)
			}
		})
	}
}

// 5.7.2: an account's everyday credentials can delete where any profile's
// check says so; can't where every profile a gated tier names was checked
// and can't; are unknown where one couldn't be told, as for one signed out;
// and are never asked where no tier where a human approves names one.
func TestAnAccountCanDeleteAsItsProfilesSay(t *testing.T) {
	var (
		yes     = lists.Write{CanDelete: cloud.CanDeleteYes}
		no      = lists.Write{CanDelete: cloud.CanDeleteNo}
		unknown = lists.Write{CanDelete: cloud.CanDeleteUnknown, Unchecked: lists.Unchecked{Reason: "denied"}}
		out     = lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedSignedOut}}
		ungated = noGate
	)
	tests := []struct {
		name   string
		writes []lists.Write
		want   cloud.CanDelete
	}{
		{"no profile", nil, ""},
		{"none gated", []lists.Write{ungated, ungated}, ""},
		{"one that can", []lists.Write{yes}, cloud.CanDeleteYes},
		{"one that can beside one unknown", []lists.Write{unknown, yes}, cloud.CanDeleteYes},
		{"one that can beside one that can't", []lists.Write{no, yes}, cloud.CanDeleteYes},
		{"every one gated can't", []lists.Write{no, ungated, no}, cloud.CanDeleteNo},
		{"one that can't, then one unknown", []lists.Write{no, unknown}, cloud.CanDeleteUnknown},
		{"one unknown, then one that can't", []lists.Write{unknown, no}, cloud.CanDeleteUnknown},
		{"one signed out beside one that can't", []lists.Write{no, out}, cloud.CanDeleteUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var a lists.Account
			for _, w := range tt.writes {
				a.Profiles = append(a.Profiles, lists.Profile{Write: w})
			}

			if got := a.CanDelete(); got != tt.want {
				t.Errorf("CanDelete() of %+v = %q, want %q", tt.writes, got, tt.want)
			}
		})
	}
}
