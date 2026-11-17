package config

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/errkind"
)

// Verb is what a run does to its units.
type Verb int

// The verbs a run can take.
const (
	Plan Verb = iota
	Output
	Apply
	Destroy
)

var verbNames = [...]string{Plan: "plan", Output: "output", Apply: "apply", Destroy: "destroy"}

func (v Verb) String() string { return verbNames[v] }

// Phase is a part of a run that runs with a profile of its own.
type Phase int

// The phases: planning, applying, and deleting with the delete sign-in's
// credentials.
const (
	PlanPhase Phase = iota
	ApplyPhase
	DeleteSigninPhase
)

var phaseNames = [...]string{PlanPhase: "plan", ApplyPhase: "apply", DeleteSigninPhase: "delete_signin"}

func (p Phase) String() string { return phaseNames[p] }

// phases are the phases a run of v can reach: plan and output run with the
// plan profile alone; apply and destroy plan, apply, and may need the sign-in.
func (v Verb) phases() []Phase {
	if v == Plan || v == Output {
		return []Phase{PlanPhase}
	}
	return []Phase{PlanPhase, ApplyPhase, DeleteSigninPhase}
}

// level is what v needs in t: plan and output are always allowed.
func (t Tier) level(v Verb) Level {
	switch v {
	case Apply:
		return t.Apply
	case Destroy:
		return t.Destroy
	default:
		return Allow
	}
}

func (t Tier) profile(p Phase) string {
	switch p {
	case ApplyPhase:
		return t.ApplyProfile
	case DeleteSigninPhase:
		return t.DeleteSignin
	default:
		return t.PlanProfile
	}
}

// Unit is a unit as policy sees it: its slash path from the root, and the
// name of its account, empty where it has none.
type Unit struct {
	Path    string
	Account string
}

// Profiles are a run's profile for each phase, empty for one that names
// none, where the run uses the credentials the environment has.
type Profiles struct {
	Plan         string
	Apply        string
	DeleteSignin string
}

func (p *Profiles) set(phase Phase, profile string) {
	switch phase {
	case ApplyPhase:
		p.Apply = profile
	case DeleteSigninPhase:
		p.DeleteSignin = profile
	default:
		p.Plan = profile
	}
}

// Policy is what a run of a verb over its units needs, from its units'
// tiers.
type Policy struct {
	// Level is the strictest any unit's tier sets for the verb.
	Level Level
	// Tier is the tier the run shows: its strictest unit's, between tiers
	// equally strict the first in the file, the default after every tier.
	Tier string
	// Strictest are the units whose tier sets Level, in the order given.
	Strictest []string
	// Expiry is the shortest plan expiry among the units' tiers.
	Expiry time.Duration
	// PlanArgs and OutputArgs are the arguments of every tier the units
	// take, each tier's once, in file order.
	PlanArgs   []string
	OutputArgs []string
	// Profiles are filled for the phases the verb reaches.
	Profiles Profiles
}

// ErrNoUnits is the error of a policy asked for a run of no units.
var ErrNoUnits = noUnitsError{}

type noUnitsError struct{}

func (noUnitsError) Error() string      { return "a run needs at least one unit" }
func (noUnitsError) Kind() errkind.Kind { return errkind.KindNoUnits }

// ProfilesError refuses a run whose units need different profiles for one
// phase, or a profile naming the account of a unit with none.
type ProfilesError struct {
	Conflicts   []ProfileConflict
	Accountless []AccountlessProfile
}

// ProfileConflict is a phase whose units need more than one profile.
type ProfileConflict struct {
	Phase Phase
	// Needs are each account and the profile it needs, in the order their
	// units came.
	Needs []ProfileNeed
}

// ProfileNeed is the profile an account's units need for a phase. Account
// is empty for units with no account, and Profile for units whose tier
// names none.
type ProfileNeed struct {
	Account string
	Profile string
	Units   []string
}

// AccountlessProfile is a unit with no account whose tier names a profile
// made from its account's name.
type AccountlessProfile struct {
	Unit    string
	Phase   Phase
	Profile string
}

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

// Policy is what a run of v over units needs. It refuses, with a
// ProfilesError, a run whose units can't share one profile for a phase.
func (c *Config) Policy(v Verb, units []Unit) (Policy, error) {
	if len(units) == 0 {
		return Policy{}, ErrNoUnits
	}
	indexes := make([]int, len(units))
	for i, u := range units {
		indexes[i] = c.tierIndex(u.Path)
	}
	p := c.strictest(v, units, indexes)
	p.Expiry = c.shortestExpiry(indexes)
	p.PlanArgs, p.OutputArgs = c.args(indexes)
	profiles, err := c.profiles(v, units, indexes)
	if err != nil {
		return Policy{}, err
	}
	p.Profiles = profiles
	return p, nil
}

func (c *Config) strictest(v Verb, units []Unit, indexes []int) Policy {
	shown := indexes[0]
	for _, i := range indexes[1:] {
		level, shownLevel := c.tier(i).level(v), c.tier(shown).level(v)
		if level > shownLevel || level == shownLevel && i < shown {
			shown = i
		}
	}
	p := Policy{Level: c.tier(shown).level(v), Tier: c.tier(shown).Name}
	for n, i := range indexes {
		if c.tier(i).level(v) == p.Level {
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
	taken := slices.Compact(slices.Sorted(slices.Values(indexes)))
	for _, i := range taken {
		plan = append(plan, c.tier(i).PlanArgs...)
		output = append(output, c.tier(i).OutputArgs...)
	}
	return plan, output
}

func (c *Config) profiles(v Verb, units []Unit, indexes []int) (Profiles, error) {
	var profiles Profiles
	refusal := &ProfilesError{}
	for _, phase := range v.phases() {
		var needs []ProfileNeed
		for n, u := range units {
			template := c.tier(indexes[n]).profile(phase)
			if strings.Contains(template, accountPlaceholder) && u.Account == "" {
				refusal.Accountless = append(refusal.Accountless, AccountlessProfile{Unit: u.Path, Phase: phase, Profile: template})
				continue
			}
			needs = addNeed(needs, u, strings.ReplaceAll(template, accountPlaceholder, u.Account))
		}
		if distinctProfiles(needs) > 1 {
			refusal.Conflicts = append(refusal.Conflicts, ProfileConflict{Phase: phase, Needs: needs})
		} else if len(needs) > 0 {
			profiles.set(phase, needs[0].Profile)
		}
	}
	if len(refusal.Conflicts) > 0 || len(refusal.Accountless) > 0 {
		return Profiles{}, refusal
	}
	return profiles, nil
}

// addNeed adds unit u, needing profile, to needs, joining the need of its
// account and profile where there's one.
func addNeed(needs []ProfileNeed, u Unit, profile string) []ProfileNeed {
	for i := range needs {
		if needs[i].Account == u.Account && needs[i].Profile == profile {
			needs[i].Units = append(needs[i].Units, u.Path)
			return needs
		}
	}
	return append(needs, ProfileNeed{Account: u.Account, Profile: profile, Units: []string{u.Path}})
}

func distinctProfiles(needs []ProfileNeed) int {
	seen := map[string]bool{}
	for _, n := range needs {
		seen[n.Profile] = true
	}
	return len(seen)
}
