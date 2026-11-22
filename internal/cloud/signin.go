package cloud

import (
	"context"
	"errors"
	"time"
)

// DeviceSignIn is a device sign-in under way: the link and code the person
// approves it with in a browser, and when the code expires. They're the
// cloud's answer to the process that started it, which alone shows them
// (spec 5.5.3, 5.5.8).
type DeviceSignIn struct {
	// Link is the page that approves it, with its code in it; BaseLink is
	// the page alone, where the code is typed.
	Link, BaseLink string
	Code           string
	ExpiresAt      time.Time
	// Wait waits for the person to approve the sign-in, asking the cloud
	// at the pace it sets, then takes the profile's role credentials and
	// signs the sign-in out, its token dropped, so only the role's keys
	// outlive it. Its errors: ErrCodeExpired, wrapped, for a code that
	// expired unused; ErrSignInDenied, wrapped, for a sign-in the person
	// denied; ErrRoleRefused, wrapped, for a user who can't take the
	// profile's permission set in its account; ErrOutOfReach, wrapped; and
	// ctx's own error where it ends, which stops it asking.
	Wait func(ctx context.Context) (Keys, error)
}

// Why a device sign-in comes to nothing.
var (
	// ErrNoDeviceSignIn is a profile with no device sign-in to start: one
	// the AWS config doesn't have, or that names no Identity Center start
	// URL, region, account and permission set of its own.
	ErrNoDeviceSignIn = errors.New("no Identity Center sign-in to start for the profile")
	// ErrCodeExpired is a device sign-in whose code expired before anyone
	// used it.
	ErrCodeExpired = errors.New("the sign-in's code expired unused")
	// ErrSignInDenied is a device sign-in the person denied in the browser.
	ErrSignInDenied = errors.New("the sign-in was denied")
)
