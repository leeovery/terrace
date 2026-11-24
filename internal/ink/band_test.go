package ink_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/ink"
)

// The cursor's band is the accent mixed 22% into the background the
// terminal answered: in 24-bit, as the nearest xterm-256 colour at 256,
// and not at all below 256 or with colour off (design/terminal-ui.md,
// "The band").
func TestTheBandIsTheAccentMixedIntoTheBackground(t *testing.T) {
	t.Parallel()
	nordfox, dayfox := ink.RGB{R: 0x2E, G: 0x34, B: 0x40}, ink.RGB{R: 0xF6, G: 0xF2, B: 0xEE}
	band := ink.Pen{Band: true}
	tests := []struct {
		name string
		pal  ink.Palette
		pen  ink.Pen
		want string
	}{
		{"on Nordfox, 24-bit", ink.Palette{Depth: ink.DepthTrue}.WithBand(nordfox), band, "\x1b[0;48;2;57;76;105m"},
		{"on Dayfox, 24-bit", ink.Palette{Depth: ink.DepthTrue, Shade: ink.ShadeLight}.WithBand(dayfox), band, "\x1b[0;48;2;201;212;227m"},
		{"on Nordfox, 256 colours", ink.Palette{Depth: ink.Depth256}.WithBand(nordfox), band, "\x1b[0;48;5;239m"},
		{"behind the accent bold", ink.Palette{Depth: ink.DepthTrue}.WithBand(nordfox), ink.Pen{FG: ink.Accent, Bold: true, Band: true}, "\x1b[0;1;38;2;98;163;251;48;2;57;76;105m"},
		{"16 colours", ink.Palette{Depth: ink.Depth16}.WithBand(nordfox), band, ""},
		{"colour off", ink.None.WithBand(nordfox), band, ""},
		{"no background answered", ink.Palette{Depth: ink.DepthTrue}, ink.Pen{Bold: true, Band: true}, "\x1b[0;1m"},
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

// A row's band lies behind its glyphs, blank cells included, so the row is
// as wide as its band; a palette with no band draws it as no pen at all.
func TestARowsBandLiesBehindItsCells(t *testing.T) {
	t.Parallel()
	var r ink.Row
	r.Put(1, "▌", ink.AccentBold)
	r.Put(3, "ab", ink.Plain)
	r.Band(1, 7)

	if got := r.Width(); got != 7 {
		t.Errorf("Width() = %d, want 7, the band's end", got)
	}
	banded := ink.Palette{Depth: ink.DepthTrue}.WithBand(ink.RGB{R: 0x2E, G: 0x34, B: 0x40})
	bg := "48;2;57;76;105m"
	want := " \x1b[0;1;38;2;98;163;251;" + bg + "▌\x1b[0m\x1b[0;" + bg + " ab  \x1b[0m"
	if got := r.Encode(banded); got != want {
		t.Errorf("Encode(banded) = %q, want %q", got, want)
	}
	if got, want := r.Encode(ink.Palette{Depth: ink.DepthTrue}), " \x1b[0;1;38;2;98;163;251m▌\x1b[0m ab  "; got != want {
		t.Errorf("Encode(no band) = %q, want %q", got, want)
	}
}
