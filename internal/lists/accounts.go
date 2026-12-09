package lists

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/fanout"
	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// Account is an account as accounts lists it (spec 3.4.13): with the
// account guard set, a folder holding its file, with every everyday
// profile its units' tiers name; without it, a profile the tiers name
// (2.5.6).
type Account struct {
	// Name is the account's, empty without the account guard, and Dir the
	// folder its guard file is in.
	Name account.Name
	Dir  unit.Path
	// ID is the account its guard file names, or without the guard, the
	// one its profile reaches; empty where that's unknown.
	ID account.ID
	// Tiers are the tiers its units take, in the order its units come, and
	// Gated those of them where a human approves, where the write-access
	// check holds (5.7.2).
	Tiers []config.TierName
	Gated []config.TierName
	// Units is how many of the surveyed units are its.
	Units int
	// Profiles are the everyday profiles its tiers plan and apply with,
	// each once, in the order its units come.
	Profiles []Profile
	// DeleteSignins are the delete sign-ins its tiers name, each once.
	DeleteSignins []DeleteSignin
	// Unsigned are those of its tiers where a human approves that name no
	// delete sign-in, so nothing can approve what needs one there (5.1.6),
	// in the order its units come.
	Unsigned []UnsignedTier
}

// UnsignedTier is a tier where a human approves that names no delete
// sign-in, and what nothing can approve there for it.
type UnsignedTier struct {
	Tier         config.TierName
	Unapprovable Unapprovable
}

// Unapprovable is what nothing can approve in a tier with no delete
// sign-in.
type Unapprovable string

// What a tier with no delete sign-in can't have approved (5.1.3).
const (
	// UnapprovableDeletes is a tier where a human approves applies, whose
	// deletes and replaces, as any destroy a human approves, need the
	// delete sign-in.
	UnapprovableDeletes Unapprovable = "deletes_and_replaces"
	// UnapprovableDestroys is a tier where a human approves destroys but
	// not applies, which there run with no approval or not at all.
	UnapprovableDestroys Unapprovable = "destroys"
)

// unsignedOf is tier, which names no delete sign-in, as an UnsignedTier.
func unsignedOf(tier config.Tier) UnsignedTier {
	if tier.Apply == config.LevelHuman {
		return UnsignedTier{Tier: tier.Name, Unapprovable: UnapprovableDeletes}
	}
	return UnsignedTier{Tier: tier.Name, Unapprovable: UnapprovableDestroys}
}

// Profile is an everyday profile, the empty one the environment's own
// credentials (6.1.3): the phases it's named for, its login, and the
// write-access check of it.
type Profile struct {
	Profile config.ProfileName
	Phases  []config.Phase
	Login   Login
	Write   Write
}

// Login is whether a profile's credentials work, until when, and whether
// they reach the account the guard expects.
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
	// Reaches is the account the credentials reach where it isn't the one
	// the guard expects (2.5.3); empty where it is, or isn't known.
	Reaches account.ID
	// Unchecked is why the login couldn't be told, SignedIn false: the
	// cloud out of reach, or any failure but the AWS config's, its reason
	// UncheckedOutOfReach and its error the detail (5.7.5); or, with no
	// account guard, an environment that holds no credentials for a phase
	// naming no profile, which a start passes (6.3.6), its reason
	// UncheckedEnvironmentEmpty.
	Unchecked Unchecked
}

// Told reports whether l's login could be told: SignedIn says nothing
// where it couldn't.
func (l Login) Told() bool {
	return l.Unchecked.Reason == ""
}

// DeleteSignin is the profile of an account's delete sign-in, and whether
// the AWS config sets it up: read from the config, without starting a
// sign-in (5.7.1).
type DeleteSignin struct {
	Profile config.ProfileName
	// NotSetUp is why the AWS config doesn't set it up, empty where it
	// does.
	NotSetUp SigninGap
	// Session is, for one not set up, the sso-session its account's
	// everyday profiles sign in with, the Identity Center it would sign in
	// through too; empty where they name none.
	Session string
}

// SetUp reports whether the AWS config sets d up.
func (d DeleteSignin) SetUp() bool { return d.NotSetUp == "" }

// SigninGap is why the AWS config doesn't set a delete sign-in up.
type SigninGap string

// The reasons a delete sign-in isn't set up.
const (
	// SigninMissing is a profile the AWS config doesn't have.
	SigninMissing SigninGap = "missing"
	// SigninAssumesRole is a profile that assumes a role, or signs in
	// through another's, which a device sign-in can't unlock (5.1.7).
	SigninAssumesRole SigninGap = "assumes_role"
	// SigninIncomplete is a profile that names no whole Identity Center
	// sign-in of its own.
	SigninIncomplete SigninGap = "incomplete"
)

// Write is the write-access check's answer for an everyday profile (5.7):
// whether it can delete, or why that wasn't told.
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
// cloud.UncheckedReason's, or one of the reasons below.
type UncheckedReason string

// The reasons a check isn't asked, or isn't answered.
const (
	// UncheckedNoGate is a profile no tier where a human approves names,
	// where the gate doesn't hold and the check isn't asked (5.7.2).
	UncheckedNoGate UncheckedReason = "no_gate"
	// UncheckedSignedOut is everyday credentials that don't work.
	UncheckedSignedOut UncheckedReason = "signed_out"
	// UncheckedAccountMismatch is everyday credentials that reach another
	// account; Detail names it.
	UncheckedAccountMismatch UncheckedReason = "account_mismatch"
	// UncheckedOutOfReach is a check that failed for any other reason, as
	// the cloud out of reach; Detail is its error (5.7.5).
	UncheckedOutOfReach UncheckedReason = "out_of_reach"
	// UncheckedEnvironmentEmpty is, with no account guard, an environment
	// that holds no credentials: the estate's own config chooses them
	// (6.3.6).
	UncheckedEnvironmentEmpty UncheckedReason = "environment_empty"
)

// CanDelete is whether a's everyday credentials can delete: yes where any
// profile's check says so, no where every profile a gated tier names was
// checked and can't, unknown where one couldn't be told, and empty where
// no tier where a human approves names one (5.7.2).
func (a Account) CanDelete() cloud.CanDelete {
	var got cloud.CanDelete
	for _, p := range a.Profiles {
		switch {
		case p.Write.Unchecked.Reason == UncheckedNoGate:
		case p.Write.CanDelete == cloud.CanDeleteYes:
			return cloud.CanDeleteYes
		case p.Write.CanDelete == cloud.CanDeleteNo && got != cloud.CanDeleteUnknown:
			got = cloud.CanDeleteNo
		default:
			got = cloud.CanDeleteUnknown
		}
	}
	return got
}

// SignedIn is whether a's everyday credentials work, and whether that's
// told: not signed in where any profile is signed out, signed in where
// every one is, and else untold, where a login couldn't be told.
func (a Account) SignedIn() (signedIn, told bool) {
	told = true
	for _, p := range a.Profiles {
		switch {
		case !p.Login.Told():
			told = false
		case !p.Login.SignedIn:
			return false, true
		}
	}
	if !told {
		return false, false
	}
	return true, true
}

// Accounts lists the repo's accounts, as its units under the root find
// them, each with the login of every everyday profile its tiers name,
// asking whose credentials each holds once (6.3.4); its delete sign-ins,
// read from the AWS config; and with each profile a tier where a human
// approves names, whether it can delete (5.7.2, 5.7.4). A login signed out,
// in the wrong account or that couldn't be told is a fact of its
// account's, never a refusal, as an AWS config that can't be read alone
// fails the list; the write-access check informs and never blocks (5.7.5).
// Profiles the config can't make are refused as a run's are, with a
// *config.ProfilesError, and a check that refuses the list is a
// *RefusedError. tell is told each part as it starts and lands: the
// survey's, then Logins'.
func (l Lister) Accounts(ctx context.Context, cwd string, tell progress.Tell) ([]Account, error) {
	sv, err := l.Surveyor.Survey(ctx, start.SurveyInput{Cwd: cwd, Whole: true, Tell: tell})
	if _, none := errors.AsType[*terragrunt.NoUnitsError](err); none {
		return []Account{}, nil
	}
	if err != nil {
		return nil, refused(err, nil)
	}
	return l.Logins(ctx, estateOf(sv), tell)
}

// Logins asks the cloud of e's accounts, as Accounts lists them: first
// each everyday profile's login, told as start.PartLogins, counting the
// accounts, or without the guard as PartProfileLogins, counting the
// profiles; then each account's write access and delete sign-ins, told as
// PartWriteAccess. Each step asks cloud.AtOnce at a time, each account's
// answers its own, in e's order. Asked again, it asks again, of the
// accounts e found.
func (l Lister) Logins(ctx context.Context, e Estate, tell progress.Tell) ([]Account, error) {
	if e.refusal != nil {
		return nil, e.refusal
	}
	a := asking{lister: l, guard: e.guard}
	ids, err := a.logins(ctx, e.groups, tell)
	if err != nil {
		return nil, err
	}
	defer tell.Start(PartWriteAccess, len(e.groups))()
	out := make([]Account, len(e.groups))
	err = fanout.Each(ctx, len(e.groups), cloud.AtOnce, func(ctx context.Context, i int) error {
		var err error
		out[i], err = a.account(ctx, e.groups[i], ids)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// group is what of the units of an account, or without the guard of a
// profile, its row lists.
type group struct {
	key      rowKey
	account  account.Account
	tiers    []config.TierName
	gated    []config.TierName
	units    int
	everyday []everyday
	deletes  []config.ProfileName
	unsigned []UnsignedTier
}

// rowKey is what a row is of: an account's folder, or without the guard,
// an everyday profile.
type rowKey struct {
	account unit.Path
	profile config.ProfileName
}

// everyday is an everyday profile of a group's, the phases its tiers name
// it for, and whether a tier where a human approves does.
type everyday struct {
	profile config.ProfileName
	phases  []config.Phase
	gated   bool
}

// groupsOf are the survey's units' rows, in the order their units come:
// with the account guard set, one for each account, a unit with no guard
// file above it no account's (2.5.6); without it, one for each everyday
// profile the tiers name. Its profiles are made as a run's are, and refused
// as theirs are.
func groupsOf(sv start.Survey) ([]group, error) {
	guarded := sv.Config.Guard() != nil
	var units []config.Unit
	for _, u := range sv.Paths() {
		a, ok := sv.Accounts[u]
		if guarded && !ok {
			continue
		}
		units = append(units, config.Unit{Path: u, Account: a.Name})
	}
	profiles, err := sv.Config.UnitProfiles(units)
	if err != nil {
		return nil, err
	}
	var groups []*group
	rowOf := func(key rowKey, a account.Account) *group {
		if i := slices.IndexFunc(groups, func(g *group) bool { return g.key == key }); i >= 0 {
			return groups[i]
		}
		groups = append(groups, &group{key: key, account: a})
		return groups[len(groups)-1]
	}
	for i, u := range units {
		tier := sv.Config.TierFor(u.Path)
		var its []*group
		for _, phase := range everydayPhases(tier) {
			a := sv.Accounts[u.Path]
			key := rowKey{account: a.Dir}
			if !guarded {
				key = rowKey{profile: profiles[i][phase]}
			}
			g := rowOf(key, a)
			g.add(tier, phase, profiles[i])
			if !slices.Contains(its, g) {
				its = append(its, g)
			}
		}
		for _, g := range its {
			g.units++
		}
	}
	out := make([]group, len(groups))
	for i, g := range groups {
		out[i] = *g
	}
	return out, nil
}

// everydayPhases are the phases tier's units run under everyday
// credentials, as config.Tier.Phases says: all but the delete sign-in.
func everydayPhases(tier config.Tier) []config.Phase {
	return slices.DeleteFunc(tier.Phases(), func(p config.Phase) bool { return p == config.PhaseDeleteSignin })
}

// add adds to g tier's naming of profiles[phase] for phase, and its delete
// sign-in where tier runs one, or that it names none where it runs one.
func (g *group) add(tier config.Tier, phase config.Phase, profiles map[config.Phase]config.ProfileName) {
	s, named := profiles[config.PhaseDeleteSignin]
	signs := slices.Contains(tier.Phases(), config.PhaseDeleteSignin)
	if !slices.Contains(g.tiers, tier.Name) {
		g.tiers = append(g.tiers, tier.Name)
		if gates(tier) {
			g.gated = append(g.gated, tier.Name)
		}
		if signs && !named {
			g.unsigned = append(g.unsigned, unsignedOf(tier))
		}
	}
	if named && signs && !slices.Contains(g.deletes, s) {
		g.deletes = append(g.deletes, s)
	}
	profile := profiles[phase]
	i := slices.IndexFunc(g.everyday, func(e everyday) bool { return e.profile == profile })
	if i < 0 {
		g.everyday, i = append(g.everyday, everyday{profile: profile}), len(g.everyday)
	}
	if !slices.Contains(g.everyday[i].phases, phase) {
		g.everyday[i].phases = append(g.everyday[i].phases, phase)
	}
	g.everyday[i].gated = g.everyday[i].gated || gates(tier)
}

// gates reports whether a human approves anything in tier, where the gate
// holds only if the everyday credentials can't delete (6.4.5).
func gates(tier config.Tier) bool {
	return tier.Apply == config.LevelHuman || tier.Destroy == config.LevelHuman
}

// asking asks the cloud of each group under the repo's account guard, nil
// where it has none.
type asking struct {
	lister Lister
	guard  *account.Guard
}

// login is what asking whose credentials they are found.
type login struct {
	login Login
	id    *cloud.Identity
}

// logins asks whose credentials each everyday profile of groups holds,
// once for each credentials, cloud.AtOnce at a time, told as
// start.PartLogins, counting the groups' accounts; without the guard, a
// group is a profile's, and they're told as PartProfileLogins.
func (a asking) logins(ctx context.Context, groups []group, tell progress.Tell) (map[cloud.Credentials]login, error) {
	part := start.PartLogins
	if a.guard == nil {
		part = PartProfileLogins
	}
	defer tell.Start(part, len(groups))()
	var (
		profiles []config.ProfileName
		creds    []cloud.Credentials
	)
	for _, g := range groups {
		for _, e := range g.everyday {
			if c := cloud.CredentialsFor(e.profile); !slices.Contains(creds, c) {
				profiles, creds = append(profiles, e.profile), append(creds, c)
			}
		}
	}
	answers := make([]login, len(creds))
	err := fanout.Each(ctx, len(creds), cloud.AtOnce, func(ctx context.Context, i int) error {
		var err error
		answers[i], err = a.ask(ctx, profiles[i], creds[i])
		return err
	})
	if err != nil {
		return nil, err
	}
	ids := make(map[cloud.Credentials]login, len(creds))
	for i, c := range creds {
		ids[c] = answers[i]
	}
	return ids, nil
}

// account is g's account, asked of the cloud, its logins as ids found
// them.
func (a asking) account(ctx context.Context, g group, ids map[cloud.Credentials]login) (Account, error) {
	out := Account{
		Name: g.account.Name, Dir: g.account.Dir, ID: g.account.ID, Tiers: g.tiers, Gated: g.gated, Units: g.units, Unsigned: g.unsigned,
	}
	for _, e := range g.everyday {
		l := ids[cloud.CredentialsFor(e.profile)]
		if out.ID == "" && l.id != nil {
			out.ID = l.id.Account
		}
		p := Profile{Profile: e.profile, Phases: e.phases, Login: l.login}
		p.Login.Reaches = reaches(l.id, g.account.ID)
		var err error
		if p.Write, err = a.write(ctx, e, out.ID, p.Login, l.id); err != nil {
			return Account{}, err
		}
		out.Profiles = append(out.Profiles, p)
	}
	for _, s := range g.deletes {
		d, err := a.deleteSignin(ctx, s)
		if err != nil {
			return Account{}, err
		}
		if !d.SetUp() {
			if d.Session, err = a.session(ctx, g.everyday); err != nil {
				return Account{}, err
			}
		}
		out.DeleteSignins = append(out.DeleteSignins, d)
	}
	return out, nil
}

// session is the sso-session the first of everyday that names one signs
// in with, read from the AWS config without signing in; empty where none
// does.
func (a asking) session(ctx context.Context, everyday []everyday) (string, error) {
	for _, e := range everyday {
		if e.profile == "" {
			continue
		}
		p, ok, err := a.lister.Cloud.Profile(ctx, e.profile)
		if err != nil {
			return "", err
		}
		if ok && p.IdentityCenter != nil && p.IdentityCenter.Session != "" {
			return p.IdentityCenter.Session, nil
		}
	}
	return "", nil
}

// reaches is the account id, credentials that work, reach where the guard
// expects another, expected (2.5.3): empty where it's that, or there's no
// guard or id.
func reaches(id *cloud.Identity, expected account.ID) account.ID {
	if id == nil || expected == "" {
		return ""
	}
	if mismatch, ok := errors.AsType[*cloud.AccountMismatchError](id.CheckAccount(unit.Path{}, expected)); ok {
		return mismatch.Found
	}
	return ""
}

// ask is whether profile's credentials, creds, work, and whose they are.
func (a asking) ask(ctx context.Context, profile config.ProfileName, creds cloud.Credentials) (login, error) {
	id, err := a.lister.Cloud.Identity(ctx, creds)
	if start.EstateChoosesCredentials(a.guard, err) {
		return login{login: Login{Unchecked: Unchecked{Reason: UncheckedEnvironmentEmpty}}}, nil
	}
	if err != nil {
		return failedLogin(ctx, err)
	}
	l := login{login: Login{SignedIn: true, Until: id.SignedInUntil}, id: &id}
	if profile == "" {
		return l, nil
	}
	p, _, err := a.lister.Cloud.Profile(ctx, profile)
	if err != nil {
		return login{}, err
	}
	l.login.Command = p.LoginCommand()
	if p.IdentityCenter != nil && p.IdentityCenter.Session != "" {
		l.login.Renews, l.login.Until = true, time.Time{}
	}
	return l, nil
}

// failedLogin is the login whose question failed with err: signed out, or
// unchecked, err its detail. An error of ctx's own, where it ended, and an
// AWS config that can't be read, end the list.
func failedLogin(ctx context.Context, err error) (login, error) {
	if out, ok := errors.AsType[*cloud.SignedOutError](err); ok {
		return login{login: Login{Command: out.Login, ExpiredAt: out.ExpiredAt}}, nil
	}
	if ctx.Err() != nil || errors.Is(err, cloud.ErrBadProfile) {
		return login{}, err
	}
	return login{login: Login{Unchecked: Unchecked{Reason: UncheckedOutOfReach, Detail: err.Error()}}}, nil
}

// deleteSignin is the delete sign-in profile names: set up where the AWS
// config makes it an Identity Center sign-in of its own (5.1.7).
func (a asking) deleteSignin(ctx context.Context, profile config.ProfileName) (DeleteSignin, error) {
	p, ok, err := a.lister.Cloud.Profile(ctx, profile)
	if err != nil {
		return DeleteSignin{}, err
	}
	if !ok {
		return DeleteSignin{Profile: profile, NotSetUp: SigninMissing}, nil
	}
	return DeleteSignin{Profile: profile, NotSetUp: signinGap(p)}, nil
}

// signinGap is why p isn't a delete sign-in's profile, empty where it is.
func signinGap(p cloud.Profile) SigninGap {
	switch _, own := p.OwnSignIn(); {
	case own:
		return ""
	case p.RoleARN != "" || p.IdentityCenter != nil && p.IdentityCenter.Profile != p.Name:
		return SigninAssumesRole
	default:
		return SigninIncomplete
	}
}

// write is the write-access check of e in the account with id, asked where
// a tier where a human approves names it and its login, l, works there,
// unasked for the reason l couldn't be told where it couldn't,
// whose identity, where it's known, the check takes. Any error but ctx's
// is the check's fact (5.7.5).
func (a asking) write(ctx context.Context, e everyday, id account.ID, l Login, known *cloud.Identity) (Write, error) {
	switch {
	case !e.gated:
		return Write{Unchecked: Unchecked{Reason: UncheckedNoGate}}, nil
	case !l.Told():
		return Write{Unchecked: l.Unchecked}, nil
	case !l.SignedIn:
		return Write{Unchecked: Unchecked{Reason: UncheckedSignedOut}}, nil
	case l.Reaches != "":
		return Write{Unchecked: Unchecked{Reason: UncheckedAccountMismatch, Detail: string(l.Reaches)}}, nil
	}
	answer, err := a.lister.Cloud.WriteAccess(ctx, cloud.WriteAccessQuery{Account: id, Credentials: cloud.CredentialsFor(e.profile), Identity: known})
	if err != nil {
		return unanswered(ctx, err)
	}
	return Write{
		CanDelete: answer.CanDelete,
		Unchecked: Unchecked{Reason: UncheckedReason(answer.Unchecked.Reason), Detail: answer.Unchecked.Detail},
		Deleters:  answer.Deleters,
		CheckedAt: answer.CheckedAt,
	}, nil
}

// unanswered is the check that failed for err: an error of ctx's own, where
// it ended, and else why it wasn't answered.
func unanswered(ctx context.Context, err error) (Write, error) {
	if ctx.Err() != nil {
		return Write{}, err
	}
	if _, ok := errors.AsType[*cloud.SignedOutError](err); ok {
		return Write{Unchecked: Unchecked{Reason: UncheckedSignedOut}}, nil
	}
	if mismatch, ok := errors.AsType[*cloud.AccountMismatchError](err); ok {
		return Write{Unchecked: Unchecked{Reason: UncheckedAccountMismatch, Detail: string(mismatch.Found)}}, nil
	}
	return Write{Unchecked: Unchecked{Reason: UncheckedOutOfReach, Detail: err.Error()}}, nil
}
