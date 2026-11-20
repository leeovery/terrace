package config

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
