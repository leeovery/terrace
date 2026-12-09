package cloud

import (
	"errors"
	"fmt"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/unit"
)

var (
	// ErrNoCredentialsNamed is a question asked with the zero Credentials,
	// which name neither a profile nor the environment.
	ErrNoCredentialsNamed = errors.New("no profile named, and not the environment's credentials")
	// ErrOutOfReach is AWS failing or throttling: no answer about the
	// credentials either way. Its kind is errkind.KindCloud.
	ErrOutOfReach error = outOfReachError{}
	// ErrBadProfile is an AWS config terrace can't read: a profile whose
	// source_profile is missing, a file it can't parse, or a CA bundle it
	// can't load. Signing in doesn't fix it. Its kind is errkind.KindConfig.
	ErrBadProfile error = configError("the AWS config can't be used")
	// ErrUnreadable is a sign-in file terrace may not read. Signing in
	// doesn't fix it. Its kind is errkind.KindConfig.
	ErrUnreadable error = configError("one of AWS's cached files can't be read")
	// ErrUnwritable is a sign-in terrace renewed but may not cache again.
	// Signing in doesn't fix it. Its kind is errkind.KindConfig.
	ErrUnwritable error = configError("one of AWS's cached files can't be written")
)

// configError is the AWS config, or a file beside it, that's in the way.
type configError string

func (e configError) Error() string { return string(e) }

// Kind is errkind.KindConfig.
func (configError) Kind() errkind.Kind { return errkind.KindConfig }

// Why credentials don't work, each the Err of a *SignedOutError, wrapped.
var (
	// ErrNoProfile is a profile the AWS config doesn't have.
	ErrNoProfile = errors.New("no such profile in the AWS config")
	// ErrNoCredentials is credentials terrace can't use: a profile that
	// holds no static keys, Identity Center sign-in, or role assumed from a
	// profile that holds one; or an environment that holds none, which
	// ErrNoneInEnvironment says too.
	ErrNoCredentials = errors.New("no AWS login terrace can use")
	// ErrNoneInEnvironment is an environment in which the AWS SDK's chain
	// finds no credentials at all, as against credentials that don't work.
	ErrNoneInEnvironment = errors.New("no AWS login found in the environment")
	// ErrSignedOut is an Identity Center profile with no sign-in, or one
	// the cloud no longer accepts.
	ErrSignedOut = errors.New("logged out")
	// ErrExpired is an Identity Center sign-in that has ended.
	ErrExpired = errors.New("login expired")
	// ErrRoleRefused is a role the credentials may not take: a permission
	// set the signed-in user no longer has, or a role that refuses the
	// credentials assuming it. Signing in again doesn't fix it.
	ErrRoleRefused = errors.New("the role refused this login")
	// ErrRefused is credentials the cloud refused for any other reason,
	// such as static keys it no longer accepts.
	ErrRefused = errors.New("AWS refused this login")
)

type outOfReachError struct{}

func (outOfReachError) Error() string { return "AWS didn't answer" }

// Kind is errkind.KindCloud.
func (outOfReachError) Kind() errkind.Kind { return errkind.KindCloud }

// SignedOutError is credentials that don't work.
type SignedOutError struct {
	Credentials Credentials
	// Login is the command that signs the profile in, given only where
	// signing in helps: a sign-in missing, expired or no longer accepted.
	Login string
	// ExpiredAt is when an expired sign-in ended, zero where that isn't
	// known.
	ExpiredAt time.Time
	Err       error
}

func (e *SignedOutError) Error() string { return fmt.Sprintf("%s: %v", e.Credentials, e.Err) }

func (e *SignedOutError) Unwrap() error { return e.Err }

// Kind is errkind.KindSignedOut.
func (e *SignedOutError) Kind() errkind.Kind { return errkind.KindSignedOut }

// AccountMismatchError is credentials in another account than expected.
type AccountMismatchError struct {
	// Unit is the zero Path where no unit asked, as for the write-access
	// check.
	Unit        unit.Path
	Credentials Credentials
	Expected    account.ID
	Found       account.ID
	// GuardFile is the name of the guard file that says the unit's account,
	// as the account guard names it; empty where that isn't known.
	GuardFile account.GuardFile
}

func (e *AccountMismatchError) Error() string {
	reaches := fmt.Sprintf("%s reaches account %s", e.Credentials, e.Found)
	if e.Unit.IsZero() {
		return fmt.Sprintf("%s, not %s", reaches, e.Expected)
	}
	return fmt.Sprintf("unit %s expects account %s, %s", e.Unit, e.Expected, reaches)
}

// Kind is errkind.KindAccountMismatch.
func (e *AccountMismatchError) Kind() errkind.Kind { return errkind.KindAccountMismatch }
