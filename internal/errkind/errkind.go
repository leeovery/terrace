// Package errkind names the kinds of error and refusal terrace reports, the
// kind field of --json's error.
package errkind

import "errors"

// Kind is the kind of an error or refusal.
type Kind string

// The kinds, each a value of --json's error.kind.
const (
	KindUsage           Kind = "usage"
	KindConfig          Kind = "config"
	KindNoRepo          Kind = "no_repo"
	KindNoUnits         Kind = "no_units"
	KindNever           Kind = "never"
	KindProfiles        Kind = "profiles"
	KindOverlap         Kind = "overlap"
	KindSignedOut       Kind = "signed_out"
	KindAccountMismatch Kind = "account_mismatch"
	KindNoAccount       Kind = "no_account"
	KindVersion         Kind = "version"
	KindNotFound        Kind = "not_found"
	KindNotWaiting      Kind = "not_waiting"
	KindState           Kind = "state"
)

// Kinds are the kinds, as 3.4.16 and its amendments list them.
func Kinds() []Kind {
	return []Kind{
		KindUsage, KindConfig, KindNoRepo, KindNoUnits, KindNever, KindProfiles, KindOverlap, KindSignedOut,
		KindAccountMismatch, KindNoAccount, KindVersion, KindNotFound, KindNotWaiting, KindState,
	}
}

// Kinded is an error that knows its kind.
type Kinded interface {
	error
	Kind() Kind
}

// Of is the kind of the first error in err's tree that knows its kind, and
// false where none does.
func Of(err error) (Kind, bool) {
	k, ok := errors.AsType[Kinded](err)
	if !ok {
		return "", false
	}
	return k.Kind(), true
}
