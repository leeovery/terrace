package launch

import (
	"cmp"
	"context"
	"fmt"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/engine"
	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/start"
)

// specOf is what s's process runs with: the start's facts, and the delete
// sign-in where it's set up.
func specOf(ctx context.Context, profiles Profiles, s start.Started) (engine.Spec, error) {
	signIn, err := deleteSignIn(ctx, profiles, s)
	if err != nil {
		return engine.Spec{}, err
	}
	return engine.Spec{
		Root:         s.Root,
		Units:        s.Units,
		Policy:       s.Policy,
		Apply:        s.Offer,
		Accounts:     s.Accounts,
		SourceMap:    s.SourceMap,
		Parallelism:  s.Parallelism,
		Holding:      plan.DataHolding{Added: s.DataHolding},
		DeleteSignIn: signIn,
	}, nil
}

// deleteSignIn is s's delete sign-in, where it's set up (5.1.6): the tier
// its apply runs under names one, and the AWS config makes that profile an
// Identity Center sign-in of its own, which names the account and
// permission set its keys must act as. A tier that names any other
// profile names no sign-in terrace can start, so a round that deletes asks
// for it all the same and says it isn't set up: nothing can approve it.
// The keys act in the region the apply profile names, as a normal apply
// does, so a saved plan's deletes go where its apply would have; failing
// that, in the delete sign-in profile's. An apply or
// destroy's policy names it; a plan's, which reaches its plan profile
// alone, never does, and its offer's does.
func deleteSignIn(ctx context.Context, profiles Profiles, s start.Started) (engine.DeleteSignIn, error) {
	name := phaseProfile(s, config.PhaseDeleteSignin)
	if name == "" {
		return engine.DeleteSignIn{}, nil
	}
	p, ok, err := profiles.Profile(ctx, name)
	if err != nil {
		return engine.DeleteSignIn{}, fmt.Errorf("read the delete sign-in's profile %s: %w", name, err)
	}
	ic, own := p.OwnSignIn()
	if !ok || !own {
		return engine.DeleteSignIn{}, nil
	}
	region, err := applyRegion(ctx, profiles, s)
	if err != nil {
		return engine.DeleteSignIn{}, err
	}
	return engine.DeleteSignIn{Profile: name, Account: ic.AccountID, PermissionSet: ic.RoleName, Region: cmp.Or(region, p.Region)}, nil
}

// applyRegion is the region of the profile s applies with, empty where it
// names none, or none is named.
func applyRegion(ctx context.Context, profiles Profiles, s start.Started) (cloud.Region, error) {
	name := phaseProfile(s, config.PhaseApply)
	if name == "" {
		return "", nil
	}
	p, _, err := profiles.Profile(ctx, name)
	if err != nil {
		return "", fmt.Errorf("read the apply profile %s: %w", name, err)
	}
	return p.Region, nil
}

// phaseProfile is the profile s's policy names for phase, or its offer's
// for a plan.
func phaseProfile(s start.Started, phase config.Phase) config.ProfileName {
	return cmp.Or(s.Policy.Profiles[phase], s.Offer.Profiles[phase])
}
