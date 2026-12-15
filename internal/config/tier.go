package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/unit"
)

// TierName names a tier.
type TierName string

// DefaultTier is the name of the tier units that match no tier take.
const DefaultTier TierName = "default"

// DefaultPlanExpiry is how long a plan lasts in a tier that sets no expiry.
const DefaultPlanExpiry = time.Hour

// accountPlaceholder in a profile's name is the name of the unit's account.
const accountPlaceholder = "{account}"

// ProfileTemplate is a profile's name as a tier writes it, which may hold
// {account}.
type ProfileTemplate string

// ProfileName is the name of a profile in the AWS config.
type ProfileName string

// ErrInvalidProfile is returned, wrapped, for a profile no AWS config could
// name: empty, edged with spaces, holding a control character, or braces
// other than {account}.
var ErrInvalidProfile = errors.New("a profile is a name with no control characters, which may hold {account} and no other braces")

// Valid reports whether p is a name an AWS config could give a profile:
// not empty, not edged with spaces, and holding no control characters and
// no braces.
func (p ProfileName) Valid() bool {
	s := string(p)
	return strings.TrimSpace(s) != "" && strings.TrimSpace(s) == s &&
		!strings.ContainsFunc(s, unicode.IsControl) && !strings.ContainsAny(s, "{}")
}

// ParseProfileTemplate reads a profile's name as a tier writes it: valid
// where the name it makes for an account is.
func ParseProfileTemplate(s string) (ProfileTemplate, error) {
	if !ProfileTemplate(s).Resolve("account").Valid() {
		return "", fmt.Errorf("%q: %w", s, ErrInvalidProfile)
	}
	return ProfileTemplate(s), nil
}

// NeedsAccount reports whether the template is made from the unit's account.
func (p ProfileTemplate) NeedsAccount() bool {
	return strings.Contains(string(p), accountPlaceholder)
}

// Resolve is the profile the template names for a unit in account a.
func (p ProfileTemplate) Resolve(a account.Name) ProfileName {
	return ProfileName(strings.ReplaceAll(string(p), accountPlaceholder, string(a)))
}

// Tier is a tier's settings, with what it leaves out filled in.
type Tier struct {
	Name TierName
	// Match is empty for the default tier, which takes the units no other
	// tier matches.
	Match      []Glob
	Apply      Level
	Destroy    Level
	PlanArgs   []string
	OutputArgs []string
	PlanExpiry time.Duration
	// Profiles are the profiles the tier names, by phase; a phase it names
	// none for sets no requirement.
	Profiles map[Phase]ProfileTemplate
}

// Matches reports whether unit fits the tier's match.
func (t Tier) Matches(u unit.Path) bool {
	return slices.ContainsFunc(t.Match, func(g Glob) bool { return g.Match(u) })
}

// namesNoProfileFor reports whether a run of v in t runs a phase its start
// knows that t names no profile for.
func (t Tier) namesNoProfileFor(v Verb) bool {
	return slices.ContainsFunc(StartPhases(), func(p Phase) bool {
		return p.Runs(v, t.LevelFor(v), t.signs()) && t.Profiles[p] == ""
	})
}

// signs reports whether t names a delete sign-in.
func (t Tier) signs() bool { return t.Profiles[PhaseDeleteSignin] != "" }

// LevelFor is what v needs in the tier: plan and output are always allowed,
// and a verb it doesn't know needs the unknown level, which ranks
// strictest.
func (t Tier) LevelFor(v Verb) Level {
	switch v {
	case VerbPlan, VerbOutput:
		return LevelAllow
	case VerbApply:
		return t.Apply
	case VerbDestroy:
		return t.Destroy
	}
	return ""
}
