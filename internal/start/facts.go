package start

import (
	"cmp"
	"errors"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// startedEvent is the run's start as its record holds it: its units in run
// order, each named as views name it, the region every unit shares (spec
// 2.7.1), and why a plan's offer can't be taken, where it can't.
func startedEvent(w where, in Input, t tiers, units []terragrunt.Unit) seam.RunStarted {
	naming := unit.Names(w.identity.Name(), w.target, paths(units))
	started := seam.RunStarted{
		Verb:         in.Verb,
		Target:       w.target,
		Flags:        in.Flags,
		By:           in.By,
		Tier:         t.policy.Tier,
		Levels:       t.levels,
		Units:        make([]seam.Unit, len(units)),
		Region:       strings.Join(naming.Header, "/"),
		Count:        len(units),
		OfferRefused: offerRefusedOf(t.offerRefused),
	}
	for i, u := range units {
		started.Units[i] = seam.Unit{Path: u.Path, Name: naming.Names[i]}
	}
	return started
}

// offerRefusedOf is the record's form of err, the refusal an apply of a
// plan's units meets, nil for none: its kind, and the tiers and units it
// names, each once, in the order it names them.
func offerRefusedOf(err error) *seam.OfferRefused {
	if err == nil {
		return nil
	}
	kind, _ := errkind.Of(err)
	refused := &seam.OfferRefused{Kind: kind}
	if never, ok := errors.AsType[*config.NeverError](err); ok {
		for _, tu := range never.Tiers {
			refused.Tiers = append(refused.Tiers, tu.Tier)
			refused.Units = appendNew(refused.Units, tu.Units...)
		}
	}
	if accountless, ok := errors.AsType[*config.NoAccountError](err); ok {
		refused.Units = appendNew(refused.Units, accountless.Units...)
	}
	if profiles, ok := errors.AsType[*config.ProfilesError](err); ok {
		for _, c := range profiles.Conflicts {
			for _, n := range c.Needs {
				refused.Units = appendNew(refused.Units, n.Units...)
			}
		}
		for _, a := range profiles.Accountless {
			refused.Units = appendNew(refused.Units, a.Unit)
		}
	}
	return refused
}

// appendNew is units with each of more it doesn't hold yet added, in order.
func appendNew(units []unit.Path, more ...unit.Path) []unit.Path {
	for _, u := range more {
		if !slices.Contains(units, u) {
			units = append(units, u)
		}
	}
	return units
}

// facts are the run's facts (spec 10.2.3): the tools it runs with (spec
// 4.1.8), the credentials each of its phases runs with, and where they're
// the environment's, whether the login check found it held none, and the
// names of the variables each one's clean environment removes, never their
// values (spec 6.1.3, 6.2.1), and the root.
func (s Starter) facts(w where, version terragrunt.Version, tools map[unit.Path]terragrunt.ToolVersion, phases []phase, l loginCheck) record.Facts {
	facts := record.Facts{Tools: toolsOf(version, tools), Root: w.repo.Root}
	for _, p := range phases {
		facts.Phases = append(facts.Phases, record.PhaseFacts{
			Phase:            p.name,
			Profile:          p.profile,
			EnvironmentEmpty: p.profile == "" && l.environmentEmpty,
			Unset:            terragrunt.CleanEnvironment(s.Environ, p.profile).Removed,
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
