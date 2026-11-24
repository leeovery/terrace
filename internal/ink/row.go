package ink

import "strings"

// Span is text in one pen.
type Span struct {
	Text string
	Pen  Pen
}

// S is text in pen p, as a span.
func S(text string, p Pen) Span { return Span{Text: text, Pen: p} }

// SpansWidth is how many cells spans take.
func SpansWidth(spans []Span) int {
	n := 0
	for _, s := range spans {
		n += Width(s.Text)
	}
	return n
}

// CutSpans is spans in at most n cells, the last one that doesn't fit cut
// and the rest left off, the cut always marked by an ellipsis: a span that
// would fit whole before spans left off gives up a cell for it.
func CutSpans(spans []Span, n int) []Span {
	if SpansWidth(spans) <= n {
		return spans
	}
	var out []Span
	used := 0
	for _, s := range spans {
		w := Width(s.Text)
		if used+w <= n-1 {
			out = append(out, s)
			used += w
			continue
		}
		if n-used >= 1 {
			out = append(out, Span{Text: cut(s.Text, n-used), Pen: s.Pen})
		}
		break
	}
	return out
}

// Row is one line of a view as cells, written at the columns a layout
// gives, as a terminal's row takes them. Cells never written are blank in
// the plain ink.
type Row struct {
	cells []cell
}

type cell struct {
	glyph string
	pen   Pen
	// rest marks the second cell of a wide glyph, which shows no glyph of
	// its own.
	rest bool
}

// Put writes text in pen p from column x, and is the column after it.
func (r *Row) Put(x int, text string, p Pen) int {
	for g := range graphemes(text) {
		if g.width == 0 {
			continue
		}
		if x < 0 {
			x += g.width
			continue
		}
		r.grow(x + g.width)
		r.cells[x] = cell{glyph: g.text, pen: p}
		if g.width == 2 {
			r.cells[x+1] = cell{pen: p, rest: true}
		}
		x += g.width
	}
	return x
}

// Run writes spans from column x, left to right, and is the column after
// them.
func (r *Row) Run(x int, spans ...Span) int {
	for _, s := range spans {
		x = r.Put(x, s.Text, s.Pen)
	}
	return x
}

// Right writes spans to end at column end, which they don't reach.
func (r *Row) Right(end int, spans ...Span) {
	r.Run(end-SpansWidth(spans), spans...)
}

// Paste writes from's cells on the row from column x, as from has them,
// its blank cells too: a row laid out at its own columns, set in a wider
// one.
func (r *Row) Paste(x int, from Row) {
	if len(from.cells) == 0 {
		return
	}
	r.grow(x + len(from.cells))
	copy(r.cells[x:], from.cells)
}

// Embolden draws the cells from column from to column to, which it
// doesn't reach, bold: the name on the cursor's row.
func (r *Row) Embolden(from, to int) {
	for x := max(from, 0); x < min(to, len(r.cells)); x++ {
		r.cells[x].pen.Bold = true
	}
}

// Band puts the cursor row's band behind the cells from column from to
// column to, which it doesn't reach, their glyphs and pens kept.
func (r *Row) Band(from, to int) {
	if to <= from {
		return
	}
	r.grow(to)
	for x := max(from, 0); x < to; x++ {
		r.cells[x].pen.Band = true
	}
}

// Width is the column after the row's last cell that isn't blank.
func (r *Row) Width() int {
	end := len(r.cells)
	for end > 0 && r.cells[end-1].blank() {
		end--
	}
	return end
}

// Cut is the row in its first n cells, a wide glyph that would straddle
// the edge left out whole.
func (r *Row) Cut(n int) Row {
	n = max(min(n, len(r.cells)), 0)
	if n > 0 && n < len(r.cells) && r.cells[n].rest {
		n--
	}
	return Row{cells: r.cells[:n:n]}
}

// Text is the row's glyphs, its trailing blanks left off.
func (r *Row) Text() string {
	var b strings.Builder
	for _, c := range r.cells[:r.Width()] {
		if !c.rest {
			b.WriteString(c.show())
		}
	}
	return b.String()
}

// Encode is the row as a terminal draws it in pal: its glyphs, each run of
// one pen set by its SGR and reset after, its trailing blanks left off.
func (r *Row) Encode(pal Palette) string {
	var b strings.Builder
	pen := Plain
	for _, c := range r.cells[:r.Width()] {
		if c.rest {
			continue
		}
		if c.pen = pal.shown(c.pen); c.pen != pen {
			if pen != Plain {
				b.WriteString(pal.Reset())
			}
			b.WriteString(pal.SGR(c.pen))
			pen = c.pen
		}
		b.WriteString(c.show())
	}
	if pen != Plain {
		b.WriteString(pal.Reset())
	}
	return b.String()
}

func (r *Row) grow(n int) {
	for len(r.cells) < n {
		r.cells = append(r.cells, cell{})
	}
}

func (c cell) show() string {
	if c.glyph == "" {
		return " "
	}
	return c.glyph
}

func (c cell) blank() bool {
	return !c.rest && (c.glyph == "" || c.glyph == " ") && !c.pen.Reverse && !c.pen.Band
}
