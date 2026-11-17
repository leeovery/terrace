package cloud

import (
	"errors"
	"fmt"

	"github.com/leeovery/terrace/internal/errkind"
)

// Why a profile's credentials don't work, each the Err of a
// *SignedOutError. Credentials AWS refused carry AWS's own error instead.
var (
	// ErrNoProfile is a profile the AWS config doesn't have.
	ErrNoProfile = errors.New("no such profile in the AWS config")
	// ErrNoCredentials is a profile that holds no credentials terrace can
	// use: static keys, an Identity Center sign-in, or a role assumed from
	// a profile that holds one of those.
	ErrNoCredentials = errors.New("no credentials terrace can use")
	// ErrSignedOut is an Identity Center profile with no sign-in.
	ErrSignedOut = errors.New("not signed in")
	// ErrExpired is an Identity Center sign-in that has ended.
	ErrExpired = errors.New("sign-in expired")
)

// SignedOutError is a profile whose credentials don't work.
type SignedOutError struct {
	// Profile is "" for the environment's own credentials.
	Profile string
	// Login is the command that signs the profile in, empty where there's
	// none.
	Login string
	Err   error
}

func (e *SignedOutError) Error() string {
	name := "the environment's credentials"
	if e.Profile != "" {
		name = "profile " + e.Profile
	}
	return fmt.Sprintf("%s: %v", name, e.Err)
}

func (e *SignedOutError) Unwrap() error { return e.Err }

// Kind is errkind.KindSignedOut.
func (e *SignedOutError) Kind() errkind.Kind { return errkind.KindSignedOut }

// AccountMismatchError is credentials in another account than a unit
// expects.
type AccountMismatchError struct {
	// Unit is empty where no unit asked, as for the write-access check.
	Unit     string
	Profile  string
	Expected AccountID
	Found    AccountID
}

func (e *AccountMismatchError) Error() string {
	reaches := fmt.Sprintf("profile %q reaches account %s", e.Profile, e.Found)
	if e.Unit == "" {
		return fmt.Sprintf("%s, not %s", reaches, e.Expected)
	}
	return fmt.Sprintf("unit %s expects account %s, %s", e.Unit, e.Expected, reaches)
}

// Kind is errkind.KindAccountMismatch.
func (e *AccountMismatchError) Kind() errkind.Kind { return errkind.KindAccountMismatch }
