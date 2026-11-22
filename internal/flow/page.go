package flow

import "github.com/leeovery/terrace/internal/ink"

// Page is rows laid out top to bottom in the flow's form, for a view that
// prints and exits, as the lists do: it takes the terminal's width up to
// the flow's most, and never less than its least.
type Page struct {
	s *sheet
}

// NewPage is a page for a terminal width columns wide.
func NewPage(width int) *Page { return &Page{s: newSheet(formAt(width, 0))} }

// Width is the width the page draws at.
func (p *Page) Width() int { return p.s.f.width }

// End is the column what's set on the right ends before.
func (p *Page) End() int { return p.s.f.end() }

// Short reports whether the page is short of room: below 90 columns.
func (p *Page) Short() bool { return p.s.f.short }

// Narrow reports whether the page is narrow: below 70 columns.
func (p *Page) Narrow() bool { return p.s.f.narrow }

// Line is the row the page is on.
func (p *Page) Line() *ink.Row { return p.s.line() }

// Next moves to the row below.
func (p *Page) Next() { p.s.next() }

// Gap leaves n rows blank.
func (p *Page) Gap(n int) { p.s.gap(n) }

// Header writes a view's header on the page's row, as a run's view has
// it: terrace's name and what the view is, and on the right the first of
// rights that fits. It's the index of the right side drawn, len(rights)
// where none fits.
func (p *Page) Header(left []ink.Span, rights ...[]ink.Span) int {
	return p.s.header(left, rights...)
}

// TitleRoom is the room a header's left side has after terrace's name,
// beside right, the least its right side draws.
func (p *Page) TitleRoom(right ...ink.Span) int { return p.s.titleRoom(right...) }

// Groups lays out groups parted by a faint " · " from column x, a group
// that won't fit starting the next line under the first, and moves to the
// row after them.
func (p *Page) Groups(x int, groups [][]ink.Span, opts ...GroupsOption) {
	p.s.groups(x, groups, opts...)
}

// Write writes rows laid out elsewhere from the page's row down, and moves
// to the row after them.
func (p *Page) Write(rows []ink.Row) {
	for _, r := range rows {
		*p.s.line() = r
		p.s.next()
	}
}

// Rows are the rows laid out, to the row the page is on.
func (p *Page) Rows() []ink.Row { return p.s.done() }
