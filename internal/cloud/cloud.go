// Package cloud is everything terrace asks the cloud: whose credentials a
// profile holds and until when, what the AWS config says of a profile, and
// whether the everyday credentials can delete in an account. The release
// build asks AWS; the demo build (go build -tags demo) asks a local stand-in
// that reads the demo world.
//
// terrace's own calls take nothing from the environment's credential,
// profile, config-file, role, container or endpoint variables: a named
// profile is read from the AWS config and credentials files under the home
// folder, and its calls reach AWS's own endpoints. The empty profile is the
// one exception: it is the environment's own credentials, read as the
// environment has them.
package cloud

import (
	"context"
	"time"
)

// Cloud is everything terrace asks the cloud. Each implementation is chosen
// at build time by New.
type Cloud interface {
	// Identity is whose credentials profile holds, "" for the environment's
	// own, and until when its sign-in lasts, in one call to the cloud.
	// Credentials that are missing, expired or refused are a
	// *SignedOutError; any other error is the cloud out of reach.
	Identity(ctx context.Context, profile string) (Identity, error)
	// Profile is what the AWS config says of the named profile, read without
	// signing in, and false where the config has no such profile.
	Profile(ctx context.Context, name string) (Profile, bool, error)
	// WriteAccess is whether the everyday credentials can delete in q's
	// account, asked with read-only calls, and unknown where the cloud
	// denies terrace one. It informs and never blocks a run; Daily keeps
	// its answers.
	WriteAccess(ctx context.Context, q WriteAccessQuery) (WriteAccess, error)
}

// Config is what New needs.
type Config struct {
	// Home is the user's home folder, which holds the AWS config and
	// credentials files and the Identity Center sign-ins.
	Home string
	// Now is the time, which decides when a sign-in has ended. Nil is
	// time.Now.
	Now func() time.Time
}

func (c Config) now() time.Time {
	if c.Now == nil {
		return time.Now()
	}
	return c.Now()
}

// AccountID is a cloud account's ID, such as AWS's twelve digits.
type AccountID string

// Identity is whose credentials a profile holds.
type Identity struct {
	// Profile is the profile asked about, "" for the environment's own
	// credentials.
	Profile string
	Account AccountID
	// ARN is the principal the credentials act as.
	ARN string
	// SignedInUntil is when the profile's Identity Center sign-in ends,
	// zero where that can't be known.
	SignedInUntil time.Time
}

// CheckAccount is nil where the identity is in the account unit expects,
// and an *AccountMismatchError naming unit where it isn't.
func (id Identity) CheckAccount(unit string, expected AccountID) error {
	if id.Account == expected {
		return nil
	}
	return &AccountMismatchError{Unit: unit, Profile: id.Profile, Expected: expected, Found: id.Account}
}

// Profile is what the AWS config says of a named profile.
type Profile struct {
	Name   string
	Region string
	// IdentityCenter is the profile's Identity Center setup, nil where it
	// names neither an sso_session nor the legacy sso_start_url.
	IdentityCenter *IdentityCenter
}

// IdentityCenter is a profile's Identity Center setup. A field the profile
// leaves out is empty.
type IdentityCenter struct {
	// Session is the sso_session the profile signs in with, empty in the
	// legacy form, which names its start URL itself.
	Session   string
	StartURL  string
	Region    string
	AccountID AccountID
	// RoleName is the permission set the profile takes.
	RoleName string
}

// LoginCommand is the command that signs the profile in, empty where its
// credentials come from no sign-in terrace knows.
func (p Profile) LoginCommand() string {
	if p.IdentityCenter == nil {
		return ""
	}
	return "aws sso login --profile " + p.Name
}

// WriteAccessQuery asks whether the everyday credentials can delete in an
// account.
type WriteAccessQuery struct {
	Account AccountID
	// Profile is a profile of the everyday sign-in that reaches Account, ""
	// for the environment's own credentials. For an Identity Center profile
	// the everyday credentials are every permission set its sign-in reaches
	// in Account; otherwise they are the profile's own principal.
	Profile string
}

// CanDelete is the write-access check's answer. It's stored, so each value
// is its stored form.
type CanDelete string

// The answers: the everyday credentials can delete, they can't, or terrace
// wasn't allowed to ask.
const (
	CanDeleteYes     CanDelete = "yes"
	CanDeleteNo      CanDelete = "no"
	CanDeleteUnknown CanDelete = "unknown"
)

// WriteAccess is the write-access check's answer for an account.
type WriteAccess struct {
	Account   AccountID
	Profile   string
	CanDelete CanDelete
	// Denied is the action AWS refused terrace, where CanDelete is unknown.
	Denied string
	// Deleters are the roles that can delete, by name: permission sets for
	// an Identity Center sign-in, else the principal's role or user.
	Deleters []string
	// CheckedAt is when the cloud was asked.
	CheckedAt time.Time
}
