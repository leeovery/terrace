package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// applyProfile is the profile the run applies with: empty, the
// environment's own credentials (6.1.3).
func (l *life) applyProfile() config.ProfileName {
	return l.applyPolicy().Profiles[config.PhaseApply]
}

// ensureAccounts checks, just before round r applies, that the credentials
// it applies with reach the account each unit it applies expects (2.5.3),
// as the run's start did: they can change between a plan and its apply,
// and a plan's offer was never checked. A unit with no account isn't
// checked (2.5.4), and a round with none to check asks the cloud nothing.
// Where the credentials reach another account, or can't say whose they
// are, nothing applies: the round's units are held back, those the guard
// refuses with the mismatch its close names, and the error is the cloud's,
// the first *cloud.AccountMismatchError where the account is another. The
// run's process stopping as the cloud is asked cuts the run short. A round
// that applies with the delete sign-in's keys has them checked as a
// profile is.
func (l *life) ensureAccounts(ctx context.Context, r *round) error {
	var checked []unit.Path
	for _, u := range r.applies {
		if _, ok := l.spec.Accounts[u.Path]; ok {
			checked = append(checked, u.Path)
		}
	}
	if len(checked) == 0 {
		return nil
	}
	profile, creds := l.applyProfile(), cloud.CredentialsFor(l.applyProfile())
	if r.keys != nil {
		profile, creds = l.spec.DeleteSignIn.Profile, cloud.KeyCredentials(*r.keys)
	}
	id, err := l.e.Logins.Identity(ctx, creds)
	if ctx.Err() != nil {
		return l.stop(ctx)
	}
	if err != nil {
		return fmt.Errorf("check the account guard: %w", err)
	}
	var first error
	for _, u := range checked {
		mismatch, ok := errors.AsType[*cloud.AccountMismatchError](id.CheckAccount(u, l.spec.Accounts[u].ID))
		if !ok {
			continue
		}
		l.tally.Refuse(u, &seam.AccountMismatch{Expected: mismatch.Expected, Found: mismatch.Found, Profile: profile})
		if first == nil {
			first = mismatch
		}
	}
	return first
}

// recordPhase records the credentials the run applies with, as in, the
// apply's run, has them, on its record, where its start didn't know them,
// as for a plan's offer taken (6.1.3): the profile, the names of the
// variables the apply's clean environment removes, cleaned as the
// Terragrunt client cleans it (6.2.1), and, where it applies with the
// environment's own credentials, what the start's login check found of
// them, as a phase of the start's with them records it. An apply with the
// delete sign-in's keys is that phase's, under its profile's name, and
// never records the keys.
func (l *life) recordPhase(in terragrunt.RunInput) error {
	if in.Keyed != nil {
		return l.run.AddPhase(record.PhaseFacts{
			Phase: config.PhaseDeleteSignin, Profile: l.spec.DeleteSignIn.Profile,
			Unset: terragrunt.KeyedEnvironment(l.e.Environ, *in.Keyed).Removed,
		})
	}
	profile := in.Profile
	p := record.PhaseFacts{Phase: config.PhaseApply, Profile: profile, Unset: terragrunt.CleanEnvironment(l.e.Environ, profile).Removed}
	if profile == "" {
		facts, err := l.run.Facts()
		if err != nil {
			return err
		}
		p.EnvironmentEmpty = slices.ContainsFunc(facts.Phases, func(have record.PhaseFacts) bool {
			return have.Profile == "" && have.EnvironmentEmpty
		})
	}
	return l.run.AddPhase(p)
}
