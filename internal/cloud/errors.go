package cloud

import (
	"errors"
	"fmt"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/unit"
)

// ErrNoCredentialsNamed is a question asked with the zero Credentials,
// which name neither a profile nor the environment.
var ErrNoCredentialsNamed = errors.New("no profile named, and not the environment's credentials")

// Why credentials don't work, each the Err of a *SignedOutError, wrapped.
// Credentials AWS refused carry AWS's own error instead.
var (
	// ErrNoProfile is a profile the AWS config doesn't have.
	ErrNoProfile = errors.New("no such profile in the AWS config")
	// ErrNoCredentials is credentials terrace can't use: a profile that
	// holds no static keys, Identity Center sign-in, or role assumed from a
	// profile that holds one; or an environment that holds none.
	ErrNoCredentials = errors.New("no credentials terrace can use")
	// ErrSignedOut is an Identity Center profile with no sign-in.
	ErrSignedOut = errors.New("not signed in")
	// ErrExpired is an Identity Center sign-in that has ended.
	ErrExpired = errors.New("sign-in expired")
	// ErrRoleRefused is a permission set the signed-in user no longer has
	// in the account, which signing in again doesn't fix.
	ErrRoleRefused = errors.New("permission set not assigned to the signed-in user")
)

// SignedOutError is credentials that don't work.
type SignedOutError struct {
	Credentials Credentials
	// Login is the command that signs the profile in, empty where that
	// wouldn't help.
	Login string
	// ExpiredAt is when an expired sign-in ended, zero otherwise.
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
