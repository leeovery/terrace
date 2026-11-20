package ink

import (
	"strconv"
	"strings"
)

// DepthOf is the depth a terminal shows, as its environment says: none
// under NO_COLOR or FORCE_COLOR=0, and none where output isn't a terminal
// unless FORCE_COLOR turns it on; then 24-bit where COLORTERM says truecolor or
// 24bit, 256 where TERM names 256 colours, and 16 otherwise.
func DepthOf(getenv func(string) string, terminal bool) Depth {
	switch {
	case getenv("NO_COLOR") != "", getenv("FORCE_COLOR") == "0":
		return DepthNone
	case !terminal && getenv("FORCE_COLOR") == "":
		return DepthNone
	}
	switch strings.ToLower(getenv("COLORTERM")) {
	case "truecolor", "24bit":
		return DepthTrue
	}
	if strings.Contains(getenv("TERM"), "256") {
		return Depth256
	}
	return Depth16
}

// ShadeOfColorFGBG is the shade COLORFGBG says, "15;0" as rxvt and others
// set it, its last field the background's colour number; false where it
// says none. Colour numbers below 7 and 8 are dark.
func ShadeOfColorFGBG(v string) (Shade, bool) {
	if v == "" {
		return ShadeDark, false
	}
	fields := strings.Split(v, ";")
	bg, err := strconv.Atoi(fields[len(fields)-1])
	if err != nil {
		return ShadeDark, false
	}
	if bg < 7 || bg == 8 {
		return ShadeDark, true
	}
	return ShadeLight, true
}

// ShadeOf is the shade of a background colour: light where its lightness,
// the mean of its brightest and darkest channel, is past half.
func ShadeOf(bg RGB) Shade {
	hi := max(bg.R, bg.G, bg.B)
	lo := min(bg.R, bg.G, bg.B)
	if int(hi)+int(lo) > 255 {
		return ShadeLight
	}
	return ShadeDark
}

// ParseBackground reads a terminal's answer to OSC 11, the background
// colour query: "rgb:RRRR/GGGG/BBBB", each channel one to four hex digits,
// as xterm and its kin answer. False where s is no such colour.
func ParseBackground(s string) (RGB, bool) {
	rest, ok := strings.CutPrefix(s, "rgb:")
	if !ok {
		return RGB{}, false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 3 {
		return RGB{}, false
	}
	var ch [3]uint8
	for i, p := range parts {
		if len(p) < 1 || len(p) > 4 {
			return RGB{}, false
		}
		n, err := strconv.ParseUint(p, 16, 16)
		if err != nil {
			return RGB{}, false
		}
		top := uint64(1)<<(4*len(p)) - 1
		ch[i] = uint8(n * 255 / top)
	}
	return RGB{ch[0], ch[1], ch[2]}, true
}
