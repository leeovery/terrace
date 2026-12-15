package start

import (
	"context"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/repo"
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
// its start knows, as config.Phase.Runs says: the plan's, then the
// apply's. The delete sign-in is approval's, never the start's; a plan's
// offer runs under the apply's once it's taken.
func phasesOf(verb config.Verb, policy config.Policy) []phase {
	var phases []phase
	for _, n := range config.StartPhases() {
		if n.Runs(verb, policy.Level, policy.Profiles[config.PhaseDeleteSignin] != "") {
			phases = append(phases, phase{name: n, profile: policy.Profiles[n]})
		}
	}
	return phases
}

// UsesEnvironment reports whether a command of verbs from cwd may run a
// phase with the environment's own credentials, as the config of the repo
// f finds cwd in says (config.Config.RunsWithEnvironment). A repo, or a
// config, that can't be read takes none: the command refuses on it before
// it asks the cloud.
func UsesEnvironment(ctx context.Context, f repo.Finder, cwd string, verbs ...config.Verb) bool {
	r, err := f.Find(ctx, cwd)
	if err != nil {
		return false
	}
	conf, err := config.LoadOrZero(r.Config)
	return err == nil && conf.RunsWithEnvironment(verbs...)
}
