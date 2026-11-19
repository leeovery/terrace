package engine

import (
	"slices"

	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// waitsOf are why each of a round's planned units waits for the next round,
// and the units whose plans read mock outputs no round can make real, which
// never apply in it. Terragrunt's log says which units read mock outputs,
// and its dependency list which units each depends on; terrace orders
// nothing. A unit waits where:
//   - it read mock outputs of a unit of the run that isn't mocked or left
//     out (4.3.5);
//   - a unit it depends on, planned in the round, changes an output and
//     applies in it, whichever outputs the unit reads (4.3.6, 4.3.7);
//   - a unit it depends on waits (4.3.8).
//
// A unit mocked, as mockedOf says, never waits; a unit depending on it
// doesn't wait for it, as it never applies. mayApply says whether a unit
// is one of the run's that Terragrunt left out of none of its rounds
// before this one, whose results say what it left out of this one.
func waitsOf(units []terragrunt.Unit, planned map[unit.Path]plan.Unit, results map[unit.Path]terragrunt.Result, mayApply func(unit.Path) bool) (map[unit.Path]seam.Wait, map[unit.Path]seam.Mocks) {
	waits, mocked := map[unit.Path]seam.Wait{}, mockedOf(units, planned, results, mayApply)
	for _, u := range units {
		_, isPlanned := planned[u.Path]
		if _, isMocked := mocked[u.Path]; !isPlanned || isMocked {
			continue
		}
		if from := slices.Clone(results[u.Path].MockFrom); len(from) > 0 {
			waits[u.Path] = seam.Wait{Reason: seam.WaitReasonMockOutputs, From: from}
		}
	}
	changesOutputs := func(d unit.Path) bool {
		_, isMocked := mocked[d]
		return len(planned[d].Outputs) > 0 && !isMocked
	}
	waiting := waitingSet(units, planned, mocked, waits, changesOutputs)
	for _, u := range units {
		if _, ok := waits[u.Path]; ok || !waiting[u.Path] {
			continue
		}
		deps := plannedDeps(u, planned)
		if from := filter(deps, func(d unit.Path) bool { return !waiting[d] && changesOutputs(d) }); len(from) > 0 {
			waits[u.Path] = seam.Wait{Reason: seam.WaitReasonOutputChange, From: from}
			continue
		}
		waits[u.Path] = seam.Wait{Reason: seam.WaitReasonDependency, From: filter(deps, func(d unit.Path) bool { return waiting[d] })}
	}
	return waits, mocked
}

// mockedOf are the planned units whose plans read mock outputs no round of
// the run can make real, so never apply in it: those of a unit the run
// doesn't take or a folder outside the root, those of a unit of the run
// Terragrunt left out of this round or one before, by its exclude block or
// its errors block, and those of a unit of the run that's mocked itself,
// each named, until no more join.
func mockedOf(units []terragrunt.Unit, planned map[unit.Path]plan.Unit, results map[unit.Path]terragrunt.Result, mayApply func(unit.Path) bool) map[unit.Path]seam.Mocks {
	mocked := map[unit.Path]seam.Mocks{}
	never := func(p unit.Path) bool {
		_, isMocked := mocked[p]
		leftOut := results[p].Status == terragrunt.StatusExcluded || results[p].Status == terragrunt.StatusErrorIgnored
		return !mayApply(p) || leftOut || isMocked
	}
	for joined := true; joined; {
		joined = false
		for _, u := range units {
			_, isPlanned := planned[u.Path]
			if _, isMocked := mocked[u.Path]; !isPlanned || isMocked {
				continue
			}
			res := results[u.Path]
			if from := filter(res.MockFrom, never); len(from) > 0 || len(res.MockOutside) > 0 {
				mocked[u.Path], joined = seam.Mocks{Units: from, Folders: slices.Clone(res.MockOutside)}, true
			}
		}
	}
	return mocked
}

// waitingSet are the planned units that wait: those whose mock reads make
// them, then each unit a dependency of which waits or changes an output,
// until no more join.
func waitingSet(units []terragrunt.Unit, planned map[unit.Path]plan.Unit, mocked map[unit.Path]seam.Mocks, waits map[unit.Path]seam.Wait, changesOutputs func(unit.Path) bool) map[unit.Path]bool {
	waiting := map[unit.Path]bool{}
	for u := range waits {
		waiting[u] = true
	}
	for joined := true; joined; {
		joined = false
		for _, u := range units {
			_, isMocked := mocked[u.Path]
			if _, ok := planned[u.Path]; !ok || isMocked || waiting[u.Path] {
				continue
			}
			if slices.ContainsFunc(plannedDeps(u, planned), func(d unit.Path) bool { return waiting[d] || changesOutputs(d) }) {
				waiting[u.Path], joined = true, true
			}
		}
	}
	return waiting
}

// plannedDeps are the units u depends on that the round planned.
func plannedDeps(u terragrunt.Unit, planned map[unit.Path]plan.Unit) []unit.Path {
	return filter(u.Dependencies, func(d unit.Path) bool { _, ok := planned[d]; return ok })
}

func filter(paths []unit.Path, keep func(unit.Path) bool) []unit.Path {
	var out []unit.Path
	for _, p := range paths {
		if keep(p) {
			out = append(out, p)
		}
	}
	return out
}

// layers is how many layers of dependency the waiting units make among
// themselves: the longest chain of them, each depending on the one before.
// The run's rounds are one more than that past the round (4.5.7).
func layers(units []terragrunt.Unit, waits map[unit.Path]seam.Wait) int {
	deps := map[unit.Path][]unit.Path{}
	for _, u := range units {
		if _, ok := waits[u.Path]; ok {
			deps[u.Path] = filter(u.Dependencies, func(d unit.Path) bool { _, ok := waits[d]; return ok })
		}
	}
	depth := map[unit.Path]int{}
	var walk func(u unit.Path, seen []unit.Path) int
	walk = func(u unit.Path, seen []unit.Path) int {
		if d, ok := depth[u]; ok {
			return d
		}
		d := 1
		for _, dep := range deps[u] {
			if !slices.Contains(seen, dep) {
				d = max(d, 1+walk(dep, append(seen, u)))
			}
		}
		depth[u] = d
		return d
	}
	most := 0
	for u := range deps {
		most = max(most, walk(u, nil))
	}
	return most
}
