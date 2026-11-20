// Package config reads terrace.hcl: the tiers that say what each verb needs
// in each part of the tree, the account guard, and the settings beside them.
package config

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/hcldiag"
	"github.com/leeovery/terrace/internal/unit"
)

// Config is a repo's terrace.hcl. Its values are read through its methods,
// each a copy of its own.
type Config struct {
	defaultTier Tier
	tiers       []Tier
	guard       *account.Guard
	dataHolding []string
	sourceMap   map[string]string
	parallelism int
}

// Zero is the config of a repo with no terrace.hcl: apply and destroy need a
// person everywhere, and there's no account guard.
func Zero() *Config {
	return &Config{defaultTier: defaultTier()}
}

func defaultTier() Tier {
	return Tier{Name: DefaultTier, Apply: LevelHuman, Destroy: LevelHuman, PlanExpiry: DefaultPlanExpiry}
}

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

// Guard is the account guard, nil where there's none.
func (c *Config) Guard() *account.Guard {
	if c.guard == nil {
		return nil
	}
	g := *c.guard
	return &g
}

// DataHolding are the resource types terrace.hcl adds to the data-holding
// list.
func (c *Config) DataHolding() []string { return slices.Clone(c.dataHolding) }

// SourceMap maps each module source to the local checkout --local uses.
func (c *Config) SourceMap() map[string]string { return maps.Clone(c.sourceMap) }

// Parallelism caps how many units run at once; 0 leaves Terragrunt's own
// default.
func (c *Config) Parallelism() int { return c.parallelism }

// LongestPlanExpiry is the longest a plan lasts in any tier, the default
// included: DefaultPlanExpiry where none sets a longer one.
func (c *Config) LongestPlanExpiry() time.Duration {
	longest := c.defaultTier.PlanExpiry
	for _, t := range c.tiers {
		longest = max(longest, t.PlanExpiry)
	}
	return longest
}

// TierFor is the tier of u: the first whose match it fits, else the default.
func (c *Config) TierFor(u unit.Path) Tier {
	return c.tier(c.tierIndex(u)).clone()
}

// tierIndex is the place of u's tier in file order, the default's coming
// after every tier.
func (c *Config) tierIndex(u unit.Path) int {
	for i, t := range c.tiers {
		if t.Matches(u) {
			return i
		}
	}
	return len(c.tiers)
}

// tier is the tier at i in file order, without a copy, for reading inside
// the package.
func (c *Config) tier(i int) Tier {
	if i == len(c.tiers) {
		return c.defaultTier
	}
	return c.tiers[i]
}

// Load reads the terrace.hcl at path, which the caller found there: a repo
// with none takes Zero without loading. A file gone since, or one it can't
// read, is a *hcldiag.Error, as one it can't make sense of is.
func Load(path string) (*Config, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, &hcldiag.Error{Diagnostics: hcl.Diagnostics{
			hcldiag.At(hcldiag.FileStart(path), hcldiag.Message{
				Summary: "Unreadable config",
				Detail:  fmt.Sprintf("terrace can't read %s: %v.", path, err),
			}),
		}}
	}
	return Parse(src, path)
}

// LoadOrZero is the config of a repo whose terrace.hcl is at path, as the
// repo was found with it: Zero where path is empty, as for a repo with
// none, and else what Load reads.
func LoadOrZero(path string) (*Config, error) {
	if path == "" {
		return Zero(), nil
	}
	return Load(path)
}

// Parse reads src, the terrace.hcl named filename. A config it can't make
// sense of is a *hcldiag.Error.
func Parse(src []byte, filename string) (*Config, error) {
	parser := hclparse.NewParser()
	file, diags := parser.ParseHCL(src, filename)
	if !diags.HasErrors() {
		var cfg *Config
		cfg, diags = decode(file.Body)
		if !diags.HasErrors() {
			return cfg, nil
		}
	}
	return nil, &hcldiag.Error{Diagnostics: diags, Files: parser.Files()}
}
