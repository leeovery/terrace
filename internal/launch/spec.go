package launch

import (
	"cmp"
	"context"
	"fmt"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/engine"
	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/start"
)

// specOf is what s's process runs with: the start's facts, and whether the
// delete sign-in is set up.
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

// deleteSignIn reports whether s's delete sign-in is set up (5.1.6): the
// tier its apply runs under names one, and the AWS config has that
// profile. An apply or destroy's policy names it; a plan's, which reaches
// its plan profile alone, never does, and its offer's does.
func deleteSignIn(ctx context.Context, profiles Profiles, s start.Started) (bool, error) {
	name := cmp.Or(s.Policy.Profiles[config.PhaseDeleteSignin], s.Offer.Profiles[config.PhaseDeleteSignin])
	if name == "" {
		return false, nil
	}
	_, ok, err := profiles.Profile(ctx, name)
	if err != nil {
		return false, fmt.Errorf("read the delete sign-in's profile %s: %w", name, err)
	}
	return ok, nil
}
