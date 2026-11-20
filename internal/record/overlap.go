package record

import (
	"slices"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/unit"
)

// Overlap is the first of runs in the way of a run of verb over units, and
// false where none is (4.2): an apply or destroy is refused by a run that
// holds any of its units, and a plan by one that's changing any of them.
// Units are compared by their paths from the root.
func Overlap(runs []RunState, verb config.Verb, units []unit.Path) (RunState, bool) {
	wanted := make(map[unit.Path]bool, len(units))
	for _, u := range units {
		wanted[u] = true
	}
	for _, r := range runs {
		if r.refuses(verb) && r.holdsAny(wanted) {
			return r, true
		}
	}
	return RunState{}, false
}

// refuses reports whether the run's hold on its units refuses a run of verb
// over them.
func (s RunState) refuses(verb config.Verb) bool {
	if verb == config.VerbPlan {
		return s.Changing()
	}
	return s.Holds()
}

// HoldsUnit reports whether the run is known to hold u against other
// applies and destroys, as Holds says it holds its units: u is among them
// as far as its record can be read. An unreadable run whose start can't be
// read may hold any unit, which Overlap allows for, but is known to hold
// none.
func (s RunState) HoldsUnit(u unit.Path) bool {
	return s.Holds() && slices.Contains(s.UnitPaths(), u)
}

// holdsAny reports whether the run holds any of units: an unreadable run
// whose start can't be read may hold any unit there is.
func (s RunState) holdsAny(units map[unit.Path]bool) bool {
	if s.Unreadable != nil && s.State == "" {
		return true
	}
	for _, u := range s.Units {
		if units[u.Path] {
			return true
		}
	}
	return false
}
