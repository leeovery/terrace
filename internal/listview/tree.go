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

// Head is the list's header as it's known before its units are, laid out
// at a terminal width columns wide: the repo alone on its right (decision
// 85).
func (l Ls) Head(width int) []ink.Row {
	p := flow.NewPage(width)
	p.Header(l.title(p), faint(ink.Verbatim(l.Repo)))
	return p.Rows()
}

// Rows are the list laid out at a terminal width columns wide.
func (l Ls) Rows(width int) []ink.Row {
	p := flow.NewPage(width)
	n := flow.Plural(len(l.Tree.Units), "unit", "units")
	header(p, l.title(p), faint(ink.Verbatim(l.Repo)+" · "+n), faint(n))
	p.Write(l.Tree.Rows(p.Width()))
	return p.Rows()
}

// title is what the header says the list is, on p: ls, and the path where
// one was given.
func (l Ls) title(p *flow.Page) []ink.Span {
	left := []ink.Span{ink.S("ls", ink.Bold)}
	if l.Path != "" && l.Path != "." {
		left = append(left, ink.S(" "+ink.CutPath(ink.Verbatim(l.Path), p.TitleRoom()-len("ls ")), ink.Plain))
	}
	return left
}

// Tree is the folder tree under a folder, as ls lists it and search draws
// it: each folder's children in the order their units come, a chain of
// folders that each hold one folder and no unit as one row. The rows at
// its top are named as targets, from the folder; those below, by their
// chain. Its top is the folder the units are named from (unit.Names), the
// root where From is zero: a unit that is that folder is its top row,
// named by its own folder's name, the root's by RootName, the units under
// it below it.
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
	// top is whether the node is a folder at the top of the tree, or
	// directly under a unit that is: its rollup names every run that holds
	// any of its units.
	top bool
	// lasts are whether each of the node's folders above it, from the
	// tree's second level, and the node itself, are the last of their
	// siblings: they choose its guides.
	lasts []bool
	chain []string
	path  unit.Path
	unit  *lists.Unit
	under []lists.Unit
	// The rest are a search's (Search): a top row's units that match, and
	// whether it was searched; the letters of the chain that match, by
	// their place in it; and for a row that folds the rows that don't
	// match, how many it folds, and whether they're all folders, or all
	// units.
	hits     int
	searched bool
	marks    map[letter]bool
	folds    int
	folders  bool
	units    bool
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
func (t Tree) nodes() []node { return t.walked(nil) }

// walked are the tree's rows, top to bottom, trimmed to what m matches
// where it's set.
func (t Tree) walked(m *matcher) []node {
	w := walker{t: t, ix: t.index(), m: m}
	paths := make([]unit.Path, len(t.Units))
	for i, u := range t.Units {
		paths[i] = u.Path
	}
	from := t.From
	if from.IsZero() {
		from = unit.Root()
	}
	from = unit.Names(t.RootName, from, paths).From
	if top, ok := w.ix.byPath[from]; ok {
		n := node{chain: []string{t.nameOf(from)}, path: from, unit: top, under: t.units(w.ix.under[from])}
		if w.searched(&n, from) {
			w.walk(from, from, 1, nil, true)
		}
		return w.out
	}
	w.walk(from, unit.Path{}, 0, nil, true)
	return w.out
}

// walker lays a tree's rows out, top to bottom, trimmed to what m matches
// where it's set.
type walker struct {
	t   Tree
	ix  index
	m   *matcher
	out []node
}

// walk adds folder's rows, at depth, under the folders lasts says of, the
// tree's top row at top, the zero path while it's walking the top rows:
// those a search keeps, then a row folding the rest.
func (w *walker) walk(folder, top unit.Path, depth int, lasts []bool, isTop bool) {
	places := w.ix.under[folder]
	inside := make([]unit.Path, len(places))
	for i, at := range places {
		inside[i] = w.t.Units[at].Path
	}
	rows := unit.Rows(inside, folder)
	slices.SortStableFunc(rows, func(a, b unit.Row) int { return cmp.Compare(w.ix.under[a.Path][0], w.ix.under[b.Path][0]) })
	kept, fold := w.kept(rows, top)
	for i, r := range kept {
		n := node{depth: depth, chain: r.Chain, path: r.Path, unit: w.ix.byPath[r.Path], under: w.t.units(w.ix.under[r.Path])}
		n.top = isTop && n.unit == nil
		if depth > 0 {
			n.lasts = append(append([]bool{}, lasts...), i == len(kept)-1 && fold.folds == 0)
		}
		rowTop := top
		if top.IsZero() {
			rowTop = r.Path
		}
		if w.searched(&n, rowTop) {
			w.walk(r.Path, rowTop, depth+1, n.lasts, depth == 0 && n.unit != nil)
		}
	}
	if fold.folds > 0 {
		fold.depth, fold.lasts = depth, append(append([]bool{}, lasts...), true)
		w.out = append(w.out, fold)
	}
}

// kept are the rows a search keeps of rows under top, and a row folding
// the rest, of no folds where it keeps them all: every top row, and below
// them, the rows that hold a match.
func (w *walker) kept(rows []unit.Row, top unit.Path) ([]unit.Row, node) {
	if w.m == nil || top.IsZero() {
		return rows, node{}
	}
	var kept []unit.Row
	fold := node{folders: true, units: true}
	for _, r := range rows {
		if w.m.hits(w.t.units(w.ix.under[r.Path]), top) > 0 {
			kept = append(kept, r)
			continue
		}
		fold.folds++
		fold.folders = fold.folders && !r.Unit
		fold.units = fold.units && r.Unit
	}
	return kept, fold
}

// searched adds n, under top, to the rows, with what a search says of it,
// and reports whether the rows under it are walked: a top row's are only
// where it holds a match.
func (w *walker) searched(n *node, top unit.Path) bool {
	if w.m == nil {
		w.out = append(w.out, *n)
		return true
	}
	n.marks = w.m.marks(*n, top)
	if n.depth == 0 {
		n.searched, n.hits = true, w.m.hits(n.under, top)
	}
	w.out = append(w.out, *n)
	return n.depth > 0 || n.hits > 0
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
	case n.folds > 0:
		return faint(n.folded())
	case n.depth == 0 && n.unit == nil:
		return []ink.Span{ink.S(ink.Verbatim(strings.Join(n.chain, "/")), ink.Bold)}
	case n.unit != nil:
		last := len(n.chain) - 1
		return n.marked(last, ink.Verbatim(n.chain[last]), ink.Plain)
	}
	out := n.marked(0, ink.Verbatim(n.chain[0]), ink.Plain)
	for i, name := range n.chain[1:] {
		out = append(out, ink.S(" · ", ink.Faint))
		out = append(out, n.marked(i+1, ink.Verbatim(name), ink.Faint)...)
	}
	return out
}

// folded is what a row folding the rows a search left out says: how many
// folders, where they're all folders, how many units, where they're all
// units, else how many rows.
func (n node) folded() string {
	switch {
	case n.folders:
		return flow.Plural(n.folds, "more folder", "more folders")
	case n.units:
		return flow.Plural(n.folds, "more unit", "more units")
	}
	return flow.Plural(n.folds, "more row", "more rows")
}

// marked is name, the chain's at, in pen, its letters a search matched
// bold in the accent.
func (n node) marked(at int, name string, pen ink.Pen) []ink.Span {
	if len(n.marks) == 0 {
		return []ink.Span{ink.S(name, pen)}
	}
	var out []ink.Span
	for i, r := range []rune(name) {
		p := pen
		if n.marks[letter{name: at, at: i}] {
			p = ink.AccentBold
		}
		if len(out) > 0 && out[len(out)-1].Pen == p {
			out[len(out)-1].Text += string(r)
			continue
		}
		out = append(out, ink.S(string(r), p))
	}
	return out
}

func (n node) labelEnd() int { return n.x() + ink.SpansWidth(n.label()) }

// cut is the node's name in room cells: a top row's target, or a unit's
// name, cut from its start, keeping its end; a chain from its end.
func (n node) cut(room int) []ink.Span {
	label := n.label()
	if ink.SpansWidth(label) <= room {
		return label
	}
	if n.unit != nil {
		return []ink.Span{ink.S(ink.CutPath(ink.Verbatim(n.chain[len(n.chain)-1]), room), ink.Plain)}
	}
	if len(label) > 1 {
		return ink.CutSpans(label, room)
	}
	return []ink.Span{ink.S(ink.CutPath(label[0].Text, room), label[0].Pen)}
}

// tier is the tier the node's row shows: a unit's own, or the one a top
// folder's units share; false where it shows none.
func (n node) tier() (string, bool) {
	switch {
	case n.unit != nil:
		return ink.Verbatim(string(n.unit.Tier)), true
	case n.depth == 0:
		return tierOf(n.under)
	}
	return "", false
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

// The columns the tree's parts start at in each form, as the frames set
// them, pushed right where the names reach past them, and the full form's
// tier drawn in where the room is short; and the widths of the last-apply
// and drift columns.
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
	// "▲ drift  ? k7f2 +1 ~2 ±1"; and a count, a drift and a run,
	// "8 units · ▲1 · ? k7f2", 21 cells, its drift's word given way.
	flagsRoom  = driftColumn + 15
	rollupRoom = 21
)

// treeColumns are where a tree's parts start, -1 where its form leaves
// one out: a unit's tier, last apply, the run that applied it and its
// flags, and a folder's rollup; and the page's end.
type treeColumns struct {
	tier, apply, by, flags, rollup, end int
	// counted is whether a top row's rollup counts its units.
	counted bool
}

// columns are form f's columns for nodes before end: each part past the
// names that reach it, as far as the room the parts after it keep. A name
// past that pushes nothing: its row's parts go under it.
func columns(nodes []node, f treeForm, end int) treeColumns {
	tierW := len("tier")
	for _, n := range nodes {
		if tier, ok := n.tier(); ok {
			tierW = max(tierW, ink.Width(tier))
		}
	}
	reach := func(most int, of func(node) bool) int {
		far := 0
		for _, n := range nodes {
			if e := n.labelEnd() + partGap; n.folds == 0 && of(n) && e <= most {
				far = max(far, e)
			}
		}
		return far
	}
	units := func(n node) bool { return n.unit != nil || n.depth == 0 }
	folders := func(n node) bool { return n.unit == nil }
	either := func(node) bool { return true }
	c := treeColumns{tier: -1, apply: -1, by: -1, end: end, counted: f != treeNarrow}
	switch f {
	case treeFull:
		limit := end - tierW - tierGap - 2*applyColumn - flagsRoom
		c.tier = max(min(wideTier, limit), reach(limit, units))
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

// Rows are the tree's headings and rows, a row width columns wide each,
// in the form width takes: none passes the column before width.
func (t Tree) Rows(width int) []ink.Row {
	l := t.laid(t.nodes(), width)
	return append([]ink.Row{l.Heading}, l.Rows...)
}

// Laid is a tree laid out: its headings; its rows; and the unit each row
// shows, the zero path for a folder's, a fold's, and the lines a row's
// parts wrap onto.
type Laid struct {
	Heading ink.Row
	Rows    []ink.Row
	Units   []unit.Path
}

// laid is nodes laid out a row width columns wide each, in the form width
// takes.
func (t Tree) laid(nodes []node, width int) Laid {
	end := width - 1
	c := columns(nodes, formAt(width), end)
	var l Laid
	l.Heading.Put(3, "target", ink.Faint)
	if c.tier >= 0 {
		l.Heading.Put(c.tier, "tier", ink.Faint)
	}
	if c.apply >= 0 {
		l.Heading.Put(c.apply, "applied", ink.Faint)
	}
	if c.by >= 0 {
		l.Heading.Put(c.by, "run", ink.Faint)
	}
	for _, n := range nodes {
		rows := t.row(n, c, end)
		l.Rows = append(l.Rows, rows...)
		shows := make([]unit.Path, len(rows))
		if n.unit != nil {
			shows[0] = n.path
		}
		l.Units = append(l.Units, shows...)
	}
	return l
}

// part is a whole thing a row says after its name, set from column x: its
// spans; the cells of them never cut, a run's mark and code, all of a part
// with no counts; and what parts it from the part before it on a line
// where it follows one, two blank cells where it's nil.
type part struct {
	x     int
	spans []ink.Span
	keep  int
	sep   []ink.Span
}

// whole is spans as a part at x, never cut.
func whole(x int, spans []ink.Span) part {
	return part{x: x, spans: spans, keep: ink.SpansWidth(spans)}
}

func (p part) width() int { return ink.SpansWidth(p.spans) }

func (p part) end() int { return p.x + p.width() }

// gap is the cells between p and the part before it on a line.
func (p part) gap() int {
	if p.sep == nil {
		return partGap
	}
	return ink.SpansWidth(p.sep)
}

// parts are n's parts at c's columns: a unit's tier, last apply and flags;
// or a top folder's tier, then a folder's rollup.
func (t Tree) parts(n node, c treeColumns) []part {
	switch {
	case n.folds > 0:
		return nil
	case n.unit != nil:
		return t.unitParts(n, c)
	}
	var parts []part
	if tier, ok := n.tier(); ok && c.tier >= 0 {
		parts = append(parts, whole(c.tier, faint(tier)))
	}
	return append(parts, rollup(n, c)...)
}

// row is n's row, its parts at c's columns, ending before end. Where its
// name doesn't fit before them, its name takes the line, cut only where
// the line is too short for it, and its parts the lines under it. Where
// it does, the parts that fit keep their columns on its row, and the rest
// go on the lines under them, from the column of a part on the row they
// fit under.
func (t Tree) row(n node, c treeColumns, end int) []ink.Row {
	parts := t.parts(n, c)
	var row ink.Row
	if g := n.guide(); g != "" {
		row.Put(3, g, ink.Faint)
	}
	k := 0
	if n.nameFits(parts, end) {
		k = placed(parts, end)
	}
	if k == 0 && (len(parts) > 0 || n.labelEnd() > end) {
		row.Run(n.x(), n.cut(end-n.x())...)
		return append([]ink.Row{row}, n.underLines(parts, n.x(), end)...)
	}
	row.Run(n.x(), n.label()...)
	for i, p := range parts[:k] {
		if i > 0 && p.sep != nil {
			row.Run(p.x-p.gap(), p.sep...)
		}
		row.Run(p.x, p.spans...)
	}
	if k == len(parts) {
		return []ink.Row{row}
	}
	return append([]ink.Row{row}, n.underLines(parts[k:], c.overflowFrom(parts, k, end), end)...)
}

// nameFits reports whether n's name fits on its row before parts, or
// with none, before end.
func (n node) nameFits(parts []part, end int) bool {
	if len(parts) == 0 {
		return n.labelEnd() <= end
	}
	return n.labelEnd()+partGap <= parts[0].x
}

// placed is how many of parts, from the first, fit at their columns before
// end, whole, each clear of the one before it.
func placed(parts []part, end int) int {
	for i, p := range parts {
		if p.end() > end || i > 0 && parts[i-1].end()+min(p.gap(), 1) > p.x {
			return i
		}
	}
	return len(parts)
}

// overflowFrom is the column the parts from k on start their lines at, the
// first k on the row above: the furthest right, of c's columns and the
// parts' up to the first of them, that leaves it room before end; else the
// first part's column.
func (c treeColumns) overflowFrom(parts []part, k, end int) int {
	from := parts[0].x
	columns := []int{c.tier, c.apply, c.by, c.flags}
	for _, p := range parts[1 : k+1] {
		columns = append(columns, p.x)
	}
	for _, x := range columns {
		if x > from && x <= parts[k].x && x+parts[k].width() <= end {
			from = x
		}
	}
	return from
}

// underLines are parts on the lines under n's name, with its stems: whole,
// from column from, a part that won't fit before end starting the next
// line. Where even a part's mark and code wouldn't fit from there, the
// lines start as far left as they need; a part wider than a line alone has
// its counts cut, marked.
func (n node) underLines(parts []part, from, end int) []ink.Row {
	need := 0
	for _, p := range parts {
		need = max(need, min(p.width(), p.keep+1))
	}
	from = max(min(from, end-need), 0)
	stems := []rune(n.stems())
	stems = stems[:max(min(len(stems), from-1-3), 0)]
	var lines []ink.Row
	var line *ink.Row
	x := from
	for _, p := range parts {
		if line != nil && x+p.gap()+p.width() > end {
			line = nil
		}
		if line == nil {
			lines = append(lines, ink.Row{})
			line = &lines[len(lines)-1]
			if len(stems) > 0 {
				line.Put(3, string(stems), ink.Faint)
			}
			x = from
		} else {
			if p.sep != nil {
				line.Run(x, p.sep...)
			}
			x += p.gap()
		}
		spans := p.spans
		if x+p.width() > end {
			spans = ink.CutSpans(spans, end-x)
		}
		line.Run(x, spans...)
		x += ink.SpansWidth(spans)
	}
	return lines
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

// rollup is a folder's, from c's rollup column, each part whole and after
// the first parted by " · ": how many units it holds, how many have
// drifted, and each run that holds them, by its mark and code: for a top
// folder, every run that holds any; below them, the runs that hold all of
// them. Below 70 columns a top folder leaves out its count. The drift's
// word gives way where the rollup wouldn't fit before c's end with it.
func rollup(n node, c treeColumns) []part {
	if parts := rollupParts(n, c, " drift"); len(parts) == 0 || parts[len(parts)-1].end() <= c.end {
		return parts
	}
	return rollupParts(n, c, "")
}

// rollupParts are n's rollup at c's columns, its drift's count followed by
// drift, the word that names it.
func rollupParts(n node, c treeColumns, drift string) []part {
	var groups [][]ink.Span
	if !n.top || c.counted {
		groups = append(groups, faint(flow.Plural(len(n.under), "unit", "units")))
	}
	switch {
	case n.searched && n.hits > 0:
		groups = append(groups, []ink.Span{ink.S(strconv.Itoa(n.hits)+" match", ink.Plain)})
	case n.searched:
		groups = append(groups, faint("no match"))
	}
	drifted := 0
	for _, u := range n.under {
		if u.Drift != nil {
			drifted++
		}
	}
	if drifted > 0 {
		groups = append(groups, []ink.Span{ink.S("▲"+strconv.Itoa(drifted)+drift, ink.YellowPen)})
	}
	for _, h := range n.holding() {
		m, _ := flow.RunMark(h.State)
		groups = append(groups, []ink.Span{ink.S(m.Text+" ", m.Pen), ink.S(string(h.Run), ink.Plain)})
	}
	parts := make([]part, len(groups))
	x := c.rollup
	for i, g := range groups {
		parts[i] = whole(x, g)
		if i > 0 {
			parts[i].sep = []ink.Span{ink.S(" · ", ink.Faint)}
			parts[i].x = x + parts[i].gap()
		}
		x = parts[i].end()
	}
	return parts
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

// holding are the runs a folder's rollup names: for a top folder, every
// run that holds any of its units; below them, those that hold all.
func (n node) holding() []runs.Holding {
	if !n.top {
		return holdingAll(n.under)
	}
	any, _ := heldBy(n.under)
	return any
}

// unitParts are a unit's parts: its tier where the form shows it; its
// last apply and the run that made it, or in its place, a run of it under
// way; then its flags, from past the run under way where it reaches their
// column, the other runs that hold it among them.
func (t Tree) unitParts(n node, c treeColumns) []part {
	u := *n.unit
	var parts []part
	if tier, _ := n.tier(); c.tier >= 0 {
		parts = append(parts, whole(c.tier, faint(tier)))
	}
	live, rest := splitHolding(u.Holding)
	flags := c.flags
	switch {
	case len(live) > 0:
		at := c.apply
		if at < 0 {
			at = c.flags
		}
		h := live[0]
		p := whole(at, []ink.Span{ink.S("⠋ ", ink.AccentPen), ink.S(string(h.State)+" in "+string(h.Run), ink.Plain)})
		parts = append(parts, p)
		rest = append(live[1:], rest...)
		flags = max(flags, p.end()+partGap)
	case c.apply >= 0:
		parts = append(parts, t.applied(u, c)...)
	}
	return append(parts, flagParts(u, rest, flags)...)
}

// flagParts are a unit's flags from column x, each a part of its own: its
// drift, in a column of its own, then each run that holds it, and its
// exclusion; an exclusion with nothing before or after it takes the
// drift's column.
func flagParts(u lists.Unit, holding []runs.Holding, x int) []part {
	if u.Drift == nil && u.Excluded != nil && len(holding) == 0 {
		return []part{whole(x, excluded(u.Excluded.Reason))}
	}
	var parts []part
	if u.Drift != nil {
		parts = append(parts, whole(x, []ink.Span{ink.S("▲ drift", ink.YellowPen)}))
	}
	next := x + driftColumn
	for _, h := range holding {
		p := holdingPart(next, h)
		parts = append(parts, p)
		next = p.end() + partGap
	}
	if u.Excluded != nil {
		parts = append(parts, whole(next, excluded(u.Excluded.Reason)))
	}
	return parts
}

// excluded is a unit Terragrunt's report gave reason for, as its row flags
// it: left out of runs, or its error ignored.
func excluded(reason string) []ink.Span {
	label := flow.ExcludedLabel(reason)
	if label == flow.ExcludedLabel("") {
		label += " from runs"
	}
	return []ink.Span{ink.S("◌ "+label, ink.Faint)}
}

// applied are a unit's last apply, as an age, and the run that applied
// it, where the form shows it; a dash where no kept run applied it.
func (t Tree) applied(u lists.Unit, c treeColumns) []part {
	a := u.LastApply
	if a == nil {
		return []part{whole(c.apply, faint("—"))}
	}
	parts := []part{whole(c.apply, faint(t.When.age(a.At)))}
	if c.by >= 0 && a.Run != "" {
		parts = append(parts, whole(c.by, faint(string(a.Run))))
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

// holdingPart is a run that holds a unit, as a part at x: by its mark and
// code, never cut, then the unit's counts in its plan; or that its record
// can't be read, whole.
func holdingPart(x int, h runs.Holding) part {
	if h.Unreadable != nil {
		return whole(x, []ink.Span{ink.S("· ", ink.Faint), ink.S(string(h.Run), ink.Plain), ink.S("'s record can't be read", ink.Faint)})
	}
	m, _ := flow.RunMark(h.State)
	if m.Pen == ink.YellowBold {
		// The frames bold a waiting run's mark in a rollup, never in a unit's row.
		m.Pen = ink.YellowPen
	}
	p := whole(x, []ink.Span{ink.S(m.Text+" ", m.Pen), ink.S(string(h.Run), ink.Plain)})
	if h.Totals != nil && !h.Totals.IsZero() {
		p.spans = append(append(p.spans, ink.S(" ", ink.Plain)), flow.CountSpans(*h.Totals)...)
	}
	return p
}
