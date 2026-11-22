package flow

import (
	"strings"

	"github.com/leeovery/terrace/internal/ink"
)

// The widths that change a view in the flow's form (design/terminal-ui.md,
// "Width").
const (
	// MostWidth is the widest a view in the flow draws: wider terminals draw
	// it at this width, as plain output does.
	MostWidth = 120
	// LeastWidth is the narrowest: narrower terminals draw it at this width,
	// with no live region.
	LeastWidth = 52
	// shortWidth is where, below it, the provider's prefix goes from change
	// items and the header's line takes two.
	shortWidth = 90
	// narrowWidth is where, below it, a unit's detail moves under its name.
	narrowWidth = 70
	// counts is the width of a unit row's counts column.
	counts = 10
)

// form is the shape a view takes at a terminal's width: the width it draws
// at, whether it's short of room or narrow, and the columns of a unit's
// row, set by the run's longest name.
type form struct {
	width  int
	short  bool
	narrow bool
	// xc and xi are where a unit row's counts and its changes start.
	xc, xi int
}

// What a unit's row keeps room for beside its name: its time, "1h 05m"
// and the two spaces before it, and where its changes share the row, a
// few cells of them. The name column is never narrower than leastNames,
// so a short name never reaches a running unit's mark.
const (
	timeRoom   = 8
	itemRoom   = 20
	leastNames = 16
)

// formAt is the form at a terminal w columns wide, for a run whose longest
// unit name is names cells. The name column is as wide as the longest
// name, but for the room the row keeps, where a name past it is cut, and
// never narrower than leastNames.
func formAt(w, names int) form {
	l := min(max(w, LeastWidth), MostWidth)
	narrow := l < narrowWidth
	most := l - 1 - 3 - 1 - counts - timeRoom
	if !narrow {
		most -= itemRoom
	}
	xc := 3 + max(min(names, most), leastNames) + 1
	return form{width: l, short: l < shortWidth, narrow: narrow, xc: xc, xi: xc + counts}
}

// end is the column what's set on the right ends before: every line leaves
// the last column of its layout blank.
func (f form) end() int { return f.width - 1 }

// sheet is rows being laid out, top to bottom, at a form.
type sheet struct {
	f    form
	rows []ink.Row
	y    int
}

func newSheet(f form) *sheet { return &sheet{f: f} }

// at is row y, made where it isn't yet.
func (s *sheet) at(y int) *ink.Row {
	for len(s.rows) <= y {
		s.rows = append(s.rows, ink.Row{})
	}
	return &s.rows[y]
}

// line is the row the sheet is on.
func (s *sheet) line() *ink.Row { return s.at(s.y) }

// next moves to the row below, and gap leaves n rows blank.
func (s *sheet) next() { s.at(s.y); s.y++ }

func (s *sheet) gap(n int) {
	for range n {
		s.next()
	}
}

// done is the rows laid out, to the row the sheet is on.
func (s *sheet) done() []ink.Row {
	if len(s.rows) > s.y {
		return s.rows[:s.y]
	}
	for len(s.rows) < s.y {
		s.rows = append(s.rows, ink.Row{})
	}
	return s.rows
}

// group is parts that stay together on a line.
type group = []ink.Span

// sep parts the groups of a line, and the items of one.
var sep = ink.S(" · ", ink.Faint)

func joined(groups []group) []ink.Span {
	var out []ink.Span
	for i, g := range groups {
		if i > 0 {
			out = append(out, sep)
		}
		out = append(out, g...)
	}
	return out
}

// groups lays out groups parted by sep from column x on the sheet's row,
// a group that won't fit before end starting the next line at indent,
// the first line ending before firstEnd. A group of one span too wide for
// any line breaks at its spaces. The sheet moves to the row after.
func (s *sheet) groups(x int, gs []group, opts ...GroupsOption) {
	o := groupsOptions{indent: x, end: s.f.end(), firstEnd: s.f.end(), sep: sep}
	for _, opt := range opts {
		opt(&o)
	}
	type item struct {
		parts  []ink.Span
		before ink.Span
	}
	var items []item
	for _, g := range gs {
		if ink.SpansWidth(g) > o.end-o.indent && len(g) == 1 && strings.Contains(g[0].Text, " ") {
			words := strings.Split(g[0].Text, " ")
			items = append(items, item{[]ink.Span{ink.S(words[0], g[0].Pen)}, o.sep})
			for _, w := range words[1:] {
				items = append(items, item{[]ink.Span{ink.S(w, g[0].Pen)}, ink.S(" ", ink.Plain)})
			}
			continue
		}
		items = append(items, item{g, o.sep})
	}
	var line []ink.Span
	at, first := x, true
	limit := func() int {
		if first {
			return o.firstEnd
		}
		return o.end
	}
	for _, it := range items {
		more := append([]ink.Span{}, line...)
		if len(line) > 0 {
			more = append(more, it.before)
		}
		more = append(more, it.parts...)
		if len(line) > 0 && at+ink.SpansWidth(more) > limit() {
			s.line().Run(at, ink.CutSpans(line, limit()-at)...)
			s.next()
			at, line, first = o.indent, append([]ink.Span{}, it.parts...), false
			continue
		}
		line = more
	}
	if len(line) > 0 {
		s.line().Run(at, ink.CutSpans(line, limit()-at)...)
		s.next()
	}
}

type groupsOptions struct {
	indent, end, firstEnd int
	sep                   ink.Span
}

// GroupsOption sets how groups are laid out.
type GroupsOption func(*groupsOptions)

// firstEnd sets where the first line ends, short of something set on its
// right.
func firstEnd(e int) GroupsOption { return func(o *groupsOptions) { o.firstEnd = e } }

// EndBefore sets the column every line ends before, in the sheet's end's
// place, so groups drawn at a terminal's own width wrap there.
func EndBefore(e int) GroupsOption {
	return func(o *groupsOptions) { o.end, o.firstEnd = e, e }
}

// indent sets the column the lines after the first start at.
func indent(x int) GroupsOption { return func(o *groupsOptions) { o.indent = x } }

// PartedBy parts the groups with sep, in sep's place.
func PartedBy(sep ink.Span) GroupsOption { return func(o *groupsOptions) { o.sep = sep } }

// key is a key and what it does, in a key line.
type key struct {
	key, does string
}

// keyLine writes keys on the sheet's row: each key bold in the accent,
// what it does faint, three spaces between. Short of room, the keys go
// from the right, but for the last, which stays.
func (s *sheet) keyLine(keys []key) {
	keys = append([]key{}, keys...)
	room := s.f.width - 2
	for len(keys) > 1 && ink.SpansWidth(keySpans(keys)) > room {
		keys = append(keys[:len(keys)-2], keys[len(keys)-1])
	}
	s.line().Run(1, keySpans(keys)...)
	s.next()
}

func keySpans(keys []key) []ink.Span {
	var out []ink.Span
	for i, k := range keys {
		if i > 0 {
			out = append(out, ink.S("   ", ink.Plain))
		}
		out = append(out, ink.S(k.key, ink.AccentBold), ink.S(" ", ink.Plain), ink.S(k.does, ink.Faint))
	}
	return out
}

// headerLead is the header's start, " terrace ─ ", before what the view
// is.
const headerLead = 11

// titleRoom is the room a header's left side has beside right, the least
// its right side draws.
func (s *sheet) titleRoom(right ...ink.Span) int {
	return s.f.end() - headerLead - 2 - ink.SpansWidth(right)
}

// header writes a view's header on the sheet's row: terrace's name and
// what the view is, and on the right the first of rights that fits. It's
// the index of the right side drawn, len(rights) where none fits.
func (s *sheet) header(left []ink.Span, rights ...[]ink.Span) int {
	lead := append([]ink.Span{
		ink.S(" ", ink.Plain), ink.S("terrace", ink.AccentBold), ink.S(" ", ink.Plain),
		ink.S("─", ink.Faint), ink.S(" ", ink.Plain),
	}, left...)
	row := s.line()
	row.Run(0, lead...)
	defer s.next()
	for i, r := range rights {
		if ink.SpansWidth(lead)+2+ink.SpansWidth(r) <= s.f.end() {
			row.Right(s.f.end(), r...)
			return i
		}
	}
	return len(rights)
}
