package flow_test

import (
	"bytes"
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

// The live region's writes, by their exact bytes (design/terminal-ui.md,
// "The redraw"): the cursor hidden before the first block; each redraw up
// the block's height, erased below, and drawn again under the rows that
// settle; the same block, nothing settled, not written at all, but on a
// terminal resized; a terminal narrowed between redraws counted as it
// wrapped the block; and the cursor shown again once no block is drawn, as
// a terminal too narrow for one has none, leaving Close nothing to put
// back.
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
		{"rows that settle before any block, the cursor left shown", rows(" header"), nil, 20, " header\n"},
		{"the first block, the cursor hidden first", nil, rows(" 1 of 2", " keys"), 20, "\x1b[?25l 1 of 2\n keys\n"},
		{"a row settled, the block drawn again below it", rows(" ✓ vpc"), rows(" 2 of 2", " keys"), 20, "\r\x1b[2A\x1b[J ✓ vpc\n 2 of 2\n keys\n"},
		{"the same block again, nothing settled: nothing written", nil, rows(" 2 of 2", " keys"), 20, ""},
		{"the same block on a terminal resized, drawn again", nil, rows(" 2 of 2", " keys"), 30, "\r\x1b[2A\x1b[J 2 of 2\n keys\n"},
		{"a wide block", nil, rows(" "+strings.Repeat("x", 18), " keys"), 20, "\r\x1b[2A\x1b[J " + strings.Repeat("x", 18) + "\n keys\n"},
		{"the terminal narrowed, its wide row wrapped onto two", nil, rows(" keys"), 10, "\r\x1b[3A\x1b[J keys\n"},
		{"the block cleared to the rows that settle, the cursor shown", rows(" detached"), nil, 10, "\r\x1b[1A\x1b[J\x1b[?25h detached\n"},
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

// A block row wider than the terminal is cut short of its last column, so
// it never wraps and the block's height stays its line count.
func TestTheLiveRegionCutsABlockRowToTheTerminal(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	r := flow.NewRegion(&out, ink.None, fixed(10))
	if err := r.Draw(nil, rows(" "+strings.Repeat("x", 15), " keys")); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "\x1b[?25l "+strings.Repeat("x", 8)+"\n keys\n"; got != want {
		t.Errorf("Draw wrote %q, want %q", got, want)
	}
	out.Reset()
	if err := r.Draw(nil, rows(" keys")); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.HasPrefix(got, "\r\x1b[2A") {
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
