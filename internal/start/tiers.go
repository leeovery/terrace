package start

import (
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
)

// tiers are a run's tiers, settled.
type tiers struct {
	policy       config.Policy
	offer        config.Policy
	offerRefused error
	levels       seam.TierLevels
}

// settle settles the tiers of a run of verb over units: the verb's policy,
// which refuses the run as config.Policy does, and for a plan its offer's,
// the apply's, which refuses only the offer.
func settle(conf *config.Config, verb config.Verb, units []config.Unit) (tiers, error) {
	policy, err := conf.Policy(verb, units)
	if err != nil {
		return tiers{}, err
	}
	t := tiers{policy: policy, levels: levels(conf, units)}
	if verb == config.VerbPlan {
		t.offer, t.offerRefused = conf.Policy(config.VerbApply, units)
	}
	return t, nil
}

// levels are what apply and destroy each need across units: the strictest
// of their tiers, as a policy's level is. The record reads a plan's later
// rounds, once its offer is taken, at Levels.Apply, so it's the strictest
// apply of every unit, never the shown tier's alone, which for a plan is
// merely the first in the file.
func levels(conf *config.Config, units []config.Unit) seam.TierLevels {
	return seam.TierLevels{Apply: strictest(conf, config.VerbApply, units), Destroy: strictest(conf, config.VerbDestroy, units)}
}

func strictest(conf *config.Config, v config.Verb, units []config.Unit) config.Level {
	level := config.LevelAllow
	for _, u := range units {
		if l := conf.TierFor(u.Path).LevelFor(v); l.StricterThan(level) {
			level = l
		}
	}
	return level
}
