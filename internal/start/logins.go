package start

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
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

// ensureLogins checks the login of each profile phases run with, or of the
// environment's own credentials where one names none, asking whose
// credentials they are once each (spec 6.3.2, 6.3.3): signed out, the run
// is refused with the cloud's *cloud.SignedOutError, whose login command
// is given where signing in helps (spec 6.3.5); terrace never runs one
// itself (spec 6.3.1). Without the account guard, an environment that
// holds no credentials at all passes: the estate's own config chooses
// them, and the tools say where they fail. Then, with the account guard
// set, each account the run reaches must be the one its units expect
// (spec 2.5.3), which needs an identity. Both ask the cloud alone, and
// evaluate none of the estate's config.
func (s Starter) ensureLogins(ctx context.Context, phases []phase, guard *account.Guard, accounts []reached) (loginCheck, error) {
	var found loginCheck
	var ids []cloud.Identity
	for _, c := range credentialsOf(phases) {
		id, err := s.Cloud.Identity(ctx, c)
		if EstateChoosesCredentials(guard, err) {
			found.environmentEmpty = true
			continue
		}
		if err != nil {
			return loginCheck{}, fmt.Errorf("check the login: %w", err)
		}
		ids = append(ids, id)
	}
	for _, a := range accounts {
		for _, id := range ids {
			if err := id.CheckAccount(a.unit, a.account.ID); err != nil {
				return loginCheck{}, err
			}
		}
	}
	return found, nil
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
