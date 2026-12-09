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
	Verb Verb
	// Tiers are each tier that never allows Verb, with its units, in file
	// order, the default after every tier.
	Tiers []TierUnits
}

// TierUnits are a tier and those of a run's units that take it, in the
// order given.
type TierUnits struct {
	Tier  TierName
	Units []unit.Path
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *NeverError) Error() string {
	tiers := make([]string, len(e.Tiers))
	for i, t := range e.Tiers {
		tiers[i] = fmt.Sprintf("tier %s, for %d unit(s)", t.Tier, len(t.Units))
	}
	return fmt.Sprintf("%s is never allowed: %s", e.Verb, strings.Join(tiers, "; "))
}

// Kind is errkind.KindNever.
func (e *NeverError) Kind() errkind.Kind { return errkind.KindNever }

// NoAccountError refuses an apply or destroy, with the account guard set,
// over units with no guard file above them, whose account terrace can't
// check.
type NoAccountError struct {
	Verb  Verb
	Units []unit.Path
	// GuardFile is the guard file's name, as the account guard names it.
	GuardFile account.GuardFile
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *NoAccountError) Error() string {
	return fmt.Sprintf("%s needs each unit's account, and %d unit(s) have no guard file above them", e.Verb, len(e.Units))
}

// Kind is errkind.KindNoAccount.
func (e *NoAccountError) Kind() errkind.Kind { return errkind.KindNoAccount }

// ProfilesError refuses a run whose units name different profiles for one
// phase, a profile made from the account of a unit with none, or one made
// from an account's name that no AWS config could name.
type ProfilesError struct {
	Conflicts   []ProfileConflict
	Accountless []AccountlessProfile
	Invalid     []InvalidProfile
	// GuardFile is the guard file's name, as the account guard names it,
	// whose folder gives a unit its account; empty with no account guard.
	GuardFile account.GuardFile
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

// InvalidProfile is a unit whose tier names a profile made from its
// account's name, the name of its guard file's folder, which makes one no
// AWS config could name.
type InvalidProfile struct {
	Unit    unit.Path
	Phase   Phase
	Profile ProfileName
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
	for _, i := range e.Invalid {
		parts = append(parts, fmt.Sprintf("%s's %s profile %q is no profile's name", i.Unit, i.Phase, i.Profile))
	}
	return strings.Join(parts, "; ")
}

// Kind is errkind.KindProfiles.
func (e *ProfilesError) Kind() errkind.Kind { return errkind.KindProfiles }

// Policy is what a run of v over units needs. It refuses, in this order, a
// run that a tier never allows with a *NeverError; an apply or destroy over
// units with no account, with the account guard set, with a
// *NoAccountError; and one whose units can't share a profile for a phase,
// or whose account's name makes a profile no AWS config could name, with a
// *ProfilesError. A unit with a zero path is unit.ErrInvalidPath:
// the root is unit.Root().
func (c *Config) Policy(v Verb, units []Unit) (Policy, error) {
	if len(units) == 0 {
		return Policy{}, ErrNoUnits
	}
	if _, err := ParseVerb(string(v)); err != nil {
		return Policy{}, fmt.Errorf("policy: %w", err)
	}
	indexes := make([]int, len(units))
	for i, u := range units {
		if u.Path.IsZero() {
			return Policy{}, fmt.Errorf("policy: unit %d has no path: %w", i, unit.ErrInvalidPath)
		}
		indexes[i] = c.tierIndex(u.Path)
	}
	p := c.strictest(v, units, indexes)
	if p.Level == LevelNever {
		return Policy{}, &NeverError{Verb: v, Tiers: c.byTier(units, indexes, v)}
	}
	if err := c.refuseAccountless(v, units); err != nil {
		return Policy{}, err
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

// Level is what v needs across units, the strictest of their tiers, as a
// Policy's Level is, whatever else a policy of them would refuse. Of no
// units it's the unknown level, the strictest.
func (c *Config) Level(v Verb, units []Unit) Level {
	if len(units) == 0 {
		return ""
	}
	indexes := make([]int, len(units))
	for i, u := range units {
		indexes[i] = c.tierIndex(u.Path)
	}
	return c.strictest(v, units, indexes).Level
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

// byTier are the tiers that never allow v, each with its units.
func (c *Config) byTier(units []Unit, indexes []int, v Verb) []TierUnits {
	var tiers []TierUnits
	for _, i := range slices.Compact(slices.Sorted(slices.Values(indexes))) {
		if c.tier(i).LevelFor(v) != LevelNever {
			continue
		}
		t := TierUnits{Tier: c.tier(i).Name}
		for n, u := range units {
			if indexes[n] == i {
				t.Units = append(t.Units, u.Path)
			}
		}
		tiers = append(tiers, t)
	}
	return tiers
}

// refuseAccountless refuses an apply or destroy, with the guard set, over
// units with no account, which the guard can't check before they change.
func (c *Config) refuseAccountless(v Verb, units []Unit) error {
	if c.guard == nil || v != VerbApply && v != VerbDestroy {
		return nil
	}
	var accountless []unit.Path
	for _, u := range units {
		if u.Account == "" {
			accountless = append(accountless, u.Path)
		}
	}
	if len(accountless) == 0 {
		return nil
	}
	return &NoAccountError{Verb: v, Units: accountless, GuardFile: c.guard.File}
}

// profilesRefusal is a refusal of profiles, empty until a unit's profile
// is refused.
func (c *Config) profilesRefusal() *ProfilesError {
	refusal := &ProfilesError{}
	if c.guard != nil {
		refusal.GuardFile = c.guard.File
	}
	return refusal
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
	refusal := c.profilesRefusal()
	for _, phase := range v.phases() {
		var needs []ProfileNeed
		for n, u := range units {
			if profile, ok := c.resolve(u, indexes[n], phase, refusal); ok {
				needs = addNeed(needs, u, profile)
			}
		}
		if distinctProfiles(needs) > 1 {
			refusal.Conflicts = append(refusal.Conflicts, ProfileConflict{Phase: phase, Needs: needs})
		} else if len(needs) > 0 {
			profiles[phase] = needs[0].Profile
		}
	}
	if refusal.refuses() {
		return nil, refusal
	}
	return profiles, nil
}

// UnitProfiles are the profiles each of units' tiers names for each phase,
// made from the unit's account's name as Policy makes them, units in their
// order: a phase its tier names none for is missing. A profile made from
// the account of a unit with none, or from an account's name that no AWS
// config could name, is refused with a *ProfilesError, as Policy refuses
// it; profiles that differ between units are each kept. A unit with a zero
// path is unit.ErrInvalidPath.
func (c *Config) UnitProfiles(units []Unit) ([]map[Phase]ProfileName, error) {
	out := make([]map[Phase]ProfileName, len(units))
	refusal := c.profilesRefusal()
	for i, u := range units {
		if u.Path.IsZero() {
			return nil, fmt.Errorf("profiles: unit %d has no path: %w", i, unit.ErrInvalidPath)
		}
		out[i] = map[Phase]ProfileName{}
		for _, phase := range Phases() {
			if profile, ok := c.resolve(u, c.tierIndex(u.Path), phase, refusal); ok {
				out[i][phase] = profile
			}
		}
	}
	if refusal.refuses() {
		return nil, refusal
	}
	return out, nil
}

// resolve is u's profile for phase, made from the template its tier, of
// index, names, and false where it has none: a template it doesn't name,
// or one refusal takes, needing the account of a unit with none, or making
// no AWS profile's name.
func (c *Config) resolve(u Unit, index int, phase Phase, refusal *ProfilesError) (ProfileName, bool) {
	template := c.tier(index).Profiles[phase]
	profile := template.Resolve(u.Account)
	switch {
	case template == "":
	case template.NeedsAccount() && u.Account == "":
		refusal.Accountless = append(refusal.Accountless, AccountlessProfile{Unit: u.Path, Phase: phase, Profile: template})
	case !profile.Valid():
		refusal.Invalid = append(refusal.Invalid, InvalidProfile{Unit: u.Path, Phase: phase, Profile: profile})
	default:
		return profile, true
	}
	return "", false
}

// refuses reports whether e refuses anything.
func (e *ProfilesError) refuses() bool {
	return len(e.Conflicts) > 0 || len(e.Accountless) > 0 || len(e.Invalid) > 0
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
