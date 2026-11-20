package ink_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/ink"
)

func env(vars map[string]string) func(string) string {
	return func(name string) string { return vars[name] }
}

// The depth a terminal shows, as its environment says (design/terminal-ui.md,
// "Colour"; 8.3.4).
func TestDepthOfReadsTheEnvironment(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		vars     map[string]string
		terminal bool
		want     ink.Depth
	}{
		{"COLORTERM truecolor", map[string]string{"COLORTERM": "truecolor"}, true, ink.DepthTrue},
		{"COLORTERM 24bit", map[string]string{"COLORTERM": "24bit"}, true, ink.DepthTrue},
		{"a TERM of 256 colours", map[string]string{"TERM": "xterm-256color"}, true, ink.Depth256},
		{"any other terminal", map[string]string{"TERM": "xterm"}, true, ink.Depth16},
		{"NO_COLOR, over COLORTERM", map[string]string{"NO_COLOR": "1", "COLORTERM": "truecolor"}, true, ink.DepthNone},
		{"output no terminal", map[string]string{"COLORTERM": "truecolor"}, false, ink.DepthNone},
		{"FORCE_COLOR where output's no terminal", map[string]string{"FORCE_COLOR": "1", "COLORTERM": "truecolor"}, false, ink.DepthTrue},
		{"NO_COLOR over FORCE_COLOR", map[string]string{"FORCE_COLOR": "1", "NO_COLOR": "1"}, false, ink.DepthNone},
		{"FORCE_COLOR=0 in a terminal", map[string]string{"FORCE_COLOR": "0", "COLORTERM": "truecolor"}, true, ink.DepthNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := ink.DepthOf(env(tt.vars), tt.terminal); got != tt.want {
				t.Errorf("DepthOf(%v, %t) = %d, want %d", tt.vars, tt.terminal, got, tt.want)
			}
		})
	}
}

// With no answer from the terminal, COLORFGBG gives the shade (8.3.2).
func TestShadeOfColorFGBG(t *testing.T) {
	t.Parallel()
	tests := []struct {
		value string
		want  ink.Shade
		ok    bool
	}{
		{"15;0", ink.ShadeDark, true},
		{"0;15", ink.ShadeLight, true},
		{"15;default;0", ink.ShadeDark, true},
		{"0;7", ink.ShadeLight, true},
		{"15;8", ink.ShadeDark, true},
		{"", ink.ShadeDark, false},
		{"15;default", ink.ShadeDark, false},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			t.Parallel()
			got, ok := ink.ShadeOfColorFGBG(tt.value)
			if got != tt.want || ok != tt.ok {
				t.Errorf("ShadeOfColorFGBG(%q) = %d, %t; want %d, %t", tt.value, got, ok, tt.want, tt.ok)
			}
		})
	}
}

// A terminal's answer to OSC 11 gives its background, and the background
// its shade (8.3.2).
func TestABackgroundAnsweredGivesItsShade(t *testing.T) {
	t.Parallel()
	tests := []struct {
		answer string
		rgb    ink.RGB
		shade  ink.Shade
	}{
		{"rgb:2e2e/3434/4040", ink.RGB{0x2e, 0x34, 0x40}, ink.ShadeDark},
		{"rgb:f6f6/f2f2/eeee", ink.RGB{0xf6, 0xf2, 0xee}, ink.ShadeLight},
		{"rgb:ff/ff/ff", ink.RGB{0xff, 0xff, 0xff}, ink.ShadeLight},
		{"rgb:0/0/0", ink.RGB{}, ink.ShadeDark},
	}
	for _, tt := range tests {
		t.Run(tt.answer, func(t *testing.T) {
			t.Parallel()
			rgb, ok := ink.ParseBackground(tt.answer)
			if !ok || rgb != tt.rgb {
				t.Fatalf("ParseBackground(%q) = %v, %t; want %v", tt.answer, rgb, ok, tt.rgb)
			}
			if got := ink.ShadeOf(rgb); got != tt.shade {
				t.Errorf("ShadeOf(%v) = %d, want %d", rgb, got, tt.shade)
			}
		})
	}
}

func TestParseBackgroundRefusesWhatsNoColour(t *testing.T) {
	t.Parallel()
	for _, answer := range []string{"", "rgb:", "rgb:1/2", "rgb:12345/0/0", "rgb:zz/00/00", "#2e3440", "rgba:00/00/00/ff"} {
		if rgb, ok := ink.ParseBackground(answer); ok {
			t.Errorf("ParseBackground(%q) = %v, true; want false", answer, rgb)
		}
	}
}
