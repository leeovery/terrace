package start

import (
	"cmp"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// startedEvent is the run's start as its record holds it: its units in run
// order, each named as views name it, and the region every unit shares
// (spec 2.7.1).
func startedEvent(w where, in Input, t tiers, units []terragrunt.Unit) seam.RunStarted {
	naming := unit.Names(w.identity.Name(), w.target, paths(units))
	started := seam.RunStarted{
		Verb:   in.Verb,
		Target: w.target,
		Flags:  in.Flags,
		By:     in.By,
		Tier:   t.policy.Tier,
		Levels: t.levels,
		Units:  make([]seam.Unit, len(units)),
		Region: strings.Join(naming.Header, "/"),
		Count:  len(units),
	}
	for i, u := range units {
		started.Units[i] = seam.Unit{Path: u.Path, Name: naming.Names[i]}
	}
	return started
}

// facts are the run's facts (spec 10.2.3): the tools it runs with (spec
// 4.1.8), the names of the variables its clean environment removes, never
// their values (spec 6.2.1), and the root.
func (s Starter) facts(w where, version terragrunt.Version, tools map[unit.Path]terragrunt.ToolVersion, t tiers) record.Facts {
	return record.Facts{
		Tools: toolsOf(version, tools),
		Unset: s.unset(t.policy.Profiles, t.offer.Profiles),
		Root:  w.repo.Root,
	}
}

// toolsOf are Terragrunt at version, then each tool the units run at each
// version, once, in order.
func toolsOf(version terragrunt.Version, tools map[unit.Path]terragrunt.ToolVersion) []record.Tool {
	var used []record.Tool
	for _, tv := range tools {
		if t := (record.Tool{Name: string(tv.Tool), Version: tv.Version.String()}); !slices.Contains(used, t) {
			used = append(used, t)
		}
	}
	slices.SortFunc(used, func(a, b record.Tool) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Version, b.Version))
	})
	return append([]record.Tool{{Name: string(terragrunt.ToolTerragrunt), Version: version.String()}}, used...)
}

// unset are the names of the variables the run's clean environments
// remove, under any profile a phase of the run or its offer runs with, and
// under none for a phase that names none.
func (s Starter) unset(profiles ...map[config.Phase]config.ProfileName) []string {
	names := terragrunt.CleanEnvironment(s.Environ, "").Removed
	for _, ps := range profiles {
		for _, p := range ps {
			names = append(names, terragrunt.CleanEnvironment(s.Environ, p).Removed...)
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}
