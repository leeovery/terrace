// Package errkind names the kinds of error and refusal terrace reports, the
// kind field of --json's error, and the reasons that refine them, its
// reason field.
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
	// KindCloud is AWS failing or throttling: no answer either way.
	KindCloud Kind = "cloud"
	// KindInternal is an error that knows no other kind.
	KindInternal Kind = "internal"
)

// Kinds are the kinds, as 3.4.16 and its amendments list them.
func Kinds() []Kind {
	return []Kind{
		KindUsage, KindConfig, KindNoRepo, KindNoUnits, KindNever, KindProfiles, KindOverlap, KindSignedOut,
		KindAccountMismatch, KindNoAccount, KindVersion, KindNotFound, KindNotWaiting, KindState, KindCloud,
		KindInternal,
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

// Reason refines a kind: the reason field of --json's error.
type Reason string

// The reasons, each refining one kind.
const (
	// ReasonLoggedOut is a login that isn't there, or one AWS no longer
	// takes: KindSignedOut.
	ReasonLoggedOut Reason = "logged_out"
	// ReasonExpired is a login that has expired: KindSignedOut.
	ReasonExpired Reason = "expired"
	// ReasonNoProfile is a profile the AWS config doesn't have:
	// KindSignedOut.
	ReasonNoProfile Reason = "no_profile"
	// ReasonRoleRefused is a role that refuses the login taking it:
	// KindSignedOut.
	ReasonRoleRefused Reason = "role_refused"
	// ReasonRefused is a login AWS refused for any other reason:
	// KindSignedOut.
	ReasonRefused Reason = "refused"
	// ReasonNoneInEnvironment is no AWS login at all where no profile is
	// named: KindSignedOut.
	ReasonNoneInEnvironment Reason = "none_in_environment"

	// ReasonToolMissing is Terragrunt, OpenTofu or Terraform not found:
	// KindVersion.
	ReasonToolMissing Reason = "tool_missing"
	// ReasonToolOld is a tool older than terrace or the estate allows:
	// KindVersion.
	ReasonToolOld Reason = "tool_old"
	// ReasonToolFailed is a tool that failed in a way of its own:
	// KindVersion.
	ReasonToolFailed Reason = "tool_failed"
	// ReasonNewerRecord is a run's record a newer terrace most likely
	// wrote: KindVersion.
	ReasonNewerRecord Reason = "newer_record"

	// ReasonTerraceHCL is a terrace.hcl that refuses the command:
	// KindConfig.
	ReasonTerraceHCL Reason = "terrace_hcl"
	// ReasonUnitConfig is units' config that Terragrunt refuses:
	// KindConfig.
	ReasonUnitConfig Reason = "unit_config"

	// ReasonNeedsAPerson is an approve run without a terminal, which only
	// a person gives, in their own: KindNever.
	ReasonNeedsAPerson Reason = "needs_a_person"

	// ReasonFolder is a run's files in terrace's state folder that
	// couldn't be read or written: KindState.
	ReasonFolder Reason = "folder"
	// ReasonLaunch is a run whose process didn't start: KindState.
	ReasonLaunch Reason = "launch"
	// ReasonInterrupted is a command an interrupt, or SIGTERM or SIGHUP,
	// ended: KindState.
	ReasonInterrupted Reason = "interrupted"
)

// Reasons are the reasons that refine kind, none for a kind with none.
func Reasons(kind Kind) []Reason {
	switch kind {
	case KindSignedOut:
		return []Reason{ReasonLoggedOut, ReasonExpired, ReasonNoProfile, ReasonRoleRefused, ReasonRefused, ReasonNoneInEnvironment}
	case KindVersion:
		return []Reason{ReasonToolMissing, ReasonToolOld, ReasonToolFailed, ReasonNewerRecord}
	case KindConfig:
		return []Reason{ReasonTerraceHCL, ReasonUnitConfig}
	case KindState:
		return []Reason{ReasonFolder, ReasonLaunch, ReasonInterrupted}
	case KindNever:
		return []Reason{ReasonNeedsAPerson}
	case KindUsage, KindNoRepo, KindNoUnits, KindProfiles, KindOverlap, KindAccountMismatch, KindNoAccount,
		KindNotFound, KindNotWaiting, KindCloud, KindInternal:
	}
	return nil
}
