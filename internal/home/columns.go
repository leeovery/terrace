package home

import (
	"slices"
	"time"

	"github.com/leeovery/terrace/internal/ink"
)

// The widths that choose how many columns home draws (design/terminal-ui.md,
// "The full-screen views"): four from 160, three from 100, two from 70, one
// below; and below 90, the provider's prefix goes from a change's address.
const (
	fourColumns  = 160
	threeColumns = 100
	twoColumns   = 70
	shortItems   = 90
)

// The least widths of the columns of accounts, folders and units, and the
// gap between a column and the next, its rule at the gap's middle.
const (
	leastAccounts = 27
	leastFolders  = 25
	leastUnits    = 35
	columnGap     = 3
)

var leastWidths = [levels]int{leastAccounts, leastFolders, leastUnits}

// leastPreview is the least room the unit under the cursor keeps beside
// the columns: what the folders and units leave it at their least, three
// columns at their narrowest.
const leastPreview = threeColumns - 1 - 1 - leastFolders - columnGap - leastUnits - columnGap

// column is a list column as it's laid out: its level, the column it
// starts at, and how wide it is.
type column struct {
	level, x, width int
}

// edge is the column after c.
func (c column) edge() int { return c.x + c.width }

// grid is where the columns go at a width: the list columns, left to
// right, and where the unit under the cursor goes, beside them from
// previewX, or below them.
type grid struct {
	cols     []column
	previewX int
	below    bool
}

// last reports whether col is the grid's last list column.
func (g grid) last(col column) bool { return col.level == g.cols[len(g.cols)-1].level }

// gridAt lays the columns out width wide: as many list columns as the
// width takes, the one the cursor is in among them, ending on the units
// where it can; and beside them, the unit under the cursor in the room
// they leave, at least leastPreview.
func (h *Home) gridAt(width int) grid {
	lists, g := 1, grid{below: true}
	switch {
	case width >= fourColumns:
		lists, g.below = 3, false
	case width >= threeColumns:
		lists, g.below = 2, false
	case width >= twoColumns:
		lists = 2
	}
	first := min(h.level, levels-lists)
	room := width - 1 - 1 - columnGap*(lists-1)
	if !g.below {
		room -= columnGap + leastPreview
	}
	x := 1
	for i, w := range h.widths(first, lists, room) {
		col := column{level: first + i, x: x, width: w}
		g.cols = append(g.cols, col)
		x = col.edge() + columnGap
	}
	g.previewX = x
	return g
}

// widths are how wide the lists columns from first are in room cells: each
// as its rows need, at least its least, as far as its share of the room,
// as its least is of theirs; the room a column doesn't need shared among
// those that need more. Short of room, each is its least.
func (h *Home) widths(first, lists, room int) []int {
	out := make([]int, lists)
	open := make([]int, 0, lists)
	for i := range lists {
		open = append(open, i)
	}
	for len(open) > 0 {
		least := 0
		for _, i := range open {
			least += leastWidths[first+i]
		}
		share := func(i int) int { return max(leastWidths[first+i], room*leastWidths[first+i]/least) }
		fits := slices.DeleteFunc(slices.Clone(open), func(i int) bool { return h.needs(first+i) > share(i) })
		if len(fits) == 0 {
			for _, i := range open {
				out[i] = share(i)
			}
			break
		}
		for _, i := range fits {
			out[i] = max(leastWidths[first+i], h.needs(first+i))
			room -= out[i]
		}
		open = slices.DeleteFunc(open, func(i int) bool { return slices.Contains(fits, i) })
	}
	return out
}

// needs is how wide the column at level would be to draw its rows whole.
func (h *Home) needs(level int) int {
	switch level {
	case levelAccounts:
		return h.accountCols(lots).open + 1
	case levelFolders:
		return h.folderCols(lots).open + 1
	}
	return h.unitCols(lots).drift + 1
}

// The steps a full-screen view takes, short of rows, each freeing a row,
// in their order; past them, its lists scroll.
const (
	stepGapKeys = iota
	stepGapLogins
	stepTitles
	stepHeadings
	stepGapQuery
)

// giving is how a view gives way on a terminal short of rows: the rows
// each of its gaps, titles and headings take after the steps it took, and
// the rows it has spare, less than none where it's still short.
type giving struct {
	gapKeys, gapLogins, titleRows, headings, gapQuery int
	spare                                             int
}

// giveWay is how a view gives way on a terminal h rows tall that would
// draw need rows: each of steps taken, in order, while it's short.
func giveWay(h, need int, steps ...int) giving {
	g := giving{gapKeys: 1, gapLogins: 1, titleRows: 2, headings: 1, gapQuery: 1, spare: h - need}
	frees := map[int]*int{
		stepGapKeys: &g.gapKeys, stepGapLogins: &g.gapLogins, stepTitles: &g.titleRows,
		stepHeadings: &g.headings, stepGapQuery: &g.gapQuery,
	}
	for _, s := range steps {
		if g.spare >= 0 {
			break
		}
		*frees[s]--
		g.spare++
	}
	return g
}

// layout is where the columns view puts its parts on a canvas: the grid;
// the rows of the columns' titles, their lists' first, and the row after
// them; the logins' row; the unit under the cursor and where it's drawn;
// and recent runs, where they fit.
type layout struct {
	grid
	give                  giving
	top, listTop, listEnd int
	loginsY               int
	unit                  shown
	shows                 bool
	preview               box
	recentY, recentK      int
	recent                []ink.Row
	fits                  bool
}

// layOut lays the columns view out on c at now (design/terminal-ui.md,
// "Home"): the header, the runs going or waiting, a blank row, then the
// columns; under them, the unit under the cursor below 100 columns, then
// recent runs where there's room; the logins and the keys. Short of rows it
// gives way as the doc orders; past that, its lists scroll.
func (h *Home) layOut(c *canvas, now time.Time) layout {
	l := layout{grid: h.gridAt(c.w), top: h.headRows(c.w)}
	l.unit, l.shows = h.shownUnit(h.open[levelUnits], now)
	under := 0
	if l.below && l.shows {
		under = 1 + 1 + len(l.unit.lines)
	}
	logins := h.loginRows()
	// The rows home takes whole: its head; two of titles and one of
	// headings; the longest list; the unit under the cursor, where it's
	// below; then a gap, the logins, a gap and the keys.
	need := l.top + 2 + 1 + h.est.longest + under + 1 + logins + 1 + 1
	l.give = giveWay(c.h, need, stepGapKeys, stepGapLogins, stepTitles, stepHeadings)
	l.loginsY = c.h - 1 - l.give.gapKeys - logins
	end := l.loginsY - l.give.gapLogins
	l.listTop = l.top + l.give.titleRows + l.give.headings
	l.listEnd = end
	if under > 0 {
		l.listEnd = end - under - min(max(l.give.spare, 0), len(l.unit.changes))
	}
	l.preview = box{x: 1, y: l.listEnd + 2, end: c.end(), rows: end - l.listEnd - 2, short: c.w < shortItems}
	if !l.below {
		l.preview = box{x: l.previewX, y: l.listTop, end: c.end(), rows: l.listEnd - l.listTop}
	}
	h.placeRecent(c, &l, end, now)
	return l
}

// placeRecent places recent runs on l, where they fit (decisions 29 and
// 31): under the columns, which take the rows the longest list in the
// whole tree needs, or the rows the unit under the cursor takes beside
// them, whichever is more; below the unit under the cursor where it's under
// them. The columns then end at their foot. Beside the unit, where runs are
// left out, the rows they'd leave blank go to the columns: a table takes
// two lines a run once one run's line won't fit, so one run fewer can leave
// rows to spare.
func (h *Home) placeRecent(c *canvas, l *layout, end int, now time.Time) {
	if len(h.world.Recent) == 0 {
		return
	}
	foot := l.listTop + h.est.longest
	all := l.preview
	all.rows = lots
	l.recentY = foot + 1
	switch {
	case !l.shows:
	case l.below:
		l.recentY = foot + 1 + 1 + len(l.unit.laidOut(all)) + 1
	default:
		l.recentY = l.listTop + max(h.est.longest, len(l.unit.laidOut(all))) + 1
	}
	room := end - l.recentY - 1
	l.recentK, l.recent, l.fits = h.recentFit(room, c.w, now)
	if !l.fits {
		return
	}
	if more := len(h.world.Recent) - l.recentK; more > 0 && !l.below {
		l.recentY += room - len(l.recent) - 1
	}
	l.listEnd = l.recentY - 1
	if l.below {
		l.listEnd = foot
		l.preview.y, l.preview.rows = foot+2, len(l.unit.laidOut(all))
	}
}

// lots is more rows than any unit's lines take.
const lots = 1 << 16

// drawColumns draws home's columns view, as layOut lays it out.
func (h *Home) drawColumns(c *canvas, now time.Time) {
	h.head(c, now)
	l := h.layOut(c, now)
	rules := l.cols[1:]
	if !l.below {
		rules = append(rules, column{x: l.previewX})
	}
	for _, col := range rules {
		c.rule(col.x-2, l.top, l.listEnd-l.top)
	}
	for _, col := range l.cols {
		h.title(c, col, l)
		if l.give.headings > 0 && col.level == levelUnits {
			h.unitHeadings(c, col, l.top+l.give.titleRows)
		}
		h.list(c, col, l.listTop, l.listEnd-l.listTop)
	}
	switch {
	case !l.shows:
	case l.below:
		c.run(1, l.listEnd+1, ink.CutSpans([]ink.Span{ink.S(ink.Verbatim(l.unit.name), ink.Bold), ink.S("  ", ink.Plain), faint(l.unit.folder)}, c.end()-1)...)
		l.unit.draw(c, l.preview)
	default:
		h.previewTitle(c, l)
		l.unit.draw(c, l.preview)
	}
	if l.fits {
		h.recent(c, l.recentY, l.recentK, l.recent)
	}
	h.logins(c, l.loginsY, now)
	h.keyLine(c)
}

// title draws col's title from l's top: what it lists, bold, and its
// rollup under it, faint; on one row where rows are short, the rollup only
// where it fits whole. Below 70 columns, the units' title is a breadcrumb
// from their account.
func (h *Home) title(c *canvas, col column, l layout) {
	name, rollup := h.titleOf(col.level)
	if col.level == levelUnits && len(l.cols) == 1 {
		account, _ := h.titleOf(levelFolders)
		name = append([]ink.Span{faint(text(account) + " › ")}, name...)
	}
	edge := col.edge()
	if l.below && l.last(col) {
		edge = c.end()
	}
	titled{name, rollup}.draw(c, col.x, l.top, edge-col.x, l.give.titleRows)
}

// previewTitle draws the unit under the cursor's title beside the columns:
// its name bold, and its folder faint under it, or after it on one row.
func (h *Home) previewTitle(c *canvas, l layout) {
	name := []ink.Span{ink.S(ink.Verbatim(l.unit.name), ink.Bold)}
	titled{name, []ink.Span{faint(l.unit.folder)}}.draw(c, l.previewX, l.top, c.end()-l.previewX, l.give.titleRows)
}

// titled is a title, and what's under it.
type titled struct{ title, under []ink.Span }

// draw draws t from column x and row y, in room cells: on two rows, or on
// one where rows says so, what's under it after it only where it fits
// whole.
func (t titled) draw(c *canvas, x, y, room, rows int) {
	if rows == 1 {
		if both := joined(t.title, t.under); ink.SpansWidth(both) <= room {
			c.run(x, y, both...)
			return
		}
		c.run(x, y, ink.CutSpans(t.title, room)...)
		return
	}
	c.run(x, y, ink.CutSpans(t.title, room)...)
	c.run(x, y+1, ink.CutSpans(t.under, room)...)
}
