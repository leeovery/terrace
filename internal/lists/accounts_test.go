package lists_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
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

func accounts(t *testing.T, s *surveyor, c cloud.Cloud) []lists.Account {
	t.Helper()
	got, err := lister(s, &tg{}, c, records(t, nil)).Accounts(t.Context(), root)
	if err != nil {
		t.Fatalf("Accounts() error = %v", err)
	}
	return got
}

// 2.5.6, 3.4.13, 5.7: with the guard set, each account is listed once for
// each profile its units plan with, in the order its units come, with its
// login, its delete sign-in and whether that's set up, and the write-access
// check's answer where a human approves in one of its tiers. A unit with no
// guard file above it is no account's.
func TestAccountsListsEachAccountWithItsLoginAndChecks(t *testing.T) {
	c := signedIn()
	c.SetIdentity(cloud.Identity{Credentials: cloud.ProfileCredentials("acme-prod-sandbox"), Account: prod.ID})
	c.SetWriteAccess(cloud.WriteAccess{Account: prod.ID, CanDelete: cloud.CanDeleteYes, Deleters: []string{"ApplyAccess"}, CheckedAt: epoch})
	c.SetWriteAccess(cloud.WriteAccess{Account: staging.ID, CanDelete: cloud.CanDeleteNo, CheckedAt: epoch})

	got := accounts(t, guarded(t), c)

	until := epoch.Add(8 * time.Hour)
	want := []lists.Account{
		{
			Name: "acme-prod", ID: prod.ID, Profile: "acme-prod", Tiers: []config.TierName{"production"},
			Login:        lists.Login{SignedIn: true, Renews: true, Command: "aws sso login --profile acme-prod"},
			DeleteSignin: &lists.DeleteSignin{Profile: "acme-prod-delete", SetUp: true},
			Write:        lists.Write{CanDelete: cloud.CanDeleteYes, Deleters: []string{"ApplyAccess"}, CheckedAt: epoch},
		},
		{
			Name: "acme-staging", ID: staging.ID, Profile: "acme-staging", Tiers: []config.TierName{"staging"},
			Login:        lists.Login{SignedIn: true, Until: until, Command: "aws sso login --profile acme-staging"},
			DeleteSignin: &lists.DeleteSignin{Profile: "acme-staging-delete"},
			Write:        lists.Write{CanDelete: cloud.CanDeleteNo, CheckedAt: epoch},
		},
		{
			Name: "acme-prod", ID: prod.ID, Profile: "acme-prod-sandbox", Tiers: []config.TierName{"sandbox"},
			Login: lists.Login{SignedIn: true},
			Write: lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedNoGate}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Accounts() =\n%+v\nwant\n%+v", got, want)
	}
}

// 6.3.4: an account's login costs one question of whose its credentials
// are; an account where no human approves asks no write-access check.
func TestAccountsAsksEachLoginOnce(t *testing.T) {
	c := signedIn()
	c.SetIdentity(cloud.Identity{Credentials: cloud.ProfileCredentials("acme-prod-sandbox"), Account: prod.ID})

	accounts(t, guarded(t), c)

	if n := c.IdentityCalls(cloud.ProfileCredentials("acme-prod")); n != 1 {
		t.Errorf("acme-prod's login was asked %d times, want once", n)
	}
	if n := c.WriteAccessCalls(prod.ID); n != 1 {
		t.Errorf("acme-prod's write access was asked %d times, want once, for production alone", n)
	}
}

// 3.4.13, 6.3.5: a login signed out is a fact of its account's, with the
// command that signs it in, never a refusal; its write access can't be
// asked.
func TestAccountsGivesASignedOutLoginOnItsAccount(t *testing.T) {
	c := signedIn()
	c.SignOut(cloud.ProfileCredentials("acme-staging"))
	s := &surveyor{survey: surveyOf(t, estate, map[unit.Path]account.Account{stagingAPI: staging}, stagingAPI)}

	got := accounts(t, s, c)

	want := lists.Account{
		Name: "acme-staging", ID: staging.ID, Profile: "acme-staging", Tiers: []config.TierName{"staging"},
		Login:        lists.Login{Command: "aws sso login --profile acme-staging"},
		DeleteSignin: &lists.DeleteSignin{Profile: "acme-staging-delete"},
		Write:        lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedSignedOut}},
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Errorf("Accounts() = %+v, want %+v", got, want)
	}
	if n := c.WriteAccessCalls(staging.ID); n != 0 {
		t.Errorf("a signed-out account's write access was asked %d times, want never", n)
	}
}

// 5.7.3: where the check couldn't tell, the account says why.
func TestAccountsSaysWhyTheWriteAccessCheckCouldntTell(t *testing.T) {
	c := signedIn()
	c.SetWriteAccess(cloud.WriteAccess{Account: prod.ID, CanDelete: cloud.CanDeleteUnknown,
		Unchecked: cloud.Unchecked{Reason: cloud.UncheckedDenied, Detail: "iam:SimulatePrincipalPolicy"}})
	s := &surveyor{survey: surveyOf(t, estate, map[unit.Path]account.Account{prodAPI: prod}, prodAPI)}

	got := accounts(t, s, c)

	want := lists.Write{CanDelete: cloud.CanDeleteUnknown, Unchecked: lists.Unchecked{Reason: "denied", Detail: "iam:SimulatePrincipalPolicy"}}
	if len(got) != 1 || !reflect.DeepEqual(got[0].Write, want) {
		t.Errorf("Accounts() write access = %+v, want %+v", got, want)
	}
}

// 2.5.6: with no guard, accounts lists the profiles the units' tiers plan
// with, each with the account it reaches; the environment's own
// credentials where a tier names none.
func TestAccountsWithNoGuardListsTheProfiles(t *testing.T) {
	const unguarded = `
tier "production" {
  match         = ["*/production/**"]
  apply         = "human"
  plan_profile  = "acme-prod"
}
`
	c := signedIn()
	c.SetIdentity(cloud.Identity{Credentials: cloud.EnvironmentCredentials(), Account: staging.ID})
	s := &surveyor{survey: surveyOf(t, unguarded, nil, prodAPI, toolsCI)}

	got := accounts(t, s, c)

	if len(got) != 2 || got[0].Profile != "acme-prod" || got[0].ID != prod.ID || got[0].Name != "" ||
		got[1].Profile != "" || got[1].ID != staging.ID || got[1].Tiers[0] != config.DefaultTier {
		t.Errorf("Accounts() = %+v, want acme-prod in %s, then the environment's credentials in %s", got, prod.ID, staging.ID)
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
