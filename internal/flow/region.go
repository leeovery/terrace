package flow

import (
	"io"
	"strconv"
	"strings"
	"sync"

	"github.com/leeovery/terrace/internal/ink"
)

// Output is where a view's rows are written: the rows that settle, and
// the live block as it stands.
type Output interface {
	// Draw writes rows that settle, then the block in place of the last.
	Draw(settled, block []ink.Row) error
	// Live reports whether it draws a live block at all.
	Live() bool
	// Close leaves the terminal as it was: the block erased, the cursor
	// shown.
	Close() error
}

// The escapes a live region writes: up a count, the erase from the cursor
// down, and the cursor hidden and shown.
const (
	eraseDown  = "\x1b[J"
	hideCursor = "\x1b[?25l"
	showCursor = "\x1b[?25h"
)

// Region writes a view to a terminal with its live block: the rows that
// settle print once into the terminal's flow, and the block at the foot
// redraws in place, the cursor moved up its height, the screen erased
// below, and the block drawn again. That's the only movement up. The
// cursor is hidden while a block is drawn and shown again once none is. A
// draw is one write, the record of the block it drew kept with it under
// one lock. A draw that would write the block it drew last over itself,
// on a terminal as wide, settling nothing, writes nothing: a question
// that stands still doesn't flicker.
type Region struct {
	mu  sync.Mutex // guards every field: a draw writes and records under one hold
	out io.Writer
	pal ink.Palette
	// cols is the terminal's width now, zero where it gives none.
	cols func() int
	// drawn is the width of each row of the last block, as laid out.
	drawn  []int
	hidden bool
	// last is the last block as written, on a terminal lastCols wide.
	last     string
	lastCols int
}

// NewRegion is a live region writing to out in pal, on a terminal cols
// wide now.
func NewRegion(out io.Writer, pal ink.Palette, cols func() int) *Region {
	return &Region{out: out, pal: pal, cols: cols}
}

// Draw erases the last block, writes the rows that settle, and draws the
// block below them.
func (r *Region) Draw(settled, block []ink.Row) error {
	var b, drawing strings.Builder
	r.mu.Lock()
	defer r.mu.Unlock()
	block = r.fitted(block)
	writeRows(&drawing, block, r.pal)
	cols := r.cols()
	if len(settled) == 0 && len(block) > 0 && drawing.String() == r.last && cols == r.lastCols {
		return nil
	}
	b.WriteString(erase(r.height()))
	switch {
	case len(block) > 0 && !r.hidden:
		b.WriteString(hideCursor)
	case len(block) == 0 && r.hidden:
		b.WriteString(showCursor)
	}
	writeRows(&b, settled, r.pal)
	b.WriteString(drawing.String())
	if _, err := io.WriteString(r.out, b.String()); err != nil {
		return err
	}
	r.last, r.lastCols = drawing.String(), cols
	r.drawn = r.drawn[:0]
	for i := range block {
		r.drawn = append(r.drawn, block[i].Width())
	}
	r.hidden = len(block) > 0
	return nil
}

// Live reports that a region draws a live block.
func (*Region) Live() bool { return true }

// Close erases the block and shows the cursor where it hid it.
func (r *Region) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := erase(r.height())
	if r.hidden {
		out += showCursor
	}
	r.drawn, r.hidden, r.last = nil, false, ""
	if out == "" {
		return nil
	}
	_, err := io.WriteString(r.out, out)
	return err
}

// fitted is block with each row cut short of the terminal's last column,
// so the block takes a row of the terminal a row, and its height is its
// line count; the layout already keeps every row to it.
func (r *Region) fitted(block []ink.Row) []ink.Row {
	cols := r.cols()
	if cols <= 0 {
		return block
	}
	out := make([]ink.Row, len(block))
	for i := range block {
		out[i] = block[i].Cut(cols - 1)
	}
	return out
}

// height is how many of the terminal's rows the last block takes now: a
// terminal narrowed since it was drawn has wrapped each row wider than it
// onto the rows below.
func (r *Region) height() int {
	cols := r.cols()
	n := 0
	for _, w := range r.drawn {
		n++
		if cols > 0 && w > cols {
			n += (w - 1) / cols
		}
	}
	return n
}

// erase moves up over a block n rows tall and erases from there down,
// nothing where there's none.
func erase(n int) string {
	if n == 0 {
		return ""
	}
	return "\r\x1b[" + strconv.Itoa(n) + "A" + eraseDown
}

func writeRows(b *strings.Builder, rows []ink.Row, pal ink.Palette) {
	for _, row := range rows {
		b.WriteString(row.Encode(pal))
		b.WriteByte('\n')
	}
}

// Lines writes a view's rows as they settle, with no live block: to a
// terminal too narrow, too short or too dumb for one, in colour, or as
// plain text where output isn't a terminal, with no escape anywhere.
type Lines struct {
	mu  sync.Mutex // guards out: rows are written one draw at a time
	out io.Writer
	pal ink.Palette
}

// NewLines writes rows to out in pal.
func NewLines(out io.Writer, pal ink.Palette) *Lines { return &Lines{out: out, pal: pal} }

// Draw writes the rows that settle; there's no block.
func (l *Lines) Draw(settled, _ []ink.Row) error {
	if len(settled) == 0 {
		return nil
	}
	var b strings.Builder
	writeRows(&b, settled, l.pal)
	l.mu.Lock()
	defer l.mu.Unlock()
	_, err := io.WriteString(l.out, b.String())
	return err
}

// Live reports that rows alone draw no block.
func (*Lines) Live() bool { return false }

// Close has nothing to put back.
func (*Lines) Close() error { return nil }
