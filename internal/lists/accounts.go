package lists

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
)

// Account is an account as accounts lists it (spec 3.4.13): with the
// account guard set, a folder holding its file (2.5.6), the profile its
// units plan with and their delete sign-in; without it, a profile the
// units' tiers plan with. An account whose units' tiers name different
// profiles is listed once for each.
type Account struct {
	// Name is the account's, empty without the account guard.
	Name account.Name
	// ID is the account its guard file names, or without the guard, the
	// one the profile reaches; empty where it's signed out.
	ID account.ID
	// Profile is the profile its units plan with, the everyday one; empty
	// where they use the environment's own credentials (6.1.3).
	Profile config.ProfileName
	// Tiers are the tiers its units take, in the order its units come.
	Tiers        []config.TierName
	Login        Login
	DeleteSignin *DeleteSignin
	Write        Write
}

// Login is whether a profile's credentials work, and until when.
type Login struct {
	SignedIn bool
	// Until is when the sign-in ends, zero where that isn't known: for
	// credentials of no sign-in, and an Identity Center sign-in that
	// renews itself (3.4.21).
	Until time.Time
	// Renews reports whether the sign-in renews itself, as one through an
	// sso-session does.
	Renews bool
	// ExpiredAt is when a sign-in that has ended ended, zero where that
	// isn't known.
	ExpiredAt time.Time
	// Command is the command that signs the profile in, empty where no
	// sign-in terrace knows of gives its credentials (6.3.5).
	Command string
}

// DeleteSignin is the profile of an account's delete sign-in, and whether
// the AWS config sets it up: read from the config, without starting a
// sign-in (5.7.1).
type DeleteSignin struct {
	Profile config.ProfileName
	SetUp   bool
}

// Write is the write-access check's answer for an account (5.7): whether
// its everyday credentials can delete, or why that wasn't told.
type Write struct {
	// CanDelete is the answer; empty where the check wasn't asked.
	CanDelete cloud.CanDelete
	// Unchecked is why CanDelete is unknown or empty.
	Unchecked Unchecked
	// Deleters are what can delete, where CanDelete is yes.
	Deleters []string
	// CheckedAt is when the cloud was asked.
	CheckedAt time.Time
}

// Unchecked is why the write-access check couldn't tell, or wasn't asked,
// and what about.
type Unchecked struct {
	Reason UncheckedReason
	Detail string
}

// UncheckedReason is why the write-access check couldn't tell: one of
// cloud.UncheckedReason's, or one of the reasons below, for a check not
// asked.
type UncheckedReason string

// The reasons a check isn't asked.
const (
	// UncheckedNoGate is an account in no tier where a human approves, where
	// the gate doesn't hold and the check isn't asked (5.7.2).
	UncheckedNoGate UncheckedReason = "no_gate"
	// UncheckedSignedOut is everyday credentials that don't work.
	UncheckedSignedOut UncheckedReason = "signed_out"
	// UncheckedAccountMismatch is everyday credentials that reach another
	// account; Detail names it.
	UncheckedAccountMismatch UncheckedReason = "account_mismatch"
)

// Accounts lists the repo's accounts, as its units under the root find
// them, each with its login, asking whose credentials its profile holds
// once (6.3.4); its delete sign-in, read from the AWS config; and, in a
// tier where a human approves, whether its everyday credentials can delete
// (5.7.2, 5.7.4). A login signed out is a fact of its account's, never a
// refusal; the write-access check informs and never blocks (5.7.5).
func (l Lister) Accounts(ctx context.Context, cwd string) ([]Account, error) {
	sv, err := l.Surveyor.Survey(ctx, start.SurveyInput{Cwd: cwd})
	if _, none := errors.AsType[*terragrunt.NoUnitsError](err); none {
		return []Account{}, nil
	}
	if err != nil {
		return nil, err
	}
	groups := groupsOf(sv)
	out := make([]Account, len(groups))
	for i, g := range groups {
		if out[i], err = l.account(ctx, g); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// group is the units of an account that plan with one profile and share a
// delete sign-in.
type group struct {
	account      account.Account
	plan, signin config.ProfileName
	tiers        []config.TierName
	gated        bool
}

// groupsOf are the survey's units grouped by account and profiles, in the
// order their units come. With the account guard set, a unit with no guard
// file above it is no account's (2.5.6).
func groupsOf(sv start.Survey) []group {
	guards := sv.Config.Guard() != nil
	var groups []group
	for _, u := range sv.Paths() {
		a, ok := sv.Accounts[u]
		if guards && !ok {
			continue
		}
		tier := sv.Config.TierFor(u)
		g := group{
			account: a,
			plan:    tier.Profiles[config.PhasePlan].Resolve(a.Name),
			signin:  tier.Profiles[config.PhaseDeleteSignin].Resolve(a.Name),
		}
		i := slices.IndexFunc(groups, func(o group) bool { return o.account == g.account && o.plan == g.plan && o.signin == g.signin })
		if i < 0 {
			groups, i = append(groups, g), len(groups)
		}
		if !slices.Contains(groups[i].tiers, tier.Name) {
			groups[i].tiers = append(groups[i].tiers, tier.Name)
		}
		groups[i].gated = groups[i].gated || gates(tier)
	}
	return groups
}

// gates reports whether a human approves anything in tier, where the gate
// holds only if the everyday credentials can't delete (6.4.5).
func gates(tier config.Tier) bool {
	return tier.Apply == config.LevelHuman || tier.Destroy == config.LevelHuman
}

// account is g's account, asked of the cloud.
func (l Lister) account(ctx context.Context, g group) (Account, error) {
	a := Account{Name: g.account.Name, ID: g.account.ID, Profile: g.plan, Tiers: g.tiers}
	login, id, err := l.login(ctx, g.plan)
	if err != nil {
		return Account{}, err
	}
	a.Login = login
	if a.ID == "" && login.SignedIn {
		a.ID = id.Account
	}
	if a.DeleteSignin, err = l.deleteSignin(ctx, g.signin); err != nil {
		return Account{}, err
	}
	if a.Write, err = l.write(ctx, g, a); err != nil {
		return Account{}, err
	}
	return a, nil
}

// credentialsFor are profile's credentials, or the environment's own where
// it's empty (6.1.3).
func credentialsFor(profile config.ProfileName) cloud.Credentials {
	if profile == "" {
		return cloud.EnvironmentCredentials()
	}
	return cloud.ProfileCredentials(profile)
}

// login is whether profile's credentials work, and whose they are.
func (l Lister) login(ctx context.Context, profile config.ProfileName) (Login, cloud.Identity, error) {
	id, err := l.Cloud.Identity(ctx, credentialsFor(profile))
	if out, ok := errors.AsType[*cloud.SignedOutError](err); ok {
		return Login{Command: out.Login, ExpiredAt: out.ExpiredAt}, cloud.Identity{}, nil
	}
	if err != nil {
		return Login{}, cloud.Identity{}, err
	}
	login := Login{SignedIn: true, Until: id.SignedInUntil}
	if profile == "" {
		return login, id, nil
	}
	p, _, err := l.Cloud.Profile(ctx, profile)
	if err != nil {
		return Login{}, cloud.Identity{}, err
	}
	login.Command = p.LoginCommand()
	if p.IdentityCenter != nil && p.IdentityCenter.Session != "" {
		login.Renews, login.Until = true, time.Time{}
	}
	return login, id, nil
}

// deleteSignin is the delete sign-in profile names, nil where it names
// none: set up where the AWS config gives it an Identity Center setup that
// names all a sign-in needs (6.4.6).
func (l Lister) deleteSignin(ctx context.Context, profile config.ProfileName) (*DeleteSignin, error) {
	if profile == "" {
		return nil, nil
	}
	p, ok, err := l.Cloud.Profile(ctx, profile)
	if err != nil {
		return nil, err
	}
	return &DeleteSignin{Profile: profile, SetUp: ok && p.IdentityCenter != nil && p.IdentityCenter.Complete()}, nil
}

// write is the write-access check of a, g's account, asked where a human
// approves in one of its tiers and its everyday credentials work.
func (l Lister) write(ctx context.Context, g group, a Account) (Write, error) {
	switch {
	case !g.gated:
		return Write{Unchecked: Unchecked{Reason: UncheckedNoGate}}, nil
	case !a.Login.SignedIn:
		return Write{Unchecked: Unchecked{Reason: UncheckedSignedOut}}, nil
	}
	answer, err := l.Cloud.WriteAccess(ctx, cloud.WriteAccessQuery{Account: a.ID, Credentials: credentialsFor(g.plan)})
	if _, ok := errors.AsType[*cloud.SignedOutError](err); ok {
		return Write{Unchecked: Unchecked{Reason: UncheckedSignedOut}}, nil
	}
	if mismatch, ok := errors.AsType[*cloud.AccountMismatchError](err); ok {
		return Write{Unchecked: Unchecked{Reason: UncheckedAccountMismatch, Detail: string(mismatch.Found)}}, nil
	}
	if err != nil {
		return Write{}, err
	}
	return Write{
		CanDelete: answer.CanDelete,
		Unchecked: Unchecked{Reason: UncheckedReason(answer.Unchecked.Reason), Detail: answer.Unchecked.Detail},
		Deleters:  answer.Deleters,
		CheckedAt: answer.CheckedAt,
	}, nil
}
