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
// as lines settled into the scrollback are, every character kept: a group
// that won't fit the line's rest starts the next line at indent, and one
// wider than any line breaks as wrapSpans breaks a fact. The sheet moves
// to the row after.
func (s *sheet) groups(x int, gs []group, opts ...GroupsOption) {
	o := groupsOptions{indent: x, end: s.f.end(), sep: sep}
	for _, opt := range opts {
		opt(&o)
	}
	facts := make([]fact, len(gs))
	for i, g := range gs {
		facts[i] = fact{before: o.sep, spans: g}
	}
	s.lay(x, o.indent, o.end, o.end, facts)
}

// wrapSpans lays spans out from column x on the sheet's row, every
// character kept, as lines settled into the scrollback are, fact by fact:
// what " · " parts, or ", " ends. A fact that won't fit the line's rest
// starts the next line at indent, the " · " before it left off; one wider
// than any line breaks at its spaces, and a word wider than a line breaks
// as a value does. The first line ends before first, leaving room for
// what's set at its right; the rest before the sheet's end. The sheet
// moves to the row after.
func (s *sheet) wrapSpans(x, indent, first int, spans []ink.Span) {
	s.lay(x, indent, first, s.f.end(), factsOf(spans))
}

// fact is words a line keeps together where they fit, and what parts it
// from the fact before it on the same line.
type fact struct {
	before ink.Span
	spans  []ink.Span
}

// factsOf parts spans into facts, at each " · ", which goes before the
// fact after it, and after each ", ", whose comma ends the fact before it.
func factsOf(spans []ink.Span) []fact {
	facts := []fact{{}}
	for _, sp := range spans {
		for text := sp.Text; text != ""; {
			part, before, rest := nextFact(text)
			if part != "" {
				last := &facts[len(facts)-1]
				last.spans = append(last.spans, ink.S(part, sp.Pen))
			}
			if before != "" {
				facts = append(facts, fact{before: ink.S(before, sp.Pen)})
			}
			text = rest
		}
	}
	return facts
}

// nextFact is text up to its first parting, what goes before the fact
// after it, and the text after it: all of text, and nothing, where it has
// no parting. A " · " that starts right after a comma parts there, the
// comma kept with the fact before it.
func nextFact(text string) (part, before, rest string) {
	dot, comma := strings.Index(text, " · "), strings.Index(text, ", ")
	switch {
	case dot >= 0 && (comma < 0 || dot <= comma+1):
		return text[:dot], " · ", text[dot+len(" · "):]
	case comma >= 0:
		return text[:comma+1], " ", text[comma+len(", "):]
	}
	return text, "", ""
}

// lay lays facts out from column x on the sheet's row, the first line
// ending before first, the rest starting at indent and ending before end;
// the sheet moves to the row after.
func (s *sheet) lay(x, indent, first, end int, facts []fact) {
	l := &layout{s: s, row: s.line(), at: x, end: first, indent: indent, restEnd: end}
	for _, f := range facts {
		if ink.SpansWidth(f.spans) > 0 {
			l.fact(f)
		}
	}
	s.next()
}

// layout is facts being laid out on a sheet: the row they're on, the
// column they've come to and the one it ends before, and whether anything
// is on it; where lines after it start, and end before.
type layout struct {
	s       *sheet
	row     *ink.Row
	at, end int
	begun   bool
	indent  int
	restEnd int
}

func (l *layout) newLine() {
	l.s.next()
	l.row, l.at, l.end, l.begun = l.s.line(), l.indent, l.restEnd, false
}

// fact lays f out whole where it fits the line's rest, else on the next
// line where it fits that, else word by word.
func (l *layout) fact(f fact) {
	w := ink.SpansWidth(f.spans)
	fits := func() bool { return l.at+l.gap(f.before)+w <= l.end }
	if !fits() && l.begun && w <= l.restEnd-l.indent {
		l.newLine()
	}
	if !fits() {
		l.words(f)
		return
	}
	if l.begun {
		l.at = l.row.Put(l.at, f.before.Text, f.before.Pen)
	}
	l.at, l.begun = l.row.Run(l.at, f.spans...), true
}

// gap is the width before puts before a fact: none at a line's start.
func (l *layout) gap(before ink.Span) int {
	if !l.begun {
		return 0
	}
	return ink.Width(before.Text)
}

// words lays out a fact the line it starts on can't hold whole, broken at
// its spaces, a word too wide for a line broken as a value is.
func (l *layout) words(f fact) {
	gap := f.before
	for _, sp := range f.spans {
		for i, word := range strings.Split(sp.Text, " ") {
			if i > 0 {
				gap = ink.S(gap.Text+" ", sp.Pen)
			}
			if word == "" {
				continue
			}
			l.word(gap, word, sp.Pen)
			gap = ink.Span{}
		}
	}
}

// word lays out one word after gap, on the next line where it won't fit
// this one's rest, and broken as a value where it won't fit a line.
func (l *layout) word(gap ink.Span, word string, pen ink.Pen) {
	if l.begun && l.at+ink.Width(gap.Text)+ink.Width(word) > l.end {
		l.newLine()
	} else if l.begun {
		l.at = l.row.Put(l.at, gap.Text, gap.Pen)
	}
	for {
		part := word
		if ink.Width(word) > l.end-l.at {
			part = ink.WrapValue(word, l.end-l.at)[0]
		}
		l.at, l.begun = l.row.Put(l.at, part, pen), true
		if word = word[len(part):]; word == "" {
			return
		}
		l.newLine()
	}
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
