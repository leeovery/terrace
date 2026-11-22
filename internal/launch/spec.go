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
// its apply runs under names one, and the AWS config has that profile,
// whose own Identity Center sign-in names the account and permission set
// its keys must act as. An apply or destroy's policy names it; a plan's,
// which reaches its plan profile alone, never does, and its offer's does.
func deleteSignIn(ctx context.Context, profiles Profiles, s start.Started) (engine.DeleteSignIn, error) {
	name := cmp.Or(s.Policy.Profiles[config.PhaseDeleteSignin], s.Offer.Profiles[config.PhaseDeleteSignin])
	if name == "" {
		return engine.DeleteSignIn{}, nil
	}
	p, ok, err := profiles.Profile(ctx, name)
	if err != nil {
		return engine.DeleteSignIn{}, fmt.Errorf("read the delete sign-in's profile %s: %w", name, err)
	}
	if !ok {
		return engine.DeleteSignIn{}, nil
	}
	d := engine.DeleteSignIn{Profile: name}
	if ic := p.IdentityCenter; ic != nil {
		d.Account, d.PermissionSet = ic.AccountID, ic.RoleName
	}
	return d, nil
}
