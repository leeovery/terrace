// Package cloud is the contract for everything terrace asks the cloud:
// whose credentials a profile holds and until when, what the AWS config
// says of a profile, and whether the everyday credentials can delete in an
// account. Its drivers are awscloud, which asks AWS, and democloud, the
// demo world's local stand-in; cloudbuild picks one at build time.
//
// A driver takes nothing from the environment for a named profile: not its
// credential, profile, config-file, role, container or endpoint variables.
// The environment's own credentials are the one case read as the
// environment has them. A proxy and the TLS roots the environment names
// (AWS_CA_BUNDLE, passed in through Config, and Go's SSL_CERT_FILE and
// SSL_CERT_DIR) still apply to every call: corporate networks need them,
// and like any deliberate act of the same user they are outside what the
// gate stops (spec 1.4.9).
//
// The write-access check is exact where it can read the answer whole and
// unknown everywhere else, so that its no can be trusted (spec 6.4.5). It
// answers yes once any principal the everyday credentials can act as in the
// account is allowed a delete action. It answers no only when every such
// principal was found and simulated, every simulation was denied cleanly
// (by the principal's own policies, with no context missing, and no
// organization policy or permissions boundary taking the decision), the
// principal may assume no role beyond its own chain, and no identity policy
// of its grants a delete or sts:AssumeRole on resources narrower than *,
// which the simulator, asking of the resource *, can't see. Anything less
// is unknown, with its reason. The known limits: a resource-based policy,
// such as a bucket policy that lets the principal delete, isn't read; and a
// principal allowed to write IAM could make itself a deleter, which the
// check doesn't follow.
package cloud

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/unit"
)

// Cloud is everything terrace asks the cloud.
type Cloud interface {
	// Identity is whose credentials c are, and until when their sign-in
	// lasts. Its errors: a *SignedOutError for credentials missing, expired
	// or refused; ErrOutOfReach, wrapped, for the cloud failing or
	// throttling; ErrBadProfile, wrapped, for an AWS config that can't be
	// read; ErrNoCredentialsNamed for the zero Credentials; and ctx's own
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
// profile's, or the environment's own. The zero value is neither, and every
// question refuses it with ErrNoCredentialsNamed.
type Credentials struct {
	profile     config.ProfileName
	environment bool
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

// Profile is the profile named, and false where c names none.
func (c Credentials) Profile() (config.ProfileName, bool) {
	return c.profile, c.profile != ""
}

// IsEnvironment reports whether c are the environment's own credentials.
func (c Credentials) IsEnvironment() bool { return c.environment }

func (c Credentials) String() string {
	switch {
	case c.profile != "":
		return "profile " + string(c.profile)
	case c.environment:
		return "the environment's credentials"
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
	// SignedInUntil is when the Identity Center sign-in behind the
	// credentials ends, zero where that can't be known: for credentials of
	// no sign-in, and for a sign-in that renews its own access token.
	SignedInUntil time.Time
	// Fingerprint is what the credentials resolve to, link by link, and the
	// sign-ins cached beside them. It changes when the profile is edited,
	// another user signs in, or a sign-in is cached or ends, so an answer
	// kept for one is never given for another.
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

// LoginCommand is the command that signs the profile in, empty where its
// credentials come from no sign-in terrace knows.
func (p Profile) LoginCommand() string {
	if p.IdentityCenter == nil {
		return ""
	}
	return "aws sso login --profile " + shellQuote(string(p.IdentityCenter.Profile))
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_.,:=@%+/-]+$`)

// shellQuote is s as one word of a POSIX shell's command line.
func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// WriteAccessQuery asks whether the everyday credentials can delete in an
// account.
type WriteAccessQuery struct {
	Account account.ID
	// Credentials are the everyday credentials that reach Account. Every
	// permission set a cached Identity Center sign-in reaches in Account
	// counts too (spec 5.7.4).
	Credentials Credentials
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
	// UncheckedDenied is an action AWS denied terrace.
	UncheckedDenied UncheckedReason = "denied"
	// UncheckedMissingContext is a policy whose answer turns on context the
	// simulator wasn't given.
	UncheckedMissingContext UncheckedReason = "missing_context"
	// UncheckedNoRole is a permission set with no role in the account.
	UncheckedNoRole UncheckedReason = "no_role"
	// UncheckedPrincipal is a principal terrace couldn't find or the
	// simulator can't be asked about, or no principal at all.
	UncheckedPrincipal UncheckedReason = "principal"
	// UncheckedOrganizations is a denial an organization policy decided.
	UncheckedOrganizations UncheckedReason = "organizations"
	// UncheckedPermissionsBoundary is a denial a permissions boundary
	// decided.
	UncheckedPermissionsBoundary UncheckedReason = "permissions_boundary"
	// UncheckedAssumesRoles is a principal allowed to assume roles beyond
	// its own chain, one of which might delete.
	UncheckedAssumesRoles UncheckedReason = "assumes_roles"
	// UncheckedSignIn is a cached Identity Center sign-in terrace can't
	// list, or a permission set's role whose sign-in it can't find.
	UncheckedSignIn UncheckedReason = "sign_in"
	// UncheckedScopedGrant is an identity policy that grants a delete, or
	// sts:AssumeRole beyond the principal's own chain, on resources
	// narrower than *: the simulator can't see it.
	UncheckedScopedGrant UncheckedReason = "scoped_grant"
	// UncheckedPolicyUnreadable is an identity policy terrace may not read,
	// or can't parse.
	UncheckedPolicyUnreadable UncheckedReason = "policy_unreadable"
)

// Known reports whether r is one of the reasons, or the empty string.
func (r UncheckedReason) Known() bool {
	switch r {
	case "", UncheckedDenied, UncheckedMissingContext, UncheckedNoRole, UncheckedPrincipal,
		UncheckedOrganizations, UncheckedPermissionsBoundary, UncheckedAssumesRoles, UncheckedSignIn,
		UncheckedScopedGrant, UncheckedPolicyUnreadable:
		return true
	}
	return false
}

// Unchecked is why the write-access check couldn't tell, and what about:
// the action denied, the context keys missing, the permission set with no
// role, the principal, the sign-in, or the principal and its policy.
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
