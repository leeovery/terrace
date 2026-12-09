package start

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/fanout"
	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/unit"
)

// reached is an account a run reaches, and the first of its units in it.
type reached struct {
	account account.Account
	unit    unit.Path
}

// loginCheck is what the login check found: whether the environment, whose
// credentials a phase naming no profile runs with, held none at all.
type loginCheck struct {
	environmentEmpty bool
}

// LoginError is a login whose check failed: Err says why, a
// *cloud.SignedOutError for one that doesn't work, or cloud.ErrOutOfReach,
// wrapped, where AWS didn't answer.
type LoginError struct {
	Credentials cloud.Credentials
	Err         error
}

func (e *LoginError) Error() string {
	return fmt.Sprintf("couldn't check the login of %s: %v", e.Credentials, e.Err)
}

// Unwrap gives why the check failed.
func (e *LoginError) Unwrap() error { return e.Err }

// asked is what asking whose credentials they are found: whose they are,
// or that the environment held none, which the estate's own config
// chooses.
type asked struct {
	id    cloud.Identity
	empty bool
}

// ensureLogins checks the login of each profile phases run with, or of the
// environment's own credentials where one names none, asking whose
// credentials they are once each, cloud.AtOnce at a time (spec 6.3.2,
// 6.3.3), told as PartLogins: signed out, the run is refused with the
// cloud's *cloud.SignedOutError, whose login command is given where
// signing in helps (spec 6.3.5); terrace never runs one itself (spec
// 6.3.1). Where several are, the first phase's refuses it. Without the
// account guard, an environment that holds no credentials at all passes:
// the estate's own config chooses them, and the tools say where they fail.
// Then, with the account guard set, each account the run reaches must be
// the one its units expect (spec 2.5.3), which needs an identity. Both ask
// the cloud alone, and evaluate none of the estate's config.
func (s Starter) ensureLogins(ctx context.Context, tell progress.Tell, phases []phase, guard *account.Guard, accounts []reached) (loginCheck, error) {
	defer tell.Start(PartLogins, 0)()
	creds := credentialsOf(phases)
	answers := make([]asked, len(creds))
	err := fanout.Each(ctx, len(creds), cloud.AtOnce, func(ctx context.Context, i int) error {
		id, err := s.Cloud.Identity(ctx, creds[i])
		if EstateChoosesCredentials(guard, err) {
			answers[i].empty = true
			return nil
		}
		if err != nil {
			return &LoginError{Credentials: creds[i], Err: err}
		}
		answers[i].id = id
		return nil
	})
	if err != nil {
		return loginCheck{}, err
	}
	for _, a := range accounts {
		for _, answer := range answers {
			if answer.empty {
				continue
			}
			err := answer.id.CheckAccount(a.unit, a.account.ID)
			if mismatch, ok := errors.AsType[*cloud.AccountMismatchError](err); ok && guard != nil {
				mismatch.GuardFile = guard.File
			}
			if err != nil {
				return loginCheck{}, err
			}
		}
	}
	return loginCheck{environmentEmpty: slices.ContainsFunc(answers, func(a asked) bool { return a.empty })}, nil
}

// EstateChoosesCredentials reports whether err, asking whose credentials
// a phase naming no profile runs with, is an environment that holds none,
// with no account guard set: the login check passes it, the estate's own
// config choosing its credentials (spec 6.3.6).
func EstateChoosesCredentials(guard *account.Guard, err error) bool {
	return guard == nil && errors.Is(err, cloud.ErrNoneInEnvironment)
}

// credentialsOf are the credentials phases run with, each once.
func credentialsOf(phases []phase) []cloud.Credentials {
	var creds []cloud.Credentials
	for _, p := range phases {
		if c := cloud.CredentialsFor(p.profile); !slices.Contains(creds, c) {
			creds = append(creds, c)
		}
	}
	return creds
}
