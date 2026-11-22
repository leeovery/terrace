// Package ink is how terrace's views colour what they draw: one accent of
// terrace's own over the terminal's own colours (design/terminal-ui.md,
// "Colour"). A pen names a colour by its role, and a palette writes it as
// the terminal in hand can show it: in 24-bit, 256 or 16 colours, the
// accent in its dark or light shade, or not at all under NO_COLOR.
package ink

import (
	"strconv"
	"strings"
)

// Colour is a pen's colour, by its role: the terminal's own ink, the
// accent, or one of the terminal's statuses.
type Colour uint8

// The colours a pen takes.
const (
	Default Colour = iota
	Accent
	Green
	Yellow
	Red
	Cyan
)

// Pen is what a glyph is drawn in.
type Pen struct {
	FG      Colour
	Bold    bool
	Faint   bool
	Reverse bool
}

// The pens the views draw in, by what they're for.
var (
	// Plain is a line that says what happened.
	Plain = Pen{}
	// Bold is a name.
	Bold = Pen{Bold: true}
	// Faint is metadata, rules and separators.
	Faint = Pen{Faint: true}
	// AccentPen marks terrace's own: spinners, the bar's done part, ◆.
	AccentPen = Pen{FG: Accent}
	// AccentBold is terrace's name and the keys.
	AccentBold = Pen{FG: Accent, Bold: true}
	// CyanPen is a note, an import, a move, and what to copy.
	CyanPen = Pen{FG: Cyan}
	// YellowPen is an amber flag, and what's quiet.
	YellowPen = Pen{FG: Yellow}
	// YellowBold is what waits for a person.
	YellowBold = Pen{FG: Yellow, Bold: true}
	// GreenPen is done, and an add.
	GreenPen = Pen{FG: Green}
	// RedPen is a failure, a destroy and a replace.
	RedPen = Pen{FG: Red}
	// RedBold is a unit or a run that failed.
	RedBold = Pen{FG: Red, Bold: true}
)

// Depth is how many colours a terminal shows, none where colour is off.
type Depth uint8

// The depths.
const (
	DepthNone Depth = iota
	Depth16
	Depth256
	DepthTrue
)

// Shade is whether the terminal's background is dark or light, which picks
// the accent's shade.
type Shade uint8

// The shades: dark, the default with no answer, and light.
const (
	ShadeDark Shade = iota
	ShadeLight
)

// RGB is a 24-bit colour.
type RGB struct{ R, G, B uint8 }

// The accent's two shades (decision 27): Nordfox's blue on a dark
// background and Dayfox's on a light one, and their nearest xterm-256
// colours.
var (
	accentDark  = RGB{0x62, 0xA3, 0xFB}
	accentLight = RGB{0x29, 0x6B, 0xBD}
)

const (
	accent256Dark  = 75
	accent256Light = 25
)

// Palette writes pens as SGR for a terminal of a depth and a shade.
type Palette struct {
	Depth Depth
	Shade Shade
}

// None is the palette with colour off: it writes no escape at all.
var None = Palette{}

// SGR is the escape that sets p from the terminal's plain ink, empty for
// plain ink, and always empty with colour off.
func (pal Palette) SGR(p Pen) string {
	if pal.Depth == DepthNone || p == Plain {
		return ""
	}
	codes := []string{"0"}
	if p.Bold {
		codes = append(codes, "1")
	}
	if p.Faint {
		codes = append(codes, "2")
	}
	if p.Reverse {
		codes = append(codes, "7")
	}
	if fg := pal.colour(p.FG); fg != "" {
		codes = append(codes, fg)
	}
	return "\x1b[" + strings.Join(codes, ";") + "m"
}

// Reset is the escape back to the terminal's plain ink, empty with colour
// off.
func (pal Palette) Reset() string {
	if pal.Depth == DepthNone {
		return ""
	}
	return "\x1b[0m"
}

// colour is c's foreground parameters at the palette's depth.
func (pal Palette) colour(c Colour) string {
	switch c {
	case Accent:
		return pal.accent()
	case Green:
		return "32"
	case Yellow:
		return "33"
	case Red:
		return "31"
	case Cyan:
		return "36"
	case Default:
	}
	return ""
}

// accent is the accent's foreground parameters: 24-bit where the terminal
// takes it, the nearest 256-colour where it says 256, and the terminal's
// own blue otherwise.
func (pal Palette) accent() string {
	switch pal.Depth {
	case DepthTrue:
		c := accentDark
		if pal.Shade == ShadeLight {
			c = accentLight
		}
		return "38;2;" + strconv.Itoa(int(c.R)) + ";" + strconv.Itoa(int(c.G)) + ";" + strconv.Itoa(int(c.B))
	case Depth256:
		n := accent256Dark
		if pal.Shade == ShadeLight {
			n = accent256Light
		}
		return "38;5;" + strconv.Itoa(n)
	case Depth16:
		return "34"
	case DepthNone:
	}
	return ""
}
