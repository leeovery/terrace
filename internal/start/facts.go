package start

import (
	"cmp"
	"slices"
	"strings"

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
// 4.1.8), the credentials each of its phases runs with and the names of
// the variables each one's clean environment removes, never their values
// (spec 6.1.3, 6.2.1), and the root.
func (s Starter) facts(w where, version terragrunt.Version, tools map[unit.Path]terragrunt.ToolVersion, phases []phase) record.Facts {
	facts := record.Facts{Tools: toolsOf(version, tools), Root: w.repo.Root}
	for _, p := range phases {
		facts.Phases = append(facts.Phases, record.PhaseFacts{
			Phase:   p.name,
			Profile: p.profile,
			Unset:   terragrunt.CleanEnvironment(s.Environ, p.profile).Removed,
		})
	}
	return facts
}

// toolsOf are Terragrunt at version, then each tool the units run at each
// version, once, by name and then by version.
func toolsOf(version terragrunt.Version, tools map[unit.Path]terragrunt.ToolVersion) []record.Tool {
	var used []terragrunt.ToolVersion
	for _, tv := range tools {
		if !slices.ContainsFunc(used, func(u terragrunt.ToolVersion) bool { return sameTool(u, tv) }) {
			used = append(used, tv)
		}
	}
	slices.SortFunc(used, func(a, b terragrunt.ToolVersion) int {
		return cmp.Or(cmp.Compare(a.Tool, b.Tool), compareVersions(a.Version, b.Version))
	})
	out := []record.Tool{{Name: string(terragrunt.ToolTerragrunt), Version: version.String()}}
	for _, tv := range used {
		out = append(out, record.Tool{Name: string(tv.Tool), Version: tv.Version.String()})
	}
	return out
}

func sameTool(a, b terragrunt.ToolVersion) bool {
	return a.Tool == b.Tool && a.Version.String() == b.Version.String()
}

func compareVersions(a, b terragrunt.Version) int {
	switch {
	case a.Before(b):
		return -1
	case b.Before(a):
		return 1
	}
	return 0
}
