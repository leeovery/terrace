package listview_test

import (
	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/seam/seamtest"
)

// frameAccounts are the frames' accounts at 14:11 (accounts-*): acme-prod
// and acme-staging signed in until 21:00, and acme-shared signed out since
// 13:02, its login command given. No tier of theirs has a human approve,
// so none is asked whether it can delete.
func frameAccounts() []listview.Account {
	rows := []struct {
		name, id, tier string
		units          int
		signedIn       bool
	}{
		{"acme-prod", "111122223333", "production", 40, true},
		{"acme-staging", "444455556666", "staging", 18, true},
		{"acme-shared", "777788889999", "shared", 5, false},
	}
	out := make([]listview.Account, len(rows))
	for i, r := range rows {
		login := lists.Login{SignedIn: true, Until: seamtest.At(21, 0, 0), Command: "aws sso login --profile " + r.name}
		if !r.signedIn {
			login = lists.Login{ExpiredAt: seamtest.At(13, 2, 0), Command: "aws sso login --profile " + r.name}
		}
		out[i] = listview.Account{Units: r.units,
			Name: account.Name(r.name), ID: account.ID(r.id), Tiers: []config.TierName{config.TierName(r.tier)},
			Profiles: []lists.Profile{{Profile: config.ProfileName(r.name), Phases: []config.Phase{config.PhasePlan, config.PhaseApply},
				Login: login, Write: lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedNoGate}}}}}
	}
	return out
}

// unguardedAccounts are an estate's with no account guard, where the
// environment holds no credentials and its production tier names no
// profile, so its own config chooses them (accounts-unguarded-*).
func unguardedAccounts() []listview.Account {
	empty := lists.Unchecked{Reason: lists.UncheckedEnvironmentEmpty}
	return []listview.Account{{Units: 63, Tiers: []config.TierName{"production"}, Gated: []config.TierName{"production"},
		Profiles: []lists.Profile{{Phases: []config.Phase{config.PhasePlan, config.PhaseApply},
			Login: lists.Login{Unchecked: empty}, Write: lists.Write{Unchecked: empty}}}}}
}

// unguardedDeleteAccounts are unguardedAccounts with the production tier's
// delete sign-in, acme-delete, which the AWS config doesn't have, its
// permission set DeleteAccess, as accounts-delete-* has it
// (accounts-unguarded-delete-*).
func unguardedDeleteAccounts() []listview.Account {
	out := unguardedAccounts()
	out[0].DeleteSignins = []lists.DeleteSignin{{Profile: "acme-delete", NotSetUp: lists.SigninMissing}}
	out[0].DeleteRole = "DeleteAccess"
	return out
}

// unguardedMixedAccounts are an estate's with no account guard: the
// acme-prod profile's row, its delete sign-in acme-prod-delete set up,
// beside unguardedDeleteAccounts' account, which terrace doesn't know
// (accounts-unguarded-mixed-*).
func unguardedMixedAccounts() []listview.Account {
	profiled := unguardedProfileAccounts()[0]
	profiled.DeleteSignins = []lists.DeleteSignin{{Profile: "acme-prod-delete"}}
	return append([]listview.Account{profiled}, unguardedDeleteAccounts()...)
}

// unguardedProfileAccounts are an estate's with no account guard, whose
// production tier names the acme-prod profile, signed in until 21:00
// (accounts-unguarded-profile-*).
func unguardedProfileAccounts() []listview.Account {
	return []listview.Account{{Units: 63, ID: "111122223333", Tiers: []config.TierName{"production"},
		Profiles: []lists.Profile{{Profile: "acme-prod", Phases: []config.Phase{config.PhasePlan, config.PhaseApply},
			Login: lists.Login{SignedIn: true, Until: seamtest.At(21, 0, 0), Command: "aws sso login --profile acme-prod"},
			Write: lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedNoGate}}}}}}
}

// deletingAccounts are the frames' accounts with their delete sign-ins
// (accounts-delete-*): acme-shared's not set up, in the acme sso-session,
// its permission set DeleteAccess; and acme-prod's and acme-shared's tiers
// have a human approve, acme-prod's everyday credentials can delete, and
// acme-shared's couldn't be checked, signed out.
func deletingAccounts() []listview.Account {
	out := frameAccounts()
	out[0].Profiles[0].Write = lists.Write{CanDelete: cloud.CanDeleteYes, Deleters: []string{"ApplyAccess"}}
	out[2].Profiles[0].Write = lists.Write{Unchecked: lists.Unchecked{Reason: lists.UncheckedSignedOut}}
	for _, i := range []int{0, 2} {
		out[i].Gated = out[i].Tiers
	}
	for i, a := range out {
		deleting := config.ProfileName(string(a.Name) + "-delete")
		d := lists.DeleteSignin{Profile: deleting, Session: "acme"}
		if !a.Profiles[0].Login.SignedIn {
			d.NotSetUp = lists.SigninMissing
		}
		out[i].DeleteSignins = []lists.DeleteSignin{d}
		out[i].DeleteRole = "DeleteAccess"
	}
	return out
}

// unsignedAccounts are the frames' accounts where a human approves in
// production and staging, neither's everyday login able to delete
// (accounts-unsigned-*): acme-prod's production tier names its delete
// sign-in, set up, but acme-staging's staging tier names none, so nothing
// can approve a delete or replace there.
func unsignedAccounts() []listview.Account {
	out := frameAccounts()
	for _, i := range []int{0, 1} {
		out[i].Gated = out[i].Tiers
		out[i].Profiles[0].Write = lists.Write{CanDelete: cloud.CanDeleteNo}
	}
	out[0].DeleteSignins = []lists.DeleteSignin{{Profile: "acme-prod-delete"}}
	out[1].Unsigned = []lists.UnsignedTier{{Tier: "staging", Unapprovable: lists.UnapprovableDeletes}}
	return out
}
