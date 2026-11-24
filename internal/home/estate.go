package home

import (
	"cmp"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/unit"
)

// The levels of the columns: the accounts, an account's folders, and a
// folder's units.
const (
	levelAccounts = iota
	levelFolders
	levelUnits
	levels
)

// place is a row of a column: an account, a folder or a unit, as the
// folders it shows as one row, the folder it opens, and the places in the
// world's units of those at or under it, in their order.
type place struct {
	chain []string
	path  unit.Path
	units []int
}

// estate is the world's units as the columns lay them out: the accounts,
// each account's folders, and each folder's units.
type estate struct {
	world    World
	accounts []place
	folders  map[unit.Path][]place
	units    map[unit.Path][]place
	// names are each unit's name as its account names it, by its place.
	names map[unit.Path]string
	// longest is the longest list in the whole tree, which the columns
	// take, so what's under them stays put as the cursor moves.
	longest int
}

// estateOf lays w's units out in columns.
func estateOf(w World) *estate {
	e := &estate{world: w, folders: map[unit.Path][]place{}, units: map[unit.Path][]place{}, names: map[unit.Path]string{}}
	e.accounts = e.rows(unit.Root(), allOf(w))
	if w.Accounts != nil {
		e.accounts = e.guarded()
	}
	e.longest = len(e.accounts)
	for _, a := range e.accounts {
		folders := e.rows(a.path, a.units)
		e.folders[a.path] = folders
		e.longest = max(e.longest, len(folders))
		e.name(a)
		for _, f := range folders {
			units := e.unitsOf(f)
			e.units[f.path] = units
			e.longest = max(e.longest, len(units))
		}
	}
	return e
}

func allOf(w World) []int {
	out := make([]int, len(w.Units))
	for i := range out {
		out[i] = i
	}
	return out
}

// guarded are the accounts the guard names, each its folder and the
// folders it leads through as one row, then the root's top rows of the
// units no account holds.
func (e *estate) guarded() []place {
	var out []place
	held := map[int]bool{}
	for _, a := range e.world.Accounts {
		under := e.under(a, allOf(e.world))
		if len(under) == 0 {
			continue
		}
		for _, i := range under {
			held[i] = true
		}
		out = append(out, e.chained(a, under))
	}
	var rest []int
	for i := range e.world.Units {
		if !held[i] {
			rest = append(rest, i)
		}
	}
	return append(out, e.rows(unit.Root(), rest)...)
}

// chained is the account at a, holding units, as one row with the folders
// it leads through while each holds one folder and no unit.
func (e *estate) chained(a unit.Path, units []int) place {
	p := place{chain: []string{a.Base()}, path: a, units: units}
	for {
		rows := unit.Rows(e.paths(units), p.path)
		if len(rows) != 1 || rows[0].Unit || slices.Contains(e.paths(units), p.path) {
			return p
		}
		p.chain = append(p.chain, rows[0].Chain...)
		p.path = rows[0].Path
	}
}

// rows are folder's rows among units: each child that is a unit or holds
// one, with the folders it leads through, in the order their units come.
func (e *estate) rows(folder unit.Path, units []int) []place {
	rows := unit.Rows(e.paths(units), folder)
	out := make([]place, len(rows))
	for i, r := range rows {
		out[i] = place{chain: r.Chain, path: r.Path, units: e.under(r.Path, units)}
	}
	slices.SortStableFunc(out, func(a, b place) int { return cmp.Compare(a.units[0], b.units[0]) })
	return out
}

// unitsOf are folder f's units, each named by its path below f; a unit at
// f by its own folder's name.
func (e *estate) unitsOf(f place) []place {
	out := make([]place, len(f.units))
	for i, at := range f.units {
		p := e.world.Units[at].Path
		names := p.Names()[len(f.path.Names()):]
		if len(names) == 0 {
			names = []string{p.Base()}
		}
		out[i] = place{chain: []string{strings.Join(names, "/")}, path: p, units: []int{at}}
	}
	return out
}

// name names each of account a's units as a run of a would: from a, the
// folders they all share at a depth left out.
func (e *estate) name(a place) {
	n := unit.Names(e.world.RootName, a.path, e.paths(a.units))
	for i, at := range a.units {
		e.names[e.world.Units[at].Path] = n.Names[i]
	}
}

// nameOf is p's name as its account names it, its path where no account's
// unit it is.
func (e *estate) nameOf(p unit.Path) string {
	if n, ok := e.names[p]; ok {
		return n
	}
	return p.String()
}

// under are those of units at or under p.
func (e *estate) under(p unit.Path, units []int) []int {
	var out []int
	for _, i := range units {
		if e.world.Units[i].Path.Under(p) {
			out = append(out, i)
		}
	}
	return out
}

func (e *estate) paths(units []int) []unit.Path {
	out := make([]unit.Path, len(units))
	for i, at := range units {
		out[i] = e.world.Units[at].Path
	}
	return out
}

// list is the column at level under the places open above it, by their
// paths: the accounts; an account's folders; a folder's units.
func (e *estate) list(level int, open [levels]unit.Path) []place {
	switch level {
	case levelAccounts:
		return e.accounts
	case levelFolders:
		return e.folders[open[levelAccounts]]
	}
	return e.units[open[levelFolders]]
}
