package unit

import (
	"slices"
	"strings"
)

// Shared is the deepest folder at or above every path: the folder the
// paths share. Of no paths it's the root.
func Shared(paths []Path) Path {
	if len(paths) == 0 {
		return Root()
	}
	common := paths[0].Names()
	for _, p := range paths[1:] {
		names := p.Names()
		n := 0
		for n < len(common) && n < len(names) && common[n] == names[n] {
			n++
		}
		common = common[:n]
	}
	return fromNames(common)
}

// Naming is how a run names its units in views (spec 2.7.1, 2.7.3).
type Naming struct {
	// From is the folder the names are read from: the run's target, or
	// the folder its units share where one is outside the target.
	From Path
	// AboveRoot reports whether the names are read from the folder above
	// the root, From, as where the root is a unit beside others: each name
	// then begins with the repo's name.
	AboveRoot bool
	// Header are the folders every unit sits in at the same depth below
	// From, taken out of each name and named once, in depth order.
	Header []string
	// Names are the units' names, in the order the units came.
	Names []string
}

// Names names units, each at or below target unless a dependency brings it
// in from outside, in a repo called rootName, its identity's name, which
// every clone and worktree shares, never the folder a checkout sits in: a
// unit's name is its path from the run's target, less any folder every
// unit shares at the same depth, which the header names once. A unit
// outside the target names every unit from the folder they share instead.
// A name keeps at least its unit's own folder: a unit that is the folder
// names are read from is named by its own folder's name, the root's by
// rootName, and beside units inside it, names are read from the folder
// above, so no two names are one.
func Names(rootName string, target Path, units []Path) Naming {
	n := Naming{From: target, Names: make([]string, len(units))}
	if slices.ContainsFunc(units, func(u Path) bool { _, ok := below(n.From, u); return !ok }) {
		n.From = Shared(units)
	}
	if len(units) > 1 && slices.Contains(units, n.From) {
		if parent, ok := n.From.Parent(); ok {
			n.From = parent
		} else {
			n.AboveRoot = true
		}
	}
	rels := make([][]string, len(units))
	for i, u := range units {
		rels[i], _ = below(n.From, u)
		if n.AboveRoot {
			rels[i] = append([]string{rootName}, rels[i]...)
		}
	}
	shared := sharedDepths(rels)
	for _, depth := range shared {
		n.Header = append(n.Header, rels[0][depth])
	}
	for i, rel := range rels {
		n.Names[i] = name(units[i], rel, shared, rootName)
	}
	return n
}

// sharedDepths are the depths at which every path holds one folder name,
// none of them the path's last, shallowest first.
func sharedDepths(rels [][]string) []int {
	if len(rels) == 0 {
		return nil
	}
	var shared []int
	for depth := 0; !slices.ContainsFunc(rels, func(rel []string) bool { return len(rel) <= depth+1 }); depth++ {
		if !slices.ContainsFunc(rels, func(rel []string) bool { return rel[depth] != rels[0][depth] }) {
			shared = append(shared, depth)
		}
	}
	return shared
}

// name is u's name from rel, its path below the naming folder, less the
// shared depths, in a repo called rootName.
func name(u Path, rel []string, shared []int, rootName string) string {
	if len(rel) == 0 {
		if u.IsRoot() {
			return rootName
		}
		return u.Base()
	}
	var kept []string
	for depth, folder := range rel {
		if !slices.Contains(shared, depth) {
			kept = append(kept, folder)
		}
	}
	return strings.Join(kept, "/")
}

// Row is one row of a folder's listing in the columns (spec 2.7.2).
type Row struct {
	// Chain are the folder names the row shows: one, or a chain of
	// folders each holding one folder and no unit, shown as one row.
	Chain []string
	// Path is the folder the row opens: the chain's last.
	Path Path
	// Unit reports whether Path is a unit.
	Unit bool
}

// Rows lists folder's children among units' paths, a row each, by name: a
// unit, or a folder of units, joined into one row with the folders it
// leads through while each holds one folder and no unit.
func Rows(units []Path, folder Path) []Row {
	t := treeOf(units, folder)
	var rows []Row
	for _, child := range t.children(folder) {
		row := Row{Chain: []string{child.Base()}, Path: child, Unit: t.isUnit[child]}
		for !row.Unit {
			next := t.children(row.Path)
			if len(next) != 1 || t.isUnit[next[0]] {
				break
			}
			row.Chain = append(row.Chain, next[0].Base())
			row.Path = next[0]
		}
		rows = append(rows, row)
	}
	return rows
}

// tree is the folders at and below a folder that are units or hold one,
// each folder's children found from one walk up from each unit.
type tree struct {
	isUnit map[Path]bool
	kids   map[Path][]Path
}

func treeOf(units []Path, folder Path) tree {
	t := tree{isUnit: map[Path]bool{}, kids: map[Path][]Path{}}
	seen := map[Path]bool{}
	for _, u := range units {
		t.isUnit[u] = true
		if !u.Under(folder) {
			continue
		}
		for p := u; p != folder && !seen[p]; {
			seen[p] = true
			parent, _ := p.Parent()
			t.kids[parent] = append(t.kids[parent], p)
			p = parent
		}
	}
	for _, k := range t.kids {
		slices.SortFunc(k, func(a, b Path) int { return strings.Compare(a.p, b.p) })
	}
	return t
}

// children are the folders directly inside folder that are units or hold
// one, by name.
func (t tree) children(folder Path) []Path { return t.kids[folder] }

// below are p's folder names below base, and false where p isn't at or
// below base.
func below(base, p Path) ([]string, bool) {
	b, names := base.Names(), p.Names()
	if len(names) < len(b) || !slices.Equal(names[:len(b)], b) {
		return nil, false
	}
	return names[len(b):], true
}

// fromNames is the path of folder names from the root.
func fromNames(names []string) Path {
	if len(names) == 0 {
		return Root()
	}
	return Path{p: strings.Join(names, "/")}
}
