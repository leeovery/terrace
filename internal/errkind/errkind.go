// Package errkind names the kinds of error and refusal terrace reports, the
// kind field of --json's error.
package errkind

import "errors"

// Kind is the kind of an error or refusal.
type Kind string

// The kinds, each a value of --json's error.kind.
const (
	Usage           Kind = "usage"
	Config          Kind = "config"
	NoRepo          Kind = "no_repo"
	NoUnits         Kind = "no_units"
	Never           Kind = "never"
	Profiles        Kind = "profiles"
	Overlap         Kind = "overlap"
	SignedOut       Kind = "signed_out"
	AccountMismatch Kind = "account_mismatch"
	Version         Kind = "version"
	NotFound        Kind = "not_found"
	NotWaiting      Kind = "not_waiting"
)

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
