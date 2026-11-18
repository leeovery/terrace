package plan

import (
	"slices"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// flagsOf are the flags a unit's changes raise (7.3.2 to 7.3.4), most
// serious first.
func flagsOf(u unit.Path, resources []resource, holding DataHolding) []seam.Flag {
	var flags []seam.Flag
	for _, r := range resources {
		flags = append(flags, r.flags(u, holding)...)
	}
	sortFlags(flags)
	return flags
}

func (r resource) flags(u unit.Path, holding DataHolding) []seam.Flag {
	c := r.change
	at := seam.Flag{Unit: u, Address: c.Address}
	var flags []seam.Flag
	if f, ok := r.changeFlag(at, holding); ok {
		flags = append(flags, f)
	}
	if c.From != "" {
		f := at
		f.Level, f.Kind, f.From = seam.FlagLevelNote, seam.FlagKindMove, c.From
		flags = append(flags, f)
	}
	if r.drifted {
		f := at
		f.Level, f.Kind = seam.FlagLevelAmber, seam.FlagKindDrift
		flags = append(flags, f)
	}
	return flags
}

// changeFlag is the flag the change's kind raises, if any: red for an
// import the apply deletes or for deleting a resource that holds data, amber
// for deleting any other, and a note for a clean import or a removal from
// state.
func (r resource) changeFlag(at seam.Flag, holding DataHolding) (seam.Flag, bool) {
	c := r.change
	f := at
	switch {
	case r.importing && c.Kind.Deletes():
		f.Level, f.Kind, f.Then = seam.FlagLevelRed, seam.FlagKindImport, c.Kind
		f.ForcedBy, f.HoldsData = c.ForcedBy(), holding.Holds(r.typ)
	case c.Kind.Deletes():
		f.HoldsData = holding.Holds(r.typ)
		f.Level, f.Kind, f.ForcedBy = seam.FlagLevelAmber, deleteFlagKind(c.Kind), c.ForcedBy()
		if f.HoldsData {
			f.Level = seam.FlagLevelRed
		}
	case r.importing:
		f.Level, f.Kind = seam.FlagLevelNote, seam.FlagKindImport
	case c.Kind == seam.ChangeKindForget:
		f.Level, f.Kind = seam.FlagLevelNote, seam.FlagKindForget
	default:
		return seam.Flag{}, false
	}
	return f, true
}

// deleteFlagKind is the flag kind of a change of kind k that deletes.
func deleteFlagKind(k seam.ChangeKind) seam.FlagKind {
	if k == seam.ChangeKindReplace {
		return seam.FlagKindReplace
	}
	return seam.FlagKindDestroy
}

// sortFlags orders flags by level, most serious first, keeping the order of
// each level's flags (7.2.1).
func sortFlags(flags []seam.Flag) {
	levels := seam.FlagLevels()
	slices.SortStableFunc(flags, func(a, b seam.Flag) int {
		return slices.Index(levels, a.Level) - slices.Index(levels, b.Level)
	})
}

// foldDestroys folds a destroy run's amber destroys into one flag, where the
// first of them stood, counting them (7.3.6). A lone one stays as it is.
func foldDestroys(v config.Verb, flags []seam.Flag) []seam.Flag {
	if v != config.VerbDestroy {
		return flags
	}
	amber := func(f seam.Flag) bool {
		return f.Level == seam.FlagLevelAmber && f.Kind == seam.FlagKindDestroy
	}
	n := 0
	for _, f := range flags {
		if amber(f) {
			n++
		}
	}
	if n < 2 {
		return flags
	}
	folded := make([]seam.Flag, 0, len(flags)-n+1)
	placed := false
	for _, f := range flags {
		switch {
		case !amber(f):
			folded = append(folded, f)
		case !placed:
			folded = append(folded, seam.Flag{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDestroy, Count: n})
			placed = true
		}
	}
	return folded
}
