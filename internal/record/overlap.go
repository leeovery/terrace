package record

import (
	"path"

	"github.com/leeovery/terrace/internal/seam"
)

// Overlap is the first of runs in the way of a run of verb over units, and
// false where none is (4.2): an apply or destroy is refused by a run that
// holds any of its units, and a plan by one that's changing any of them.
// Units are compared by their paths from the root.
func Overlap(runs []RunState, verb seam.Verb, units []string) (RunState, bool) {
	wanted := make(map[string]bool, len(units))
	for _, u := range units {
		wanted[path.Clean(u)] = true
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
func (s RunState) refuses(verb seam.Verb) bool {
	if verb == seam.VerbPlan {
		return s.Changing()
	}
	return s.Holds()
}

func (s RunState) holdsAny(units map[string]bool) bool {
	for _, u := range s.Units {
		if units[path.Clean(u.Path)] {
			return true
		}
	}
	return false
}
