// Package cloud is the contract for everything terrace asks the cloud:
// whose credentials a profile holds and until when, what the AWS config
// says of a profile, and whether the everyday credentials can delete in an
// account. Its drivers are awscloud, which asks AWS, and democloud, the
// demo world's local stand-in; cloudbuild picks one at build time.
//
// A driver takes nothing from the environment for a named profile: not its
// credential, profile, config-file, role, container or endpoint variables.
// The environment's own credentials are the one case read as the
// environment has them. A proxy, and the TLS roots AWS_CA_BUNDLE names,
// passed in through Config, still apply to every call: corporate networks
// need them, and like any deliberate act of the same user they are outside
// what the gate stops (spec 1.4.9).
//
// The write-access check is a tripwire for the setups spec 6.4.2–6.4.4
// describe, not a proof: it asks AWS's policy simulator whether the
// everyday principals are allowed a few delete actions on any resource
// (spec 5.7.3). The principals are the links of the credentials' own chain
// in the account, and every permission set a live cached Identity Center
// sign-in reaches there (spec 5.7.4): every file in ~/.aws/sso/cache that
// holds an accessToken, whichever tool cached it. It answers yes where any
// is allowed one; no where every one it asked about was denied; and
// couldn't tell, with its reason, where:
//   - a decision turns on context the simulator wasn't given, as an Allow
//     with a condition does, or AWS refused a question or gave an
//     incomplete answer
//   - the principal the chain starts from is unknown
//   - a principal wasn't found, or is one the simulator can't be asked
//     about, or there is no principal at all
//   - a permission set has no role in the account
//   - a sign-in, or the folder of them, can't be read, a sign-in renewed
//     into a file terrace can't write, a sign-in names no region, or the
//     sign-in of the credentials' own set reaches none
//   - a list of permission sets was cut short
//
// It doesn't see:
//   - principals in other accounts that may assume roles into this one,
//     and roles the everyday principals may assume beyond their own chain
//   - role trust policies, and resource-based policies generally
//   - grants scoped to particular resources, and Deny statements scoped
//     with NotResource or conditions; the simulator treats a condition on
//     a key it isn't given as not matching, so a conditional Deny beside an
//     Allow over-reports yes
//   - destructive actions beyond the few it asks about, such as deleting
//     S3 objects or table items, or terminating instances
//   - escalation through IAM or service roles (PassRole, Lambda, SSM,
//     CloudFormation, CodeBuild, Step Functions), or through Identity
//     Center administration
//   - other profiles' static keys, the AWS CLI's role cache in
//     ~/.aws/cli/cache, aws login sessions, and other tools' tokens
//     beyond ~/.aws/sso/cache
//   - the environment's own credentials, where the tier names a profile
//   - a change after its answer: Daily keeps an answer up to a day, so a
//     set assigned, or a sign-in that renews itself once its session has
//     ended or someone signs in again to the same file, goes unseen until
//     the next check
//   - Daily's own file, which the agent can write without Setup 2
package cloud

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/shellword"
	"github.com/leeovery/terrace/internal/unit"
)

// AtOnce is the most questions of the cloud terrace asks at once, across
// accounts or credentials: few enough to keep clear of Identity Center's
// rate limit on credentials, which a real estate met at some 90 at once.
const AtOnce = 4

// Cloud is everything terrace asks the cloud.
type Cloud interface {
	// Identity is whose credentials c are, and until when their sign-in
	// lasts. Its errors: a *SignedOutError for credentials missing, expired
	// or refused; ErrOutOfReach, wrapped, for the cloud failing or
	// throttling; ErrBadProfile, wrapped, for an AWS config that can't be
	// read; ErrUnreadable or ErrUnwritable, wrapped, for a sign-in file that
	// can't be read or written;
	// ErrNoCredentialsNamed for the zero Credentials; and ctx's own
	// error where it ends. Any other is the cloud refusing the question
	// itself.
	Identity(ctx context.Context, c Credentials) (Identity, error)
	// Profile is what the AWS config says of the named profile, read
	// without signing in, and false where the config has no such profile.
	// Its error is ErrBadProfile, wrapped.
	Profile(ctx context.Context, name config.ProfileName) (Profile, bool, error)
	// WriteAccess is whether the everyday credentials can delete in q's
	// account, asked with read-only calls as the package's doc says. It
	// informs and never blocks a run; Daily keeps its answers. Its errors
	// are Identity's, and an *AccountMismatchError for credentials that
	// reach another account than q's.
	WriteAccess(ctx context.Context, q WriteAccessQuery) (WriteAccess, error)
	// StartSignIn starts a device sign-in for the named profile, through
	// its Profile.OwnSignIn (spec 5.5.1). Its errors: ErrNoDeviceSignIn,
	// wrapped, for a profile the AWS config doesn't have, or that has no
	// such sign-in; ErrBadProfile and ErrOutOfReach, wrapped; and ctx's own
	// error where it ends.
	StartSignIn(ctx context.Context, name config.ProfileName) (DeviceSignIn, error)
}

// Prompter is a Cloud some of whose credentials may ask the person
// something on the terminal as they're asked for, such as a
// credential_process wanting an MFA code. AskPromptingFirst asks for those
// now, before a command takes the terminal, and their answer, a failure
// too, stands for the command; it asks for nothing else.
type Prompter interface {
	AskPromptingFirst(ctx context.Context)
}

// Config is what a driver needs.
type Config struct {
	// Home is the user's home folder, an absolute path, which holds the AWS
	// config and credentials files and the Identity Center sign-ins.
	Home string
	// Now is the time, which decides when a sign-in has ended.
	Now func() time.Time
	// CABundle is the file of TLS roots AWS_CA_BUNDLE names, empty for
	// none. Where it's empty, a profile's own ca_bundle applies.
	CABundle string
}

// ErrBadConfig is returned, wrapped, for a Config a driver can't use.
var ErrBadConfig = errors.New("cloud config unusable")

// Check refuses a Config with a Home that isn't absolute, which would read
// the AWS config from the current folder, or with no clock.
func (c Config) Check() error {
	if !filepath.IsAbs(c.Home) {
		return fmt.Errorf("home %q isn't an absolute path: %w", c.Home, ErrBadConfig)
	}
	if c.Now == nil {
		return fmt.Errorf("no clock: %w", ErrBadConfig)
	}
	return nil
}

// Credentials are whose credentials a question is asked with: a named
// profile's, the environment's own, or keys held in memory. The zero value
// is none of them, and every question refuses it with
// ErrNoCredentialsNamed.
type Credentials struct {
	profile     config.ProfileName
	environment bool
	keys        Keys
}

// ProfileCredentials are the named profile's. An empty name is the zero
// Credentials, never the environment's own.
func ProfileCredentials(name config.ProfileName) Credentials {
	return Credentials{profile: name}
}

// EnvironmentCredentials are the environment's own: the variables, files
// and roles the AWS SDK finds when no profile is named (spec 6.1.3).
func EnvironmentCredentials() Credentials {
	return Credentials{environment: true}
}

// KeyCredentials are keys held in memory, as the delete sign-in's are
// (spec 6.1.1). Keys that aren't Complete are the zero Credentials.
func KeyCredentials(k Keys) Credentials {
	if !k.Complete() {
		return Credentials{}
	}
	return Credentials{keys: k}
}

// CredentialsFor are the named profile's credentials, or the
// environment's own where name is empty: a tier that names no profile runs
// with them (spec 6.1.3).
func CredentialsFor(name config.ProfileName) Credentials {
	if name == "" {
		return EnvironmentCredentials()
	}
	return ProfileCredentials(name)
}

// Profile is the profile named, and false where c names none.
func (c Credentials) Profile() (config.ProfileName, bool) {
	return c.profile, c.profile != ""
}

// IsEnvironment reports whether c are the environment's own credentials.
func (c Credentials) IsEnvironment() bool { return c.environment }

// Keys are the keys c hold, and false where c are a profile's or the
// environment's.
func (c Credentials) Keys() (Keys, bool) { return c.keys, c.keys.Complete() }

// String names c, and never a key's value.
func (c Credentials) String() string {
	switch {
	case c.profile != "":
		return "profile " + string(c.profile)
	case c.environment:
		return "the environment's credentials"
	case c.keys.Complete():
		return "temporary keys"
	}
	return "no credentials"
}

type (
	// ARN is an Amazon Resource Name: a role's, a user's or a session's.
	ARN string
	// Region is a cloud region, such as eu-west-2.
	Region string
)

// Identity is whose credentials a question was asked with.
type Identity struct {
	Credentials Credentials
	Account     account.ID
	// ARN is the principal the credentials act as.
	ARN ARN
	// PermissionSet is the Identity Center permission set whose role the
	// credentials act as, empty where they act as no such role.
	PermissionSet string
	// SignedInUntil is when the Identity Center sign-in behind the
	// credentials ends, zero where that can't be known: for credentials of
	// no sign-in, and for a sign-in that renews its own access token.
	SignedInUntil time.Time
	// Fingerprint is what the credentials resolve to, link by link, the
	// region the check simulates in, and the sign-ins cached beside them,
	// by what survives a renewal. It changes when the profile is edited,
	// another user signs in to its own sign-in, a sign-in is cached, or one
	// that can't renew itself ends, so an answer kept for one is never
	// given for another. A sign-in that renews itself, once its session has
	// ended or someone signs in again to the same file, doesn't change it:
	// that is seen once the day's answer ages out.
	Fingerprint string
}

// CheckAccount is nil where the identity is in the account u expects, and
// an *AccountMismatchError naming u where it isn't.
func (id Identity) CheckAccount(u unit.Path, expected account.ID) error {
	if id.Account == expected {
		return nil
	}
	return &AccountMismatchError{Unit: u, Credentials: id.Credentials, Expected: expected, Found: id.Account}
}

// Profile is what the AWS config says of a named profile.
type Profile struct {
	Name config.ProfileName
	// Region is the profile's region, empty where it names none.
	Region Region
	// RoleARN is the role the profile assumes on top of its credentials,
	// empty where it assumes none.
	RoleARN ARN
	// IdentityCenter is the Identity Center sign-in the profile's
	// credentials come from: its own, or that of the profile at the root of
	// its source_profile chain. It's nil where they come from none, as for
	// a profile whose static keys win over its Identity Center settings.
	IdentityCenter *IdentityCenter
}

// IdentityCenter is an Identity Center setup. A field the profile leaves
// out is empty.
type IdentityCenter struct {
	// Profile is the profile that holds the setup, the one to sign in with.
	Profile config.ProfileName
	// Session is the sso_session it signs in with, empty in the legacy
	// form, which names its start URL itself.
	Session   string
	StartURL  string
	Region    Region
	AccountID account.ID
	// RoleName is the permission set it takes.
	RoleName string
}

// Complete reports whether ic names all a sign-in needs: its start URL,
// region, account and permission set.
func (ic *IdentityCenter) Complete() bool {
	return ic.StartURL != "" && ic.Region != "" && ic.AccountID != "" && ic.RoleName != ""
}

// OwnSignIn is the Identity Center sign-in p signs in with itself, whole,
// with no role assumed on top, and whether it has one: the only kind of
// profile a delete sign-in can be, since its device sign-in's keys are the
// permission set's own (5.5.1). A profile that assumes a role, or signs
// in through another's, has none.
func (p Profile) OwnSignIn() (*IdentityCenter, bool) {
	ic := p.IdentityCenter
	if ic == nil || ic.Profile != p.Name || p.RoleARN != "" || !ic.Complete() {
		return nil, false
	}
	return ic, true
}

// LoginCommand is the command that signs the profile in, empty where its
// credentials come from no sign-in terrace knows, or from a setup too
// incomplete for signing in to help.
func (p Profile) LoginCommand() string {
	if p.IdentityCenter == nil || !p.IdentityCenter.Complete() {
		return ""
	}
	return shellword.Join("aws", "sso", "login", "--profile", string(p.IdentityCenter.Profile))
}

// WriteAccessQuery asks whether the everyday credentials can delete in an
// account.
type WriteAccessQuery struct {
	Account account.ID
	// Credentials are the everyday credentials that reach Account. Every
	// permission set a cached Identity Center sign-in reaches in Account
	// counts too (spec 5.7.4).
	Credentials Credentials
	// Identity is whose Credentials are, where the asker has just asked,
	// so Daily keeps its answer by it rather than ask again (spec 6.3.4);
	// nil, or another credentials', Daily asks.
	Identity *Identity
}

// CanDelete is the write-access check's answer. It's stored, so each value
// is its stored form.
type CanDelete string

// The answers: the everyday credentials can delete, they can't, or terrace
// couldn't tell.
const (
	CanDeleteYes     CanDelete = "yes"
	CanDeleteNo      CanDelete = "no"
	CanDeleteUnknown CanDelete = "unknown"
)

// UncheckedReason is why the write-access check couldn't tell. It's stored,
// so each value is its stored form; the empty string is a check that told.
type UncheckedReason string

// The reasons.
const (
	// UncheckedDenied is a question AWS refused terrace: an action denied,
	// or any other error AWS answered with, its code named.
	UncheckedDenied UncheckedReason = "denied"
	// UncheckedMissingContext is a policy whose answer turns on context the
	// simulator wasn't given.
	UncheckedMissingContext UncheckedReason = "missing_context"
	// UncheckedNoRole is a permission set with no role in the account.
	UncheckedNoRole UncheckedReason = "no_role"
	// UncheckedPrincipal is a principal terrace couldn't find or the
	// simulator can't be asked about, or no principal at all.
	UncheckedPrincipal UncheckedReason = "principal"
	// UncheckedSignIn is a cached Identity Center sign-in terrace can't
	// read, renew into its file or list in full, one that names no region,
	// the folder of them unreadable, or a permission set's role whose
	// sign-in it can't find.
	UncheckedSignIn UncheckedReason = "sign_in"
)

// Known reports whether r is one of the reasons, or the empty string.
func (r UncheckedReason) Known() bool {
	switch r {
	case "", UncheckedDenied, UncheckedMissingContext, UncheckedNoRole, UncheckedPrincipal, UncheckedSignIn:
		return true
	}
	return false
}

// Unchecked is why the write-access check couldn't tell, and what about:
// the action denied, the context keys missing, the permission set with no
// role, the principal, or the sign-in.
type Unchecked struct {
	Reason UncheckedReason
	Detail string
}

// WriteAccess is the write-access check's answer for an account.
type WriteAccess struct {
	Account     account.ID
	Credentials Credentials
	CanDelete   CanDelete
	// Unchecked is why CanDelete is unknown, zero otherwise.
	Unchecked Unchecked
	// Deleters are what can delete, by name, where CanDelete is yes:
	// permission sets of an Identity Center sign-in, else the principal's
	// role or user.
	Deleters []string
	// CheckedAt is when the cloud was asked.
	CheckedAt time.Time
}
