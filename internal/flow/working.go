package flow

import (
	"cmp"
	"context"
	"strconv"
	"time"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/terminal"
)

// Doing is what a command is doing before what it prints is ready, as
// the line under its header says it: a verb, and the parts of its work
// still under way, in the order they come.
type Doing struct {
	Verb  string
	Parts []Part
}

// Part is a part of a command's work as the working line names it: in
// full, and shorter, its count left out, where it has a count to leave.
type Part struct {
	Name, Short string
}

// row lays d out on the sheet's row at the spinner's frame, elapsed into
// the work (design/terminal-ui.md, "The working line"): the spinner in the
// accent at column 1, the verb from column 3, then each part still under
// way, faint, after a faint " · "; and from a second on, the time elapsed,
// faint, at the right edge. Where the parts don't fit, their counts give
// way first, then the parts from the end, as "· and 2 more"; a verb wider
// than the line is cut.
func (d Doing) row(s *sheet, frame int, elapsed time.Duration) {
	row := s.line()
	sp := Spin(frame)
	row.Put(1, sp.Text, sp.Pen)
	end := s.f.end()
	if elapsed >= time.Second {
		took := Elapsed(elapsed)
		row.Right(end, ink.S(took, ink.Faint))
		end -= ink.Width(took) + 2
	}
	x := row.Put(3, ink.Cut(d.Verb, end-3), ink.Plain)
	row.Run(x, partsWithin(d.Parts, end-x)...)
	s.next()
}

// partsWithin are parts as the working line lists them in room cells:
// each in full after a faint " · ", where they all fit; else each short,
// as many as fit from the first, then how many more there are; none where
// not even that fits.
func partsWithin(parts []Part, room int) []ink.Span {
	full, short := make([]string, len(parts)), make([]string, len(parts))
	for i, p := range parts {
		full[i], short[i] = p.Name, cmp.Or(p.Short, p.Name)
	}
	if spans := listed(full, len(full)); ink.SpansWidth(spans) <= room {
		return spans
	}
	for n := len(short); n >= 0; n-- {
		if spans := listed(short, n); ink.SpansWidth(spans) <= room {
			return spans
		}
	}
	return nil
}

// listed are the first n of names, each after a faint " · ", then how many
// more there are.
func listed(names []string, n int) []ink.Span {
	spans := make([]ink.Span, 0, 2*n+2)
	for _, name := range names[:n] {
		spans = append(spans, sep, ink.S(name, ink.Faint))
	}
	if n < len(names) {
		spans = append(spans, sep, ink.S("and "+strconv.Itoa(len(names)-n)+" more", ink.Faint))
	}
	return spans
}

// Working draws a command's header and, under it, what the command is
// doing, from the spinner's first frame until its context ends (decision
// 85): a live block, redrawn in place at each frame, and left drawn as it
// ends, for what the command prints next to settle over, so none of it
// stays in the scrollback. Where the terminal has no room for a block, it
// draws none, and turns on, so it draws once the terminal has room. Ctrl-Z
// erases the block, the cursor shown, before the process stops, and once
// it's continued the block is drawn again. Where keys are read, Ctrl-C
// interrupts the work, which then ends.
type Working struct {
	Out Output
	// Screen is the terminal's size now, read again at every frame.
	Screen   func() Screen
	Now      func() time.Time
	Keyboard Keyboard
	// Header is the command's header as it's known before its work is
	// done: what it prints settles it, whole, once it is.
	Header func(width int) []ink.Row
	// Doing is what the command is doing now, read at every frame.
	Doing func() Doing
	// Interrupt interrupts the work, as a Ctrl-C read as a key asks; nil
	// where it's read as an interrupt, keys unread.
	Interrupt func()
}

// Run draws until ctx ends, and reports whether it drew a block. A write
// that fails ends it, its error the write's; so does a terminal that hung
// up while the process was stopped. A panic shows the cursor before it
// goes on.
func (w *Working) Run(ctx context.Context) (drew bool, err error) {
	defer func() {
		if p := recover(); p != nil {
			_ = w.Out.Close() // the panic is what's told
			panic(p)
		}
	}()
	since := w.Now()
	tick := time.NewTicker(SpinnerFrame)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return drew, nil
		case k := <-w.Keyboard.Keys:
			if k.Kind == terminal.KeyCtrlC && w.Interrupt != nil {
				w.Interrupt()
			}
			continue
		case <-w.Keyboard.Stops:
			if err := suspend(w.Out, w.Keyboard); err != nil {
				return drew, err
			}
		case <-tick.C:
			if _, err := w.Keyboard.back(); err != nil {
				return drew, err
			}
		}
		block := w.block(since)
		if err := w.Out.Draw(nil, block); err != nil {
			return drew, err
		}
		drew = drew || len(block) > 0
	}
}

// block is the header, a blank row and the working line as they stand
// now, the work begun at since; none where the terminal has no room.
func (w *Working) block(since time.Time) []ink.Row {
	screen := w.Screen()
	if !w.Out.Live() || !screen.Roomy() {
		return nil
	}
	now := w.Now()
	s := newSheet(formAt(screen.Width))
	for _, r := range w.Header(screen.Width) {
		*s.line() = r
		s.next()
	}
	s.gap(1)
	w.Doing().row(s, FrameAt(now), now.Sub(since))
	rows := s.done()
	if limit := screen.cap(); len(rows) > limit {
		rows = rows[len(rows)-limit:]
	}
	return rows
}
