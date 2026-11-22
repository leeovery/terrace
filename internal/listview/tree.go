package listview

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// Ls is terrace ls (design/terminal-ui.md, "Per command"): the folder
// tree under a path, every folder open, under its headings.
type Ls struct {
	// Repo is the repo's root as people read it, ~/infra, and Path the
	// path listed as it was given, empty for the current folder.
	Repo, Path string
	Tree       Tree
}

// Rows are the list laid out at a terminal width columns wide.
func (l Ls) Rows(width int) []ink.Row {
	p := flow.NewPage(width)
	left := []ink.Span{ink.S("ls", ink.Bold)}
	if l.Path != "" && l.Path != "." {
		left = append(left, ink.S(" "+ink.CutPath(ink.Verbatim(l.Path), p.TitleRoom()-len("ls ")), ink.Plain))
	}
	n := flow.Plural(len(l.Tree.Units), "unit", "units")
	header(p, left, faint(ink.Verbatim(l.Repo)+" · "+n), faint(n))
	p.Write(l.Tree.Rows(p.Width()))
	return p.Rows()
}

// Tree is the folder tree under a folder, as ls lists it and search draws
// it: each folder's children in the order their units come, a chain of
// folders that each hold one folder and no unit as one row. The rows at
// its top are named as targets, from the folder; those below, by their
// chain. Its top is the folder the units are named from (unit.Names): a
// unit that is that folder is its top row, named by its own folder's
// name, the root's by RootName, the units under it below it.
type Tree struct {
	From unit.Path
	// RootName is the repo's name, as its identity gives it.
	RootName string
	Units    []lists.Unit
	When     When
}

// node is a row of the tree: a folder, or a unit, and the units at or
// under it.
type node struct {
	depth int
	// lasts are whether each of the node's folders above it, from the
	// tree's second level, and the node itself, are the last of their
	// siblings: they choose its guides.
	lasts []bool
	chain []string
	unit  *lists.Unit
	under []lists.Unit
}

// index is a tree's units, looked up from one walk of each unit's
// folders: each unit by its path, and each folder's units at or under it,
// by their place among the units.
type index struct {
	byPath map[unit.Path]*lists.Unit
	under  map[unit.Path][]int
}

func (t Tree) index() index {
	ix := index{byPath: make(map[unit.Path]*lists.Unit, len(t.Units)), under: map[unit.Path][]int{}}
	for i := range t.Units {
		p := t.Units[i].Path
		ix.byPath[p] = &t.Units[i]
		for f, ok := p, true; ok; f, ok = f.Parent() {
			ix.under[f] = append(ix.under[f], i)
		}
	}
	return ix
}

// units are the tree's units at places.
func (t Tree) units(places []int) []lists.Unit {
	out := make([]lists.Unit, len(places))
	for i, at := range places {
		out[i] = t.Units[at]
	}
	return out
}

// nodes are the tree's rows, top to bottom.
func (t Tree) nodes() []node {
	ix := t.index()
	paths := make([]unit.Path, len(t.Units))
	for i, u := range t.Units {
		paths[i] = u.Path
	}
	from := unit.Names(t.RootName, t.From, paths).From
	var out []node
	var walk func(folder unit.Path, depth int, lasts []bool)
	walk = func(folder unit.Path, depth int, lasts []bool) {
		places := ix.under[folder]
		inside := make([]unit.Path, len(places))
		for i, at := range places {
			inside[i] = t.Units[at].Path
		}
		rows := unit.Rows(inside, folder)
		slices.SortStableFunc(rows, func(a, b unit.Row) int { return cmp.Compare(ix.under[a.Path][0], ix.under[b.Path][0]) })
		for i, r := range rows {
			n := node{depth: depth, chain: r.Chain, unit: ix.byPath[r.Path], under: t.units(ix.under[r.Path])}
			if depth > 0 {
				n.lasts = append(append([]bool{}, lasts...), i == len(rows)-1)
			}
			out = append(out, n)
			walk(r.Path, depth+1, n.lasts)
		}
	}
	if top, ok := ix.byPath[from]; ok {
		out = append(out, node{chain: []string{t.nameOf(from)}, unit: top, under: t.units(ix.under[from])})
		walk(from, 1, nil)
		return out
	}
	walk(from, 0, nil)
	return out
}

// nameOf is a unit's name at the top of the tree: its own folder's, the
// root's the repo's.
func (t Tree) nameOf(p unit.Path) string {
	if p.IsRoot() && t.RootName != "" {
		return t.RootName
	}
	return p.Base()
}

// x is the column the node's name starts at.
func (n node) x() int { return 3 + 3*n.depth }

// guide is the node's guides, from column 3: a stem for each folder above
// it that has siblings below, then its own branch.
func (n node) guide() string {
	var b strings.Builder
	for i, last := range n.lasts {
		switch {
		case i == len(n.lasts)-1 && last:
			b.WriteString("└─")
		case i == len(n.lasts)-1:
			b.WriteString("├─")
		case last:
			b.WriteString("   ")
		default:
			b.WriteString("│  ")
		}
	}
	return b.String()
}

// stems are the node's guides on a line of its own under it: a stem for
// itself and each folder above it that has siblings below.
func (n node) stems() string {
	var b strings.Builder
	for _, last := range n.lasts {
		if last {
			b.WriteString("   ")
		} else {
			b.WriteString("│  ")
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// label is the node's name: a top row's as a target, bold; a folder's
// chain, its first folder in the normal ink and the rest faint after
// " · "; a unit's own folder.
func (n node) label() []ink.Span {
	switch {
	case n.depth == 0 && n.unit == nil:
		return []ink.Span{ink.S(ink.Verbatim(strings.Join(n.chain, "/")), ink.Bold)}
	case n.unit != nil:
		return []ink.Span{ink.S(ink.Verbatim(n.chain[len(n.chain)-1]), ink.Plain)}
	}
	out := []ink.Span{ink.S(ink.Verbatim(n.chain[0]), ink.Plain)}
	for _, name := range n.chain[1:] {
		out = append(out, ink.S(" · "+ink.Verbatim(name), ink.Faint))
	}
	return out
}

func (n node) labelEnd() int { return n.x() + ink.SpansWidth(n.label()) }

// cut is the node's name in room cells: a top row's target cut from its
// start, keeping its last folders; a unit's, or a chain, from its end.
func (n node) cut(room int) []ink.Span {
	label := n.label()
	if ink.SpansWidth(label) <= room || len(label) > 1 {
		return ink.CutSpans(label, room)
	}
	if n.depth == 0 && n.unit == nil {
		return []ink.Span{ink.S(ink.CutPath(label[0].Text, room), label[0].Pen)}
	}
	return []ink.Span{ink.S(ink.Cut(label[0].Text, room), label[0].Pen)}
}

// treeForm is the shape the tree takes at a width, as search's does: the
// flags alone; the last apply too; the tier and who last applied too.
type treeForm int

const (
	treeNarrow treeForm = iota
	treeMedium
	treeFull
)

// The least widths the tree takes its full and its medium form at.
const (
	treeWide   = 100
	treeMiddle = 70
)

// formAt is the tree's form at a page width columns wide.
func formAt(width int) treeForm {
	switch {
	case width >= treeWide:
		return treeFull
	case width >= treeMiddle:
		return treeMedium
	}
	return treeNarrow
}

// The least columns the tree's parts start at in each form, as the frames
// set them, pushed right where the names reach past them; and the widths
// of the last-apply and drift columns.
const (
	wideTier    = 50
	mediumApply = 30
	narrowFlags = 26
	applyColumn = 9
	driftColumn = 9
	mediumFlags = 10
	partGap     = 2
	tierGap     = 4
	// flagsRoom and rollupRoom are the room a unit's flags, and a folder's
	// rollup, keep before the page's end, which names push the columns no
	// further than: a drift, then a run that holds it with its counts,
	// "? k7f2 ~1"; and a count, a drift and a run, "8 units · ▲1 · ? k7f2",
	// 21 cells.
	flagsRoom  = driftColumn + 9
	rollupRoom = 21
)

// treeColumns are where a tree's parts start, -1 where its form leaves
// one out: a unit's tier, last apply, the run that applied it and its
// flags, and a folder's rollup.
type treeColumns struct {
	tier, apply, by, flags, rollup int
	// counted is whether a top row's rollup counts its units.
	counted bool
}

// columns are form f's columns for nodes before end: each part past the
// names that reach it, as far as the room the parts after it keep. A name
// past that pushes nothing: its row's parts go under it.
func columns(nodes []node, f treeForm, end int) treeColumns {
	tierW := len("tier")
	for _, n := range nodes {
		if tier, ok := tierOf(n.under); ok {
			tierW = max(tierW, ink.Width(tier))
		}
	}
	reach := func(most int, of func(node) bool) int {
		far := 0
		for _, n := range nodes {
			if e := n.labelEnd() + partGap; of(n) && e <= most {
				far = max(far, e)
			}
		}
		return far
	}
	units := func(n node) bool { return n.unit != nil || n.depth == 0 }
	folders := func(n node) bool { return n.unit == nil }
	either := func(node) bool { return true }
	c := treeColumns{tier: -1, apply: -1, by: -1, counted: f != treeNarrow}
	switch f {
	case treeFull:
		c.tier = max(wideTier, reach(end-tierW-tierGap-2*applyColumn-flagsRoom, units))
		c.apply = c.tier + tierW + tierGap
		c.by = c.apply + applyColumn
		c.flags = c.by + applyColumn
		c.rollup = max(c.apply, reach(end-rollupRoom, folders))
	case treeMedium:
		c.apply = max(mediumApply, reach(end-mediumFlags-flagsRoom, either))
		c.flags = c.apply + mediumFlags
		c.rollup = c.apply
	case treeNarrow:
		c.flags = max(narrowFlags, reach(end-flagsRoom, units))
		c.rollup = max(narrowFlags, reach(end-rollupRoom, folders))
	}
	return c
}

// extent is the column after the last of parts.
func extent(parts []part) int {
	last := parts[len(parts)-1]
	return last.x + ink.SpansWidth(last.spans)
}

// Rows are the tree's headings and rows, a row width columns wide each,
// in the form width takes.
func (t Tree) Rows(width int) []ink.Row {
	nodes := t.nodes()
	end := width - 1
	c := columns(nodes, formAt(width), end)
	var head ink.Row
	head.Put(3, "target", ink.Faint)
	if c.tier >= 0 {
		head.Put(c.tier, "tier", ink.Faint)
	}
	if c.apply >= 0 {
		head.Put(c.apply, "applied", ink.Faint)
	}
	rows := []ink.Row{head}
	for _, n := range nodes {
		rows = append(rows, t.row(n, c, end)...)
	}
	return rows
}

// parts are n's parts at c's columns: a top row's or a unit's tier, then a
// unit's last apply and flags, or a folder's rollup.
func (t Tree) parts(n node, c treeColumns) []part {
	var parts []part
	if n.depth == 0 || n.unit != nil {
		if tier, ok := tierOf(n.under); ok && c.tier >= 0 {
			parts = append(parts, part{c.tier, faint(tier)})
		}
	}
	if n.unit != nil {
		return append(parts, t.unitParts(*n.unit, c)...)
	}
	if roll := rollup(n, c); len(roll) > 0 {
		parts = append(parts, part{c.rollup, roll})
	}
	return parts
}

// row is n's row, its parts at c's columns, ending before end. Where they
// don't fit, or its name doesn't before them, its name takes the line, cut
// only where the line is too short for it, and its parts the line under
// it, from its name's column.
func (t Tree) row(n node, c treeColumns, end int) []ink.Row {
	parts := t.parts(n, c)
	var row ink.Row
	if g := n.guide(); g != "" {
		row.Put(3, g, ink.Faint)
	}
	if len(parts) == 0 {
		row.Run(n.x(), n.cut(end-n.x())...)
		return []ink.Row{row}
	}
	if extent(parts) <= end && n.labelEnd()+partGap <= parts[0].x {
		row.Run(n.x(), n.label()...)
		setParts(&row, parts, end)
		return []ink.Row{row}
	}
	row.Run(n.x(), n.cut(end-n.x())...)
	var under ink.Row
	if s := n.stems(); s != "" {
		under.Put(3, s, ink.Faint)
	}
	x := n.x()
	for i := range parts {
		parts[i].x = x
		x += ink.SpansWidth(parts[i].spans) + partGap
	}
	setParts(&under, parts, end)
	return []ink.Row{row, under}
}

// setParts sets parts on row, each cut short of the next, the last short
// of end.
func setParts(row *ink.Row, parts []part, end int) {
	for i, pt := range parts {
		limit := end
		if i+1 < len(parts) {
			limit = parts[i+1].x - 1
		}
		row.Run(pt.x, ink.CutSpans(pt.spans, limit-pt.x)...)
	}
}

// part is spans set from column x.
type part struct {
	x     int
	spans []ink.Span
}

// tierOf is the tier units share, false where they take more than one.
func tierOf(units []lists.Unit) (string, bool) {
	if len(units) == 0 {
		return "", false
	}
	for _, u := range units[1:] {
		if u.Tier != units[0].Tier {
			return "", false
		}
	}
	return ink.Verbatim(string(units[0].Tier)), true
}

// rollup is a folder's: how many units it holds, how many have drifted,
// and the runs that hold them, each by its mark and code: at the top of the
// tree, every run that holds any; below it, the runs that hold all of
// them. Below 70 columns a top row leaves out its count.
func rollup(n node, c treeColumns) []ink.Span {
	var groups [][]ink.Span
	if n.depth > 0 || c.counted {
		groups = append(groups, faint(flow.Plural(len(n.under), "unit", "units")))
	}
	drifted := 0
	for _, u := range n.under {
		if u.Drift != nil {
			drifted++
		}
	}
	if drifted > 0 {
		groups = append(groups, []ink.Span{ink.S("▲"+strconv.Itoa(drifted), ink.YellowPen)})
	}
	for _, h := range n.holding() {
		m, _ := flow.RunMark(h.State)
		groups = append(groups, []ink.Span{ink.S(m.Text+" ", m.Pen), ink.S(string(h.Run), ink.Plain)})
	}
	var out []ink.Span
	for i, g := range groups {
		if i > 0 {
			out = append(out, ink.S(" · ", ink.Faint))
		}
		out = append(out, g...)
	}
	return out
}

// heldBy are the readable runs that hold any of units, in the order
// they're first met, and how many of units each holds.
func heldBy(units []lists.Unit) ([]runs.Holding, map[seam.Code]int) {
	var out []runs.Holding
	held := map[seam.Code]int{}
	for _, u := range units {
		for _, h := range u.Holding {
			if h.Unreadable != nil {
				continue
			}
			if held[h.Run] == 0 {
				out = append(out, h)
			}
			held[h.Run]++
		}
	}
	return out, held
}

// holdingAll are the readable runs that hold every one of units.
func holdingAll(units []lists.Unit) []runs.Holding {
	any, held := heldBy(units)
	return slices.DeleteFunc(any, func(h runs.Holding) bool { return held[h.Run] < len(units) })
}

// holding are the runs a folder's rollup names: at the top of the tree,
// every run that holds any of its units; below it, those that hold all.
func (n node) holding() []runs.Holding {
	if n.depth > 0 {
		return holdingAll(n.under)
	}
	any, _ := heldBy(n.under)
	return any
}

// unitParts are a unit's parts: its last apply and the run that made it,
// or in its place, a run of it under way; then its flags, from past the
// run under way where it reaches their column, the other runs that hold
// it among them.
func (t Tree) unitParts(u lists.Unit, c treeColumns) []part {
	live, rest := splitHolding(u.Holding)
	var parts []part
	flags := c.flags
	switch {
	case len(live) > 0:
		at := c.apply
		if at < 0 {
			at = c.flags
		}
		h := live[0]
		parts = append(parts, part{at, []ink.Span{ink.S("⠋ ", ink.AccentPen), ink.S(string(h.State)+" in "+string(h.Run), ink.Plain)}})
		rest = append(live[1:], rest...)
		flags = max(flags, extent(parts)+partGap)
	case c.apply >= 0:
		parts = append(parts, t.applied(u, c)...)
	}
	return append(parts, flagParts(u, rest, flags)...)
}

// flagParts are a unit's flags from column x: its drift, in a column of
// its own, then the runs that hold it and its exclusion; an exclusion with
// nothing before or after it takes the drift's column.
func flagParts(u lists.Unit, holding []runs.Holding, x int) []part {
	var after [][]ink.Span
	for _, h := range holding {
		after = append(after, holdingSpans(h))
	}
	var parts []part
	switch {
	case u.Drift != nil:
		parts = append(parts, part{x, []ink.Span{ink.S("▲ drift", ink.YellowPen)}})
	case u.Excluded != nil && len(after) == 0:
		return []part{{x, excluded()}}
	}
	if u.Excluded != nil {
		after = append(after, excluded())
	}
	var spans []ink.Span
	for i, a := range after {
		if i > 0 {
			spans = append(spans, ink.S("  ", ink.Plain))
		}
		spans = append(spans, a...)
	}
	if len(spans) > 0 {
		parts = append(parts, part{x + driftColumn, spans})
	}
	return parts
}

func excluded() []ink.Span { return []ink.Span{ink.S("◌ excluded", ink.Faint)} }

// applied are a unit's last apply, as an age, and the run that applied
// it, where the form shows it; never where none did.
func (t Tree) applied(u lists.Unit, c treeColumns) []part {
	a := u.LastApply
	if a == nil {
		return []part{{c.apply, faint("never")}}
	}
	parts := []part{{c.apply, faint(t.When.age(a.At))}}
	if c.by >= 0 && a.Run != "" {
		parts = append(parts, part{c.by, faint(string(a.Run))})
	}
	return parts
}

// splitHolding parts the runs that hold a unit into those under way, which
// take its last apply's place, and the rest.
func splitHolding(hs []runs.Holding) (live, rest []runs.Holding) {
	under := []seam.State{seam.StatePlanning, seam.StateApplying, seam.StateDestroying, seam.StateCancelling}
	for _, h := range hs {
		if slices.Contains(under, h.State) {
			live = append(live, h)
			continue
		}
		rest = append(rest, h)
	}
	return live, rest
}

// holdingSpans are a run that holds a unit, by its mark and code, then the
// unit's counts in its plan; or that its record can't be read.
func holdingSpans(h runs.Holding) []ink.Span {
	if h.Unreadable != nil {
		return []ink.Span{ink.S("· ", ink.Faint), ink.S(string(h.Run), ink.Plain), ink.S(" unreadable", ink.Faint)}
	}
	m, _ := flow.RunMark(h.State)
	if m.Pen == ink.YellowBold {
		// The frames bold a waiting run's mark in a rollup, never in a unit's row.
		m.Pen = ink.YellowPen
	}
	out := []ink.Span{ink.S(m.Text+" ", m.Pen), ink.S(string(h.Run), ink.Plain)}
	if h.Totals != nil && !h.Totals.IsZero() {
		out = append(append(out, ink.S(" ", ink.Plain)), flow.CountSpans(*h.Totals)...)
	}
	return out
}
