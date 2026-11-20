package config

import (
	"maps"
	"slices"

	"github.com/leeovery/terrace/internal/unit"
)

// Levels are the levels, least strict first.
func Levels() []Level { return []Level{LevelAllow, LevelHuman, LevelNever} }

// Default is the tier of units no tier matches.
func (c *Config) Default() Tier { return c.defaultTier.clone() }

// Tiers are the tiers in file order, the order a unit's match is tried in.
func (c *Config) Tiers() []Tier {
	tiers := make([]Tier, len(c.tiers))
	for i, t := range c.tiers {
		tiers[i] = t.clone()
	}
	return tiers
}

// TierFor is the tier of u: the first whose match it fits, else the default.
func (c *Config) TierFor(u unit.Path) Tier {
	return c.tier(c.tierIndex(u)).clone()
}

// clone is t with slices and maps of its own.
func (t Tier) clone() Tier {
	t.Match = slices.Clone(t.Match)
	t.PlanArgs = slices.Clone(t.PlanArgs)
	t.OutputArgs = slices.Clone(t.OutputArgs)
	t.Profiles = maps.Clone(t.Profiles)
	return t
}
