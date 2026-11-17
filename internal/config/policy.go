package config

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/unit"
)

// Unit is a unit as policy sees it: its path, and its account's name, empty
// where it has none.
type Unit struct {
	Path    unit.Path
	Account account.Name
}

// Policy is what a run of a verb over its units needs, from its units'
// tiers. Its zero value has the unknown level, the strictest, so a Policy
// never set reads as refused.
type Policy struct {
	// Level is the strictest any unit's tier sets for the verb.
	Level Level
	// Tier is the tier the run shows: its strictest unit's, between tiers
	// equally strict the first in the file, the default after every tier.
	Tier TierName
	// Strictest are the units whose tier sets Level, in the order given.
	Strictest []unit.Path
	// Expiry is the shortest plan expiry among the units' tiers.
	Expiry time.Duration
	// PlanArgs and OutputArgs are the arguments of every tier the units
	// take, each tier's once, in file order, the default's last.
	PlanArgs   []string
	OutputArgs []string
	// Profiles are the run's profile for each phase the verb reaches where
	// a unit's tier names one; a phase with none runs with the credentials
	// the environment has.
	Profiles map[Phase]ProfileName
}

// ErrNoUnits is returned when a policy is asked for a run of no units.
var ErrNoUnits error = noUnitsError{}

type noUnitsError struct{}

func (noUnitsError) Error() string { return "a run needs at least one unit" }

// Kind is errkind.KindNoUnits.
func (noUnitsError) Kind() errkind.Kind { return errkind.KindNoUnits }

// NeverError refuses a run whose units include a tier that never allows
// its verb.
type NeverError struct {
	Verb  Verb
	Tier  TierName
	Units []unit.Path
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *NeverError) Error() string {
	return fmt.Sprintf("tier %s never allows %s, for %d unit(s)", e.Tier, e.Verb, len(e.Units))
}

// Kind is errkind.KindNever.
func (e *NeverError) Kind() errkind.Kind { return errkind.KindNever }

// ProfilesError refuses a run whose units name different profiles for one
// phase, or a profile made from the account of a unit with none.
type ProfilesError struct {
	Conflicts   []ProfileConflict
	Accountless []AccountlessProfile
}

// ProfileConflict is a phase whose units name more than one profile.
type ProfileConflict struct {
	Phase Phase
	// Needs are each account and the profile it needs, in the order their
	// units came.
	Needs []ProfileNeed
}

// ProfileNeed is the profile an account's units need for a phase. Account
// is empty for units with no account.
type ProfileNeed struct {
	Account account.Name
	Profile ProfileName
	Units   []unit.Path
}

// AccountlessProfile is a unit with no account whose tier names a profile
// made from its account's name.
type AccountlessProfile struct {
	Unit    unit.Path
	Phase   Phase
	Profile ProfileTemplate
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *ProfilesError) Error() string {
	var parts []string
	for _, c := range e.Conflicts {
		needs := make([]string, len(c.Needs))
		for i, n := range c.Needs {
			needs[i] = fmt.Sprintf("account %q needs %q", n.Account, n.Profile)
		}
		parts = append(parts, fmt.Sprintf("%s profiles differ: %s", c.Phase, strings.Join(needs, ", ")))
	}
	for _, a := range e.Accountless {
		parts = append(parts, fmt.Sprintf("%s has no account for its %s profile %q", a.Unit, a.Phase, a.Profile))
	}
	return strings.Join(parts, "; ")
}

// Kind is errkind.KindProfiles.
func (e *ProfilesError) Kind() errkind.Kind { return errkind.KindProfiles }

// Policy is what a run of v over units needs. It refuses a run that a tier
// never allows with a *NeverError, ahead of any other refusal, and one
// whose units can't share a profile for a phase with a *ProfilesError.
func (c *Config) Policy(v Verb, units []Unit) (Policy, error) {
	if len(units) == 0 {
		return Policy{}, ErrNoUnits
	}
	if _, err := ParseVerb(string(v)); err != nil {
		return Policy{}, fmt.Errorf("policy: %w", err)
	}
	indexes := make([]int, len(units))
	for i, u := range units {
		indexes[i] = c.tierIndex(u.Path)
	}
	p := c.strictest(v, units, indexes)
	if p.Level == LevelNever {
		return Policy{}, &NeverError{Verb: v, Tier: p.Tier, Units: p.Strictest}
	}
	profiles, err := c.profiles(v, units, indexes)
	if err != nil {
		return Policy{}, err
	}
	p.Profiles = profiles
	p.Expiry = c.shortestExpiry(indexes)
	p.PlanArgs, p.OutputArgs = c.args(indexes)
	return p, nil
}

func (c *Config) strictest(v Verb, units []Unit, indexes []int) Policy {
	shown := indexes[0]
	for _, i := range indexes[1:] {
		level, shownLevel := c.tier(i).LevelFor(v), c.tier(shown).LevelFor(v)
		if level.StricterThan(shownLevel) || level == shownLevel && i < shown {
			shown = i
		}
	}
	p := Policy{Level: c.tier(shown).LevelFor(v), Tier: c.tier(shown).Name}
	for n, i := range indexes {
		if c.tier(i).LevelFor(v) == p.Level {
			p.Strictest = append(p.Strictest, units[n].Path)
		}
	}
	return p
}

func (c *Config) shortestExpiry(indexes []int) time.Duration {
	expiry := c.tier(indexes[0]).PlanExpiry
	for _, i := range indexes[1:] {
		expiry = min(expiry, c.tier(i).PlanExpiry)
	}
	return expiry
}

func (c *Config) args(indexes []int) (plan, output []string) {
	for _, i := range slices.Compact(slices.Sorted(slices.Values(indexes))) {
		plan = append(plan, c.tier(i).PlanArgs...)
		output = append(output, c.tier(i).OutputArgs...)
	}
	return plan, output
}

func (c *Config) profiles(v Verb, units []Unit, indexes []int) (map[Phase]ProfileName, error) {
	profiles := map[Phase]ProfileName{}
	refusal := &ProfilesError{}
	for _, phase := range v.phases() {
		var needs []ProfileNeed
		for n, u := range units {
			template := c.tier(indexes[n]).Profiles[phase]
			switch {
			case template == "":
			case template.NeedsAccount() && u.Account == "":
				refusal.Accountless = append(refusal.Accountless, AccountlessProfile{Unit: u.Path, Phase: phase, Profile: template})
			default:
				needs = addNeed(needs, u, template.Resolve(u.Account))
			}
		}
		if distinctProfiles(needs) > 1 {
			refusal.Conflicts = append(refusal.Conflicts, ProfileConflict{Phase: phase, Needs: needs})
		} else if len(needs) > 0 {
			profiles[phase] = needs[0].Profile
		}
	}
	if len(refusal.Conflicts) > 0 || len(refusal.Accountless) > 0 {
		return nil, refusal
	}
	return profiles, nil
}

// addNeed adds unit u, needing profile, to needs, joining the need of its
// account and profile where there's one.
func addNeed(needs []ProfileNeed, u Unit, profile ProfileName) []ProfileNeed {
	for i := range needs {
		if needs[i].Account == u.Account && needs[i].Profile == profile {
			needs[i].Units = append(needs[i].Units, u.Path)
			return needs
		}
	}
	return append(needs, ProfileNeed{Account: u.Account, Profile: profile, Units: []unit.Path{u.Path}})
}

func distinctProfiles(needs []ProfileNeed) int {
	seen := map[ProfileName]bool{}
	for _, n := range needs {
		seen[n.Profile] = true
	}
	return len(seen)
}
