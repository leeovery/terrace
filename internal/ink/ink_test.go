package ink_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// The accent is #62A3FB on a dark background and #296BBD on a light one,
// at each depth a terminal shows; the statuses are the terminal's own
// green, yellow and red; NO_COLOR writes nothing at all (8.3.1 to 8.3.4).
func TestAPaletteWritesEachPenAsItsTerminalShowsIt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		pal  ink.Palette
		pen  ink.Pen
		want string
	}{
		{"the accent, 24-bit, dark", ink.Palette{Depth: ink.DepthTrue, Shade: ink.ShadeDark}, ink.AccentPen, "\x1b[0;38;2;98;163;251m"},
		{"the accent, 24-bit, light", ink.Palette{Depth: ink.DepthTrue, Shade: ink.ShadeLight}, ink.AccentPen, "\x1b[0;38;2;41;107;189m"},
		{"the accent, 256 colours, dark", ink.Palette{Depth: ink.Depth256, Shade: ink.ShadeDark}, ink.AccentPen, "\x1b[0;38;5;75m"},
		{"the accent, 256 colours, light", ink.Palette{Depth: ink.Depth256, Shade: ink.ShadeLight}, ink.AccentPen, "\x1b[0;38;5;25m"},
		{"the accent, 16 colours", ink.Palette{Depth: ink.Depth16}, ink.AccentPen, "\x1b[0;34m"},
		{"the accent bold", ink.Palette{Depth: ink.DepthTrue}, ink.AccentBold, "\x1b[0;1;38;2;98;163;251m"},
		{"green", ink.Palette{Depth: ink.DepthTrue}, ink.GreenPen, "\x1b[0;32m"},
		{"yellow bold", ink.Palette{Depth: ink.Depth256}, ink.YellowBold, "\x1b[0;1;33m"},
		{"red bold", ink.Palette{Depth: ink.Depth16}, ink.RedBold, "\x1b[0;1;31m"},
		{"cyan", ink.Palette{Depth: ink.Depth16}, ink.CyanPen, "\x1b[0;36m"},
		{"faint", ink.Palette{Depth: ink.Depth16}, ink.Faint, "\x1b[0;2m"},
		{"reversed", ink.Palette{Depth: ink.Depth16}, ink.Pen{Reverse: true}, "\x1b[0;7m"},
		{"plain ink", ink.Palette{Depth: ink.DepthTrue}, ink.Plain, ""},
		{"colour off", ink.None, ink.RedBold, ""},
		{"colour off, faint", ink.None, ink.Faint, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.pal.SGR(tt.pen); got != tt.want {
				t.Errorf("SGR(%+v) = %q, want %q", tt.pen, got, tt.want)
			}
		})
	}
}

func TestResetIsNothingWithColourOff(t *testing.T) {
	t.Parallel()
	if got := ink.None.Reset(); got != "" {
		t.Errorf("None.Reset() = %q, want none", got)
	}
	if got := (ink.Palette{Depth: ink.Depth16}).Reset(); got != "\x1b[0m" {
		t.Errorf("Reset() = %q, want \\x1b[0m", got)
	}
}

// A row is cells: what's put on it lands at its column, a wide glyph takes
// two, and it's written as runs of one pen each, its trailing blanks left
// off.
func TestARowIsWrittenAsRunsOfOnePen(t *testing.T) {
	t.Parallel()
	var r ink.Row
	r.Put(1, "✓", ink.GreenPen)
	r.Put(3, "api/✨", ink.Bold)
	r.Right(20, ink.S("4.1s", ink.Faint))

	if got, want := r.Text(), " ✓ api/✨       4.1s"; got != want {
		t.Errorf("Text() = %q, want %q", got, want)
	}
	if got := r.Width(); got != 20 {
		t.Errorf("Width() = %d, want 20", got)
	}
	pal := ink.Palette{Depth: ink.Depth16}
	want := " \x1b[0;32m✓\x1b[0m \x1b[0;1mapi/✨\x1b[0m       \x1b[0;2m4.1s\x1b[0m"
	if got := r.Encode(pal); got != want {
		t.Errorf("Encode() = %q, want %q", got, want)
	}
	if got := r.Encode(ink.None); got != r.Text() {
		t.Errorf("Encode(None) = %q, want its text alone, %q", got, r.Text())
	}
}

// A row cut keeps its first n cells, and leaves a wide glyph that would
// straddle the edge out whole.
func TestARowCutKeepsItsFirstCells(t *testing.T) {
	t.Parallel()
	var r ink.Row
	r.Put(0, "ab✨cd", ink.Bold)
	tests := []struct {
		n    int
		want string
	}{{0, ""}, {2, "ab"}, {3, "ab"}, {4, "ab✨"}, {6, "ab✨cd"}, {10, "ab✨cd"}}
	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			t.Parallel()
			cut := r.Cut(tt.n)
			if got := cut.Text(); got != tt.want {
				t.Errorf("Cut(%d) = %q, want %q", tt.n, got, tt.want)
			}
		})
	}
	if got := r.Text(); got != "ab✨cd" {
		t.Errorf("the row cut reads %q after, want it as it was", got)
	}
}

// Text written from left of a row's first cell keeps the part that lands
// in it, as Right does with spans wider than the room before end: nothing
// is written before column 0.
func TestARowTakesTextFromLeftOfItsStart(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		write func(r *ink.Row)
		want  string
	}{
		{"Put from -2", func(r *ink.Row) { r.Put(-2, "abcde", ink.Plain) }, "cde"},
		{"Put wholly left of it", func(r *ink.Row) { r.Put(-9, "abc", ink.Plain) }, ""},
		{"Right wider than its end", func(r *ink.Row) { r.Right(3, ink.S("abcde", ink.Plain)) }, "cde"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var r ink.Row
			tt.write(&r)
			if got := r.Text(); got != tt.want {
				t.Errorf("the row reads %q, want %q", got, tt.want)
			}
		})
	}
}
