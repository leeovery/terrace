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

// The escapes a live region writes: up a count, the erase to the end of a
// line and from the cursor down, the cursor hidden and shown, and the
// synchronized update a frame is drawn inside, which a terminal paints
// whole or not at all.
const (
	eraseLine  = "\x1b[K"
	eraseDown  = "\x1b[J"
	hideCursor = "\x1b[?25l"
	showCursor = "\x1b[?25h"
	syncBegin  = "\x1b[?2026h"
	syncEnd    = "\x1b[?2026l"
)

// Region writes a view to a terminal with its live block: the rows that
// settle print once into the terminal's flow, and the block at the foot
// redraws in place (design/terminal-ui.md, "The redraw"). A frame moves the
// cursor up the last block's height and writes each line over the one
// there, then erases the rest of that line, never erasing first, so no
// line is ever seen blank; what's left of the last block below the new one
// is erased after. The whole frame is one synchronized update. That's the
// only movement up. The cursor is hidden while a block is drawn and shown
// again once none is. A draw is one write, the record of the block it drew
// kept with it under one lock. A draw that would write the block it drew
// last over itself, on a terminal as wide, settling nothing, writes
// nothing: a frame that stands still doesn't flicker. Nor does one that
// settles nothing where no block was drawn and none is.
type Region struct {
	mu  sync.Mutex // guards every field: a draw writes and records under one hold
	out io.Writer
	pal ink.Palette
	// cols is the terminal's width now, zero where it gives none.
	cols func() int
	// drawn is the width of each row of the last block, as laid out.
	drawn []int
	// hidden is whether the cursor is hidden: a frame written part of the
	// way hid or showed it where it wrote that far.
	hidden bool
	// syncing is whether a frame's write failed part of the way, its
	// synchronized update begun and never ended: the terminal paints
	// nothing more until it is.
	syncing bool
	// last is the last block as written, on a terminal lastCols wide.
	last     string
	lastCols int
}

// NewRegion is a live region writing to out in pal, on a terminal cols
// wide now.
func NewRegion(out io.Writer, pal ink.Palette, cols func() int) *Region {
	return &Region{out: out, pal: pal, cols: cols}
}

// Draw writes the rows that settle over the last block, and the block
// below them, as one frame.
func (r *Region) Draw(settled, block []ink.Row) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	cols := r.cols()
	block = r.fitted(block, cols)
	var drawing strings.Builder
	writeLines(&drawing, block, r.pal, cols)
	if !r.syncing && len(settled) == 0 && drawing.String() == r.last && (cols == r.lastCols || len(r.drawn) == 0) {
		return nil
	}
	var b strings.Builder
	height := r.height(cols)
	b.WriteString(syncBegin + up(height))
	hides := len(block) > 0
	switch {
	case hides && !r.hidden:
		b.WriteString(hideCursor)
	case !hides && r.hidden:
		b.WriteString(showCursor)
	}
	toggled := b.Len()
	writeLines(&b, settled, r.pal, cols)
	b.WriteString(drawing.String())
	if height > 0 {
		b.WriteString(eraseDown)
	}
	b.WriteString(syncEnd)
	n, err := io.WriteString(r.out, b.String())
	if n >= toggled {
		r.hidden = hides
	}
	if err != nil {
		r.syncing = r.syncing || n > 0
		return err
	}
	r.syncing = false
	r.last, r.lastCols = drawing.String(), cols
	r.drawn = r.drawn[:0]
	for i := range block {
		r.drawn = append(r.drawn, block[i].Width())
	}
	return nil
}

// Live reports that a region draws a live block.
func (*Region) Live() bool { return true }

// Close ends a synchronized update a failed write left begun, erases the
// block and shows the cursor where it hid it.
func (r *Region) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := ""
	if r.syncing {
		out = syncEnd
	}
	if h := r.height(r.cols()); h > 0 {
		out += up(h) + eraseDown
	}
	if r.hidden {
		out += showCursor
	}
	r.drawn, r.hidden, r.last, r.syncing = nil, false, "", false
	if out == "" {
		return nil
	}
	_, err := io.WriteString(r.out, out)
	return err
}

// fitted is block with each row cut short of the terminal's last column,
// so the block takes a row of the terminal a row, and its height is its
// line count; the layout already keeps every row to it.
func (r *Region) fitted(block []ink.Row, cols int) []ink.Row {
	if cols <= 0 {
		return block
	}
	out := make([]ink.Row, len(block))
	for i := range block {
		out[i] = block[i].Cut(cols - 1)
	}
	return out
}

// height is how many of the terminal's rows the last block takes on a
// terminal cols wide: one narrowed since it was drawn has wrapped each row
// wider than it onto the rows below.
func (r *Region) height(cols int) int {
	n := 0
	for _, w := range r.drawn {
		n++
		if cols > 0 && w > cols {
			n += (w - 1) / cols
		}
	}
	return n
}

// up moves the cursor to the start of the line n rows up, nothing where n
// is none.
func up(n int) string {
	if n == 0 {
		return ""
	}
	return "\r\x1b[" + strconv.Itoa(n) + "A"
}

// writeLines writes rows as lines over what a terminal cols wide shows:
// each row, then the rest of its line erased, then a newline. A row that
// fills its last line to the terminal's last column erases nothing: a
// terminal waiting there to wrap would erase that column.
func writeLines(b *strings.Builder, rows []ink.Row, pal ink.Palette, cols int) {
	for _, row := range rows {
		b.WriteString(row.Encode(pal))
		if w := row.Width(); cols <= 0 || w == 0 || w%cols != 0 {
			b.WriteString(eraseLine)
		}
		b.WriteByte('\n')
	}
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
