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
	// narrowWidth is where, below it, a page's detail moves under its name.
	narrowWidth = 70
)

// form is the shape a view takes at a terminal's width: the width it draws
// at, and whether it's narrow.
type form struct {
	width  int
	narrow bool
}

// leastNames is the narrowest a unit row's names' column is, so a short
// name is never cut.
const leastNames = 16

// formAt is the form at a terminal w columns wide.
func formAt(w int) form {
	l := min(max(w, LeastWidth), MostWidth)
	return form{width: l, narrow: l < narrowWidth}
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

// groups lays out groups parted by sep from column x on the sheet's row,
// a group that won't fit before end starting the next line at indent. A
// group of one span too wide for
// any line breaks at its spaces. The sheet moves to the row after.
func (s *sheet) groups(x int, gs []group, opts ...GroupsOption) {
	o := groupsOptions{indent: x, end: s.f.end(), sep: sep}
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
	at := x
	for _, it := range items {
		more := append([]ink.Span{}, line...)
		if len(line) > 0 {
			more = append(more, it.before)
		}
		more = append(more, it.parts...)
		if len(line) > 0 && at+ink.SpansWidth(more) > o.end {
			s.line().Run(at, ink.CutSpans(line, o.end-at)...)
			s.next()
			at, line = o.indent, append([]ink.Span{}, it.parts...)
			continue
		}
		line = more
	}
	if len(line) > 0 {
		s.line().Run(at, ink.CutSpans(line, o.end-at)...)
		s.next()
	}
}

// wrapSpans lays spans out from column x on the sheet's row, every
// character kept, as lines settled into the scrollback are: broken at
// their spaces, the lines after the first starting at indent, and a word
// too long for a line broken as a value is. The first line ends before
// first, leaving room for what's set at its right; the rest before the
// sheet's end. The sheet moves to the row after.
func (s *sheet) wrapSpans(x, indent, first int, spans []ink.Span) {
	row, at, end := s.line(), x, first
	begun := false
	newLine := func() {
		s.next()
		row, at, end, begun = s.line(), indent, s.f.end(), false
	}
	var gap ink.Span
	for _, sp := range spans {
		for i, word := range strings.Split(sp.Text, " ") {
			if i > 0 {
				gap = ink.S(gap.Text+" ", sp.Pen)
			}
			if word == "" {
				continue
			}
			if begun && at+ink.Width(gap.Text)+ink.Width(word) > end {
				newLine()
			} else if begun {
				at = row.Put(at, gap.Text, gap.Pen)
			}
			gap = ink.Span{}
			for {
				part := word
				if ink.Width(word) > end-at {
					part = ink.WrapValue(word, end-at)[0]
				}
				at, begun = row.Put(at, part, sp.Pen), true
				if word = word[len(part):]; word == "" {
					break
				}
				newLine()
			}
		}
	}
	s.next()
}

type groupsOptions struct {
	indent, end int
	sep         ink.Span
}

// GroupsOption sets how groups are laid out.
type GroupsOption func(*groupsOptions)

// EndBefore sets the column every line ends before, in the sheet's end's
// place, so groups drawn at a terminal's own width wrap there.
func EndBefore(e int) GroupsOption {
	return func(o *groupsOptions) { o.end = e }
}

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
