package home

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/terminal"
	"github.com/leeovery/terrace/internal/unit"
)

// search is the search behind / (design/terminal-ui.md, "Search"): what's
// typed, and the matching unit the cursor is on.
type search struct {
	query string
	at    unit.Path
}

// The rows the tree keeps before anything else gives way, past which it
// scrolls; and the width the tree takes its form from beside the unit
// under the cursor, from fourColumns, as it has at 108 columns.
const (
	treeLeast = 10
	treeSide  = 109
)

// tree is the world's units as search trims them.
func (h *Home) tree(query string) listview.Search {
	return listview.Search{
		Tree:  listview.Tree{From: unit.Root(), RootName: h.world.RootName, Units: h.world.Units, When: listview.When{Now: h.drawnAt, Zone: h.world.zone()}},
		Query: query,
	}
}

// matches are the units s matches, in the tree's order.
func (s *search) matches(h *Home) []unit.Path {
	var out []unit.Path
	for _, p := range h.tree(s.query).Rows(treeSide).Units {
		if !p.IsZero() {
			out = append(out, p)
		}
	}
	return out
}

// take keeps the cursor on the unit it's on where that still matches,
// else puts it on the first that does.
func (s *search) take(h *Home) {
	m := s.matches(h)
	if !slices.Contains(m, s.at) {
		s.at = unit.Path{}
		if len(m) > 0 {
			s.at = m[0]
		}
	}
}

// key takes k while the search is open: a character or Backspace edits
// what's typed; ↑↓ move the cursor through the matches; Esc clears the
// search, and ⏎ or → opens the unit under the cursor in the columns. Only
// Ctrl-C leaves home from it, and it reports whether home is left.
func (s *search) key(h *Home, k terminal.Key) bool {
	switch k.Kind {
	case terminal.KeyRune:
		s.query += string(k.Rune)
	case terminal.KeyBackspace:
		if r := []rune(s.query); len(r) > 0 {
			s.query = string(r[:len(r)-1])
		}
	case terminal.KeyUp, terminal.KeyDown:
		s.step(h, steps[k.Kind])
		return false
	case terminal.KeyEsc:
		h.find = nil
		return false
	case terminal.KeyEnter, terminal.KeyRight:
		h.openAt(s.at)
		return false
	case terminal.KeyCtrlC:
		return true
	case terminal.KeyLeft:
		return false
	}
	s.take(h)
	return false
}

// steps are how far ↑ and ↓ move the cursor.
var steps = map[terminal.KeyKind]int{terminal.KeyUp: -1, terminal.KeyDown: 1}

// step moves the cursor by d matches, as far as their ends.
func (s *search) step(h *Home, d int) {
	m := s.matches(h)
	if i := slices.Index(m, s.at) + d; i >= 0 && i < len(m) {
		s.at = m[i]
	}
}

// openAt closes the search and opens p in the columns, the cursor on it.
func (h *Home) openAt(p unit.Path) {
	if p.IsZero() {
		return
	}
	h.find = nil
	for _, a := range h.est.accounts {
		if !p.Under(a.path) {
			continue
		}
		for _, f := range h.est.folders[a.path] {
			if p.Under(f.path) {
				h.open = [levels]unit.Path{a.path, f.path, p}
				h.level = levelUnits
				return
			}
		}
	}
}

// drawSearch draws the search (design/terminal-ui.md, "Search"): the
// header and the runs going or waiting; the tree of what matches, the unit
// under the cursor beside it from fourColumns; the search under it; the
// logins and the keys. Short of rows it gives way as the doc orders, each
// only as far as the tree needs to keep treeLeast rows; past that, the
// tree scrolls.
func (h *Home) drawSearch(c *canvas, now time.Time) {
	y := h.head(c, now)
	side := c.w >= fourColumns
	treeW, band := c.w, c.w
	if side {
		treeW, band = treeSide, treeSide
	}
	tree := h.tree(h.find.query)
	laid := tree.Rows(treeW)
	logins := h.loginRows()
	// The rows the search takes whole: its head; the headings; as much of
	// the tree as it keeps; a gap and the query; then a gap, the logins, a
	// gap and the keys.
	need := y + 1 + min(len(laid.Rows), treeLeast) + 1 + 1 + 1 + logins + 1 + 1
	give := giveWay(c.h, need, stepGapKeys, stepGapLogins, stepHeadings, stepGapQuery)
	keysY := c.h - 1
	loginsY := keysY - give.gapKeys - logins
	queryY := loginsY - give.gapLogins - 1
	treeEnd := queryY - give.gapQuery
	treeTop := y
	if give.headings > 0 {
		if r := c.row(y); r != nil {
			*r = laid.Heading
		}
		y++
	}
	cursor := slices.Index(laid.Units, h.find.at)
	from, shown := window(len(laid.Rows), treeEnd-y, cursor)
	for i := range shown {
		if r := c.row(y + i); r != nil {
			*r = laid.Rows[from+i]
		}
		if from+i == cursor {
			c.cursor(0, band, y+i)
		}
	}
	if more := len(laid.Rows) - from - shown; more > 0 {
		c.put(3, y+shown, "▼ "+strconv.Itoa(more)+" more rows below", ink.Faint)
	}
	if side {
		h.searchSide(c, treeTop, y, treeEnd, now)
	}
	h.query(c, queryY, tree)
	h.logins(c, loginsY, now)
	h.searchKeyLine(c)
}

// searchSide draws the unit under the cursor beside the tree, past its
// rule: its name and folder on the tree's first row, its lines from the
// row after the tree's first.
func (h *Home) searchSide(c *canvas, top, first, end int, now time.Time) {
	x := treeSide + columnGap - 1
	c.rule(treeSide, top, end-top)
	sh, ok := h.shownUnit(h.find.at, now)
	if !ok {
		return
	}
	c.run(x, top, ink.CutSpans([]ink.Span{ink.S(ink.Verbatim(sh.name), ink.Bold), ink.S("  ", ink.Plain), faint(sh.folder)}, c.end()-x)...)
	sh.draw(c, box{x: x, y: first + 1, end: c.end(), rows: end - first - 1})
}

// query draws what's typed on row y: / in the accent, the text bold, the
// cursor a reversed cell; and on the right how many units match, and that
// Esc clears it. What's typed, wider than the room the rest leaves it, is
// cut from its start, so the cursor stays in sight.
func (h *Home) query(c *canvas, y int, tree listview.Search) {
	q := ink.Verbatim(h.find.query)
	n := strconv.Itoa(tree.Matches())
	clears := []ink.Span{sep, ink.S("esc", ink.AccentBold), faint(" clears")}
	tail := append([]ink.Span{ink.S(n+" of "+strconv.Itoa(len(h.world.Units))+" units match", ink.Plain)}, clears...)
	if 4+ink.Width(q)+2+ink.SpansWidth(tail) > c.end() {
		tail = append([]ink.Span{ink.S(n+" match", ink.Plain)}, clears...)
	}
	q = ink.CutLeft(q, c.end()-4-2-ink.SpansWidth(tail))
	c.put(1, y, "/", ink.AccentBold)
	c.put(3, y, q, ink.Bold)
	c.put(3+ink.Width(q), y, " ", ink.Pen{Reverse: true})
	c.right(c.end(), y, tail...)
}

// text is spans' text.
func text(spans []ink.Span) string {
	var b strings.Builder
	for _, s := range spans {
		b.WriteString(s.Text)
	}
	return b.String()
}
