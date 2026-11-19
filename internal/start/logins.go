package start

import (
	"context"
	"fmt"
	"slices"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/unit"
)

// reached is an account a run reaches, and the first of its units in it.
type reached struct {
	account account.Account
	unit    unit.Path
}

// ensureLogins checks the login of each profile phases run with, or of the
// environment's own credentials where one names none, asking whose
// credentials they are once each (spec 6.3.2, 6.3.3): signed out, the run
// is refused with the cloud's *cloud.SignedOutError, whose login command
// is given where signing in helps (spec 6.3.5); terrace never runs one
// itself (spec 6.3.1). Then, with the account guard set, each account the
// run reaches must be the one its units expect (spec 2.5.3). Both ask the
// cloud alone, and evaluate none of the estate's config.
func (s Starter) ensureLogins(ctx context.Context, phases []phase, accounts []reached) error {
	var ids []cloud.Identity
	for _, c := range credentialsOf(phases) {
		id, err := s.Cloud.Identity(ctx, c)
		if err != nil {
			return fmt.Errorf("check the login: %w", err)
		}
		ids = append(ids, id)
	}
	for _, a := range accounts {
		for _, id := range ids {
			if err := id.CheckAccount(a.unit, a.account.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// credentialsOf are the credentials phases run with, each once.
func credentialsOf(phases []phase) []cloud.Credentials {
	var creds []cloud.Credentials
	for _, p := range phases {
		if c := credentialsFor(p.profile); !slices.Contains(creds, c) {
			creds = append(creds, c)
		}
	}
	return creds
}

// credentialsFor are profile's credentials, or the environment's own where
// it's empty (spec 6.1.3).
func credentialsFor(profile config.ProfileName) cloud.Credentials {
	if profile == "" {
		return cloud.EnvironmentCredentials()
	}
	return cloud.ProfileCredentials(profile)
}
