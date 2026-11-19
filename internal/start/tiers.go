package start

import (
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
)

// tiers are a run's tiers, settled.
type tiers struct {
	policy       config.Policy
	offer        config.Policy
	offerRefused error
	levels       seam.TierLevels
}

// settle settles the tiers of a run of verb over units: the verb's policy,
// which refuses the run as config.Policy does, then the plan arguments it
// gives, and for a plan its offer's policy, the apply's, which refuses
// only the offer. Levels are what apply and destroy each need across the
// units, as a policy's level is: the record reads a plan's later rounds,
// once its offer is taken, at Levels.Apply.
func settle(conf *config.Config, verb config.Verb, units []config.Unit) (tiers, error) {
	policy, err := conf.Policy(verb, units)
	if err != nil {
		return tiers{}, err
	}
	if err := ensurePlanArgs(verb, policy.PlanArgs); err != nil {
		return tiers{}, err
	}
	t := tiers{policy: policy, levels: seam.TierLevels{
		Apply:   conf.Level(config.VerbApply, units),
		Destroy: conf.Level(config.VerbDestroy, units),
	}}
	if verb == config.VerbPlan {
		t.offer, t.offerRefused = conf.Policy(config.VerbApply, units)
	}
	return t, nil
}

// ensurePlanArgs refuses plan arguments that change what terrace reads of a
// plan, and for a destroy, those that narrow its plan, which Terragrunt's
// destroy wouldn't narrow the same way (spec 4.3.13), before the run has a
// code (4.1.2).
func ensurePlanArgs(verb config.Verb, args []string) error {
	if refused := terragrunt.RefusedPlanArgs(args); len(refused) > 0 {
		return &terragrunt.PlanArgsError{Args: refused}
	}
	if narrowing := terragrunt.Narrowing(args); verb == config.VerbDestroy && len(narrowing) > 0 {
		return &terragrunt.NarrowedDestroyError{Args: narrowing}
	}
	return nil
}

// phase is a phase a run reaches as it starts, and the profile it runs
// with: empty, the environment's own credentials.
type phase struct {
	name    config.Phase
	profile config.ProfileName
}

// phasesOf are the phases a run of verb runs under policy with credentials
// its start knows: the plan's, then an apply's, and a destroy's where its
// tier allows it. A destroy that waits for a person runs under the delete
// sign-in (spec 5.1.3, 6.1.1), which is approval's, as is an apply's that
// deletes; a plan's offer runs under the apply's once it's taken.
func phasesOf(verb config.Verb, policy config.Policy) []phase {
	names := []config.Phase{config.PhasePlan}
	if verb == config.VerbApply || verb == config.VerbDestroy && policy.Level == config.LevelAllow {
		names = append(names, config.PhaseApply)
	}
	phases := make([]phase, len(names))
	for i, n := range names {
		phases[i] = phase{name: n, profile: policy.Profiles[n]}
	}
	return phases
}
