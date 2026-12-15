// Package cloud is the contract for everything terrace asks the cloud:
// whose credentials a profile holds and until when, what the AWS config
// says of a profile, and the delete sign-in's device sign-in. Its drivers
// are awscloud, which asks AWS, and democloud, the demo world's local
// stand-in; cloudbuild picks one at build time.
//
// A driver takes nothing from the environment for a named profile: not its
// credential, profile, config-file, role, container or endpoint variables.
// The environment's own credentials are the one case read as the
// environment has them. A proxy, and the TLS roots AWS_CA_BUNDLE names,
// passed in through Config, still apply to every call: corporate networks
// need them, and like any deliberate act of the same user they are outside
// what the gate stops (spec 1.4.9).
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

// AskPromptingFirst has c ask for its prompting credentials now, where it's
// a Prompter, and asks nothing of any other.
func AskPromptingFirst(ctx context.Context, c Cloud) {
	if p, ok := c.(Prompter); ok {
		p.AskPromptingFirst(ctx)
	}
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
