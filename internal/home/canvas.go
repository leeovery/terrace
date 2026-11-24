package home

import (
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/screen"
)

// canvas is a full screen of rows a view draws on, its width and height
// the terminal's: what's drawn past its foot is dropped.
type canvas struct {
	rows []ink.Row
	w, h int
}

func newCanvas(size screen.Size) *canvas {
	return &canvas{rows: make([]ink.Row, size.Rows), w: size.Cols, h: size.Rows}
}

// end is the column a line's text stops before: the last is left blank.
func (c *canvas) end() int { return c.w - 1 }

// row is row y, nil past the foot.
func (c *canvas) row(y int) *ink.Row {
	if y < 0 || y >= c.h {
		return nil
	}
	return &c.rows[y]
}

// run writes spans on row y from column x.
func (c *canvas) run(x, y int, spans ...ink.Span) {
	if r := c.row(y); r != nil {
		r.Run(x, spans...)
	}
}

// put writes text in pen on row y from column x.
func (c *canvas) put(x, y int, text string, pen ink.Pen) {
	c.run(x, y, ink.S(text, pen))
}

// right writes spans on row y to end before column end.
func (c *canvas) right(end, y int, spans ...ink.Span) {
	if r := c.row(y); r != nil {
		r.Right(end, spans...)
	}
}

// rule draws a column's faint rule at column x from row top, n rows.
func (c *canvas) rule(x, top, n int) {
	for y := top; y < top+n; y++ {
		c.put(x, y, "│", ink.Faint)
	}
}

// cursor marks row y as the cursor's: ▌ in the accent at column x, the
// band behind the row from x to end, which it doesn't reach; and reports
// whether the canvas has the row.
func (c *canvas) cursor(x, end, y int) bool {
	r := c.row(y)
	if r == nil {
		return false
	}
	r.Put(x, "▌", ink.AccentBold)
	r.Band(x, end)
	return true
}
