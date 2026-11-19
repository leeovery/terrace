package start

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/unit"
)

// SignedOutError refuses a run whose credentials don't work (spec 6.3.2),
// with the facts its login command is made from (spec 6.3.5): terrace
// never runs a login itself (spec 6.3.1).
type SignedOutError struct {
	// Credentials are those signed out: a profile's, or the environment's
	// own where the run names none.
	Credentials cloud.Credentials
	// IdentityCenter reports whether the profile is set up for Identity
	// Center, which a sign-in fixes; false for any other, and for the
	// environment's own credentials.
	IdentityCenter bool
	// Err is the cloud's *cloud.SignedOutError, saying why.
	Err error
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *SignedOutError) Error() string {
	return fmt.Sprintf("signed out: %v", e.Err)
}

// Unwrap gives the cloud's *cloud.SignedOutError.
func (e *SignedOutError) Unwrap() error { return e.Err }

// Kind is errkind.KindSignedOut.
func (e *SignedOutError) Kind() errkind.Kind { return errkind.KindSignedOut }

// reached is an account a run reaches, and the first of its units in it.
type reached struct {
	account account.Account
	unit    unit.Path
}

// ensureLogins checks the login of each profile a run of verb uses, or of
// the environment's own credentials where a phase names none, asking whose
// credentials they are once each (spec 6.3.2, 6.3.3); then, with the
// account guard set, that each account the run reaches is the one its
// units expect (spec 2.5.3). The delete sign-in is approval's, not a login.
func (s Starter) ensureLogins(ctx context.Context, verb config.Verb, profiles map[config.Phase]config.ProfileName, accounts []reached) error {
	creds := credentialsOf(verb, profiles)
	ids := make([]cloud.Identity, len(creds))
	for i, c := range creds {
		id, err := s.login(ctx, c)
		if err != nil {
			return err
		}
		ids[i] = id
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

// login is whose credentials c are, refused with a *SignedOutError where
// they don't work.
func (s Starter) login(ctx context.Context, c cloud.Credentials) (cloud.Identity, error) {
	id, err := s.Cloud.Identity(ctx, c)
	if _, ok := errors.AsType[*cloud.SignedOutError](err); ok {
		return cloud.Identity{}, s.signedOut(ctx, c, err)
	}
	if err != nil {
		return cloud.Identity{}, fmt.Errorf("check the login of %s: %w", c, err)
	}
	return id, nil
}

// signedOut is the refusal of c, signed out as err says.
func (s Starter) signedOut(ctx context.Context, c cloud.Credentials, err error) error {
	refusal := &SignedOutError{Credentials: c, Err: err}
	name, named := c.Profile()
	if !named {
		return refusal
	}
	p, ok, err := s.Cloud.Profile(ctx, name)
	if err != nil {
		return fmt.Errorf("read profile %s, signed out: %w", name, err)
	}
	refusal.IdentityCenter = ok && p.IdentityCenter != nil
	return refusal
}

// credentialsOf are the credentials a run of verb uses before it asks
// anything: the plan's, and an apply's or a destroy's too, each once.
func credentialsOf(verb config.Verb, profiles map[config.Phase]config.ProfileName) []cloud.Credentials {
	phases := []config.Phase{config.PhasePlan}
	if verb != config.VerbPlan {
		phases = append(phases, config.PhaseApply)
	}
	var creds []cloud.Credentials
	for _, p := range phases {
		if c := credentialsFor(profiles[p]); !slices.Contains(creds, c) {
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
