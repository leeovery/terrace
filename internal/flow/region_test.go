package flow_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
)

func rows(texts ...string) []ink.Row {
	out := make([]ink.Row, len(texts))
	for i, text := range texts {
		out[i].Put(0, text, ink.Plain)
	}
	return out
}

// The escapes the live region writes: a frame begun and ended as one
// synchronized update, a line's rest erased, and what's below the frame
// erased.
const (
	begun  = "\x1b[?2026h"
	synced = "\x1b[?2026l"
	el     = "\x1b[K"
	ed     = "\x1b[J"
)

// The live region's writes, by their exact bytes (design/terminal-ui.md,
// "The redraw"): each frame one synchronized update; the cursor hidden
// before the first block; each redraw up the block's height, each line
// written over the one there and the rest of it erased after, never
// before, so no line is seen blank, what's left below erased last; the
// same block, nothing settled, not written at all, but on a terminal
// resized; a terminal narrowed between redraws counted as it wrapped the
// block; and the cursor shown again once no block is drawn, as a terminal
// too narrow for one has none, leaving Close nothing to put back.
func TestTheLiveRegionWritesItsRedrawsByTheirBytes(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	cols := 20
	r := flow.NewRegion(&out, ink.None, func() int { return cols })
	steps := []struct {
		name          string
		settled, live []ink.Row
		cols          int
		want          string
	}{
		{"nothing settled and no block: nothing written", nil, nil, 20, ""},
		{"rows that settle before any block, the cursor left shown", rows(" header"), nil, 20, begun + " header" + el + "\n" + synced},
		{"the first block, the cursor hidden first", nil, rows(" 1 of 2", " keys"), 20,
			begun + "\x1b[?25l 1 of 2" + el + "\n keys" + el + "\n" + synced},
		{"a row settled, the block written over below it", rows(" ✓ vpc"), rows(" 2 of 2", " keys"), 20,
			begun + "\r\x1b[2A ✓ vpc" + el + "\n 2 of 2" + el + "\n keys" + el + "\n" + ed + synced},
		{"the same block again, nothing settled: nothing written", nil, rows(" 2 of 2", " keys"), 20, ""},
		{"the same block on a terminal resized, written again", nil, rows(" 2 of 2", " keys"), 30,
			begun + "\r\x1b[2A 2 of 2" + el + "\n keys" + el + "\n" + ed + synced},
		{"a block a row shorter, what's left of the last erased below it", nil, rows(" keys"), 30,
			begun + "\r\x1b[2A keys" + el + "\n" + ed + synced},
		{"a wide block", nil, rows(" "+strings.Repeat("x", 18), " keys"), 20,
			begun + "\r\x1b[1A " + strings.Repeat("x", 18) + el + "\n keys" + el + "\n" + ed + synced},
		{"the terminal narrowed, its wide row wrapped onto two", nil, rows(" keys"), 10,
			begun + "\r\x1b[3A keys" + el + "\n" + ed + synced},
		{"a settled row as wide as the terminal, nothing erased after it", rows(strings.Repeat("y", 10)), rows(" keys"), 10,
			begun + "\r\x1b[1A" + strings.Repeat("y", 10) + "\n keys" + el + "\n" + ed + synced},
		{"the block cleared to the rows that settle, the cursor shown", rows(" detached"), nil, 10,
			begun + "\r\x1b[1A\x1b[?25h detached" + el + "\n" + ed + synced},
		{"no block again on a terminal resized: nothing written", nil, nil, 30, ""},
	}
	for _, step := range steps {
		out.Reset()
		cols = step.cols
		if err := r.Draw(step.settled, step.live); err != nil {
			t.Fatal(err)
		}
		if got := out.String(); got != step.want {
			t.Errorf("%s: wrote %q, want %q", step.name, got, step.want)
		}
	}
	out.Reset()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "" {
		t.Errorf("Close wrote %q, want nothing: no block up, the cursor shown", got)
	}
}

// Close with a block still up erases it before it shows the cursor: every
// exit leaves the terminal as it was.
func TestClosingTheLiveRegionErasesItsBlock(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	r := flow.NewRegion(&out, ink.None, fixed(40))
	if err := r.Draw(nil, rows(" progress", " running", "", " keys")); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "\r\x1b[4A\x1b[J\x1b[?25h"; got != want {
		t.Errorf("Close wrote %q, want %q", got, want)
	}
	out.Reset()
	if err := r.Close(); err != nil || out.Len() > 0 {
		t.Errorf("a second Close wrote %q (%v), want nothing", out.String(), err)
	}
}

// halfWriter takes its first whole writes whole, then the first n bytes
// of the next and fails it, as a terminal gone mid-frame does, then takes
// every write whole.
type halfWriter struct {
	out    bytes.Buffer
	whole  int
	n      int
	writes int
}

func (w *halfWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes != w.whole+1 {
		return w.out.Write(p)
	}
	n, _ := w.out.Write(p[:w.n])
	return n, errors.New("the terminal went away")
}

// A frame whose write failed part of the way has its synchronized update
// ended as the region closes, so the terminal paints again, the block
// drawn before it erased, and the cursor shown where any frame's write
// hid it; one that failed before writing anything has none to end.
func TestClosingEndsAFramesHalfWrittenUpdate(t *testing.T) {
	t.Parallel()
	const hide, show = "\x1b[?25l", "\x1b[?25h"
	tests := []struct {
		name    string
		whole   int
		written int
		closes  string
	}{
		{"part of a frame written", 0, len(begun) + 3, synced},
		{"nothing written", 0, 0, ""},
		{"a frame written past hiding the cursor", 0, len(begun) + len(hide) + 2, synced + show},
		{"a frame drawn, then part of the next", 1, len(begun) + 3, synced + "\r\x1b[1A" + ed + show},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out := &halfWriter{whole: tt.whole, n: tt.written}
			r := flow.NewRegion(out, ink.None, fixed(40))
			for range tt.whole {
				if err := r.Draw(rows(" settled"), rows(" keys")); err != nil {
					t.Fatal(err)
				}
			}
			if err := r.Draw(rows(" settled"), rows(" keys")); err == nil {
				t.Fatal("the frame's write failed, and Draw returned no error")
			}
			out.out.Reset()
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if got := out.out.String(); got != tt.closes {
				t.Errorf("Close wrote %q, want %q", got, tt.closes)
			}
		})
	}
}

// A block row wider than the terminal is cut short of its last column, so
// it never wraps and the block's height stays its line count.
func TestTheLiveRegionCutsABlockRowToTheTerminal(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	r := flow.NewRegion(&out, ink.None, fixed(10))
	if err := r.Draw(nil, rows(" "+strings.Repeat("x", 15), " keys")); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), begun+"\x1b[?25l "+strings.Repeat("x", 8)+el+"\n keys"+el+"\n"+synced; got != want {
		t.Errorf("Draw wrote %q, want %q", got, want)
	}
	out.Reset()
	if err := r.Draw(nil, rows(" keys")); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.HasPrefix(got, begun+"\r\x1b[2A") {
		t.Errorf("the redraw wrote %q, want it up the block's two rows", got)
	}
}

// Without a live region the rows that settle print once each, and the
// block never: plain output has no escape anywhere (8.4.3).
func TestLinesWriteTheRowsThatSettleAlone(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	l := flow.NewLines(&out, ink.None)
	var r ink.Row
	r.Put(1, "✓", ink.GreenPen)
	r.Put(3, "platform/vpc", ink.Bold)
	if err := l.Draw([]ink.Row{r}, rows(" 1 of 2", " keys")); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), " ✓ platform/vpc\n"; got != want {
		t.Errorf("wrote %q, want %q", got, want)
	}
}

// A frame that failed part of the way leaves its synchronized update open,
// so the next frame is written whatever it draws, its end with it: one
// that repeats the last block, settling nothing, still ends the update. A
// write that then fails before writing anything leaves it open, for Close
// to end.
func TestAFrameAfterAHalfWrittenOneEndsItsUpdate(t *testing.T) {
	t.Parallel()
	out := &halfWriter{whole: 1, n: len(begun) + 3}
	r := flow.NewRegion(out, ink.None, fixed(40))
	if err := r.Draw(nil, rows(" keys")); err != nil {
		t.Fatal(err)
	}
	if err := r.Draw(rows(" settled"), rows(" keys")); err == nil {
		t.Fatal("the frame's write failed, and Draw returned no error")
	}
	out.out.Reset()
	if err := r.Draw(nil, rows(" keys")); err != nil {
		t.Fatal(err)
	}
	if got := out.out.String(); !strings.HasSuffix(got, synced) {
		t.Errorf("the frame after the half-written one wrote %q, want it written through its update's end", got)
	}

	failed := &halfWriter{n: len(begun) + 3}
	r = flow.NewRegion(failed, ink.None, fixed(40))
	if err := r.Draw(rows(" settled"), rows(" keys")); err == nil {
		t.Fatal("the frame's write failed, and Draw returned no error")
	}
	failed.n, failed.writes = 0, 0
	if err := r.Draw(rows(" settled"), rows(" keys")); err == nil {
		t.Fatal("the frame's write failed, and Draw returned no error")
	}
	failed.out.Reset()
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if got := failed.out.String(); !strings.HasPrefix(got, synced) {
		t.Errorf("Close after a half-written frame, then one that wrote nothing, wrote %q, want the update ended", got)
	}
}
