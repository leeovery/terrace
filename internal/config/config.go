// Package config reads terrace.hcl: the tiers that say what each verb needs
// in each part of the tree, the account guard, and the settings beside them.
package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclparse"

	"github.com/leeovery/terrace/internal/errkind"
)

// DefaultTier is the name of the tier units that match no tier take.
const DefaultTier = "default"

// DefaultPlanExpiry is how long a plan lasts in a tier that sets no expiry.
const DefaultPlanExpiry = time.Hour

// Level is what a verb needs in a tier, ordered from the least strict.
type Level int

// The levels: Allow runs with no approval, Human waits for a person, and
// Never refuses the run before it starts.
const (
	Allow Level = iota
	Human
	Never
)

var levelNames = [...]string{Allow: "allow", Human: "human", Never: "never"}

func (l Level) String() string { return levelNames[l] }

// Tier is a tier's settings, with what it leaves out filled in.
type Tier struct {
	Name string
	// Match is empty for the default tier, which takes the units no other
	// tier matches.
	Match        []Glob
	Apply        Level
	Destroy      Level
	PlanArgs     []string
	OutputArgs   []string
	PlanExpiry   time.Duration
	PlanProfile  string
	ApplyProfile string
	DeleteSignin string
}

// Matches reports whether unit, a slash path from the root, fits the tier's
// match.
func (t Tier) Matches(unit string) bool {
	for _, g := range t.Match {
		if g.Match(unit) {
			return true
		}
	}
	return false
}

// Guard is the account guard: each unit's expected account ID is read from
// File, the nearest one at or above the unit, at Attribute, a dotted path
// such as locals.account_id.
type Guard struct {
	File      string
	Attribute string
}

// Config is a repo's terrace.hcl.
type Config struct {
	// Default is the tier of units no tier matches.
	Default Tier
	// Tiers are in file order, the order a unit's match is tried in.
	Tiers []Tier
	// Guard is nil where there's no account guard.
	Guard       *Guard
	DataHolding []string
	SourceMap   map[string]string
	// Parallelism is 0 where it's unset.
	Parallelism int
}

// Zero is the config of a repo with no terrace.hcl: apply and destroy need a
// person everywhere, and there's no account guard.
func Zero() *Config {
	return &Config{Default: defaultTier()}
}

func defaultTier() Tier {
	return Tier{Name: DefaultTier, Apply: Human, Destroy: Human, PlanExpiry: DefaultPlanExpiry}
}

// TierFor is the tier of unit, a slash path from the root: the first whose
// match it fits, else the default.
func (c *Config) TierFor(unit string) Tier {
	return c.tier(c.tierIndex(unit))
}

// tierIndex is the place of unit's tier in file order, the default's coming
// after every tier.
func (c *Config) tierIndex(unit string) int {
	for i, t := range c.Tiers {
		if t.Matches(unit) {
			return i
		}
	}
	return len(c.Tiers)
}

func (c *Config) tier(i int) Tier {
	if i == len(c.Tiers) {
		return c.Default
	}
	return c.Tiers[i]
}

// Error is a config terrace can't read, terrace.hcl or a guard file, with
// HCL's diagnostics at each file and line.
type Error struct {
	Diagnostics hcl.Diagnostics
	// Files are the sources the diagnostics point into, by name.
	Files map[string]*hcl.File
}

func (e *Error) Error() string { return e.Diagnostics.Error() }

// Kind is errkind.KindConfig.
func (e *Error) Kind() errkind.Kind { return errkind.KindConfig }

// WriteText writes the diagnostics as HCL's own text, wrapped at width
// (0 for no wrapping), with the source lines they point at.
func (e *Error) WriteText(w io.Writer, width uint, color bool) error {
	return hcl.NewDiagnosticTextWriter(w, e.Files, width, color).WriteDiagnostics(e.Diagnostics)
}

// Load reads the terrace.hcl at path, and gives Zero where there's none.
func Load(path string) (*Config, error) {
	src, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Zero(), nil
	}
	if err != nil {
		return nil, &Error{Diagnostics: hcl.Diagnostics{{
			Severity: hcl.DiagError,
			Summary:  "Unreadable config",
			Detail:   fmt.Sprintf("terrace can't read %s: %v.", path, err),
		}}}
	}
	return Parse(src, path)
}

// Parse reads src, the terrace.hcl named filename.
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
	return nil, &Error{Diagnostics: diags, Files: parser.Files()}
}
