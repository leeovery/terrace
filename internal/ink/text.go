package ink

import (
	"strings"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// Ellipsis marks text cut short.
const Ellipsis = "…"

// Width is how many cells text takes on a terminal, as the Unicode width
// tables say: a wide glyph two, a joined emoji two, a mark that joins the
// glyph before it none.
func Width(text string) int { return uniseg.StringWidth(text) }

// Cut is text in at most n cells, its end cut to an ellipsis where it
// doesn't fit.
func Cut(text string, n int) string {
	if Width(text) <= n {
		return text
	}
	return cut(text, n)
}

// cut is text cut to an ellipsis in at most n cells, whether or not it
// would fit whole.
func cut(text string, n int) string {
	if n < 1 {
		return ""
	}
	var b strings.Builder
	used := 0
	for g := range graphemes(text) {
		if used+g.width > n-1 {
			break
		}
		b.WriteString(g.text)
		used += g.width
	}
	return b.String() + Ellipsis
}

// CutLeft is text in at most n cells, its start cut to an ellipsis where it
// doesn't fit.
func CutLeft(text string, n int) string {
	if Width(text) <= n {
		return text
	}
	if n < 1 {
		return ""
	}
	gs := collect(text)
	used, from := 0, len(gs)
	for from > 0 && used+gs[from-1].width <= n-1 {
		from--
		used += gs[from].width
	}
	var b strings.Builder
	b.WriteString(Ellipsis)
	for _, g := range gs[from:] {
		b.WriteString(g.text)
	}
	return b.String()
}

// CutPath is a slash path in at most n cells: whole where it fits, else cut
// from its start, keeping its last folders whole (…/web/cdn), and cut
// within its last name only where that alone doesn't fit.
func CutPath(path string, n int) string {
	if Width(path) <= n {
		return path
	}
	names := strings.Split(path, "/")
	for i := 1; i < len(names); i++ {
		if kept := Ellipsis + "/" + strings.Join(names[i:], "/"); Width(kept) <= n {
			return kept
		}
	}
	return CutLeft(path, n)
}

// Wrap is text in lines of at most n cells, broken at its spaces; a word
// longer than a line has a line of its own.
func Wrap(text string, n int) []string {
	var lines []string
	cur := ""
	for w := range strings.SplitSeq(text, " ") {
		if cur != "" && Width(cur)+1+Width(w) > n {
			lines = append(lines, cur)
			cur = w
			continue
		}
		if cur != "" {
			cur += " "
		}
		cur += w
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

// HardWrap is text in lines of at most n cells with every character kept,
// as verbatim output wraps: at the last space that fits where there is
// one, a space it breaks at dropped, and mid-word where there's none.
func HardWrap(text string, n int) []string {
	n = max(n, 1)
	var out []string
	for Width(text) > n {
		gs := collect(text)
		fit, used := 0, 0
		for fit < len(gs) && used+gs[fit].width <= n {
			used += gs[fit].width
			fit++
		}
		cut := fit
		if fit < len(gs) && gs[fit].text != " " {
			for i := fit - 1; i > 0; i-- {
				if gs[i].text == " " {
					cut = i
					break
				}
			}
		}
		cut = max(cut, 1)
		out = append(out, join(gs[:cut]))
		rest := gs[cut:]
		for len(rest) > 0 && rest[0].text == " " {
			rest = rest[1:]
		}
		text = join(rest)
	}
	return append(out, text)
}

// valueBreaks are where a value wraps: after a space, a dot, a colon, a
// slash or a dash.
const valueBreaks = " .:/-"

// WrapValue is a value in lines of at most n cells with every character
// kept, as a value wraps under itself: after the last space, dot, colon,
// slash or dash that fits, where one falls in the last third of the line,
// and at n cells where none does. A space at a break ends the line it
// breaks after.
func WrapValue(text string, n int) []string {
	n = max(n, 1)
	gs := collect(text)
	var out []string
	for start := 0; start < len(gs); {
		cut := start + valueLine(gs[start:], n)
		out = append(out, join(gs[start:cut]))
		start = cut
	}
	if len(out) == 0 {
		return []string{text}
	}
	return out
}

// valueLine is how many of gs the first line of a value wrapped at n cells
// takes: all that fit where they all do, else up to the last break that
// fits in the line's last third, else as many as fit, and one at least.
func valueLine(gs []grapheme, n int) int {
	fit, used, after := 0, 0, 0
	for fit < len(gs) && used+gs[fit].width <= n {
		used += gs[fit].width
		fit++
		if strings.Contains(valueBreaks, gs[fit-1].text) && used >= n*2/3 {
			after = fit
		}
	}
	switch {
	case fit == len(gs):
		return fit
	case after > 0:
		return after
	}
	return max(fit, 1)
}

type grapheme struct {
	text  string
	width int
}

func graphemes(text string) func(yield func(grapheme) bool) {
	return func(yield func(grapheme) bool) {
		state := -1
		for text != "" {
			var cluster string
			var width int
			cluster, text, width, state = uniseg.FirstGraphemeClusterInString(text, state)
			if !yield(grapheme{cluster, width}) {
				return
			}
		}
	}
}

func collect(text string) []grapheme {
	var gs []grapheme
	for g := range graphemes(text) {
		gs = append(gs, g)
	}
	return gs
}

func join(gs []grapheme) string {
	var b strings.Builder
	for _, g := range gs {
		b.WriteString(g.text)
	}
	return b.String()
}

// tabStop is the width of a tab's stop, as terminals set them.
const tabStop = 8

// Verbatim is text from outside terrace, the tools' output, a note or a
// value, made safe to show on one line: a tab goes to the next stop, a
// carriage return at the end is dropped, an escape sequence is removed,
// and any other control character shows as its Unicode picture (␛, ␍). It
// is for display alone; the log keeps the bytes.
func Verbatim(text string) string {
	text = strings.TrimSuffix(text, "\r")
	var b strings.Builder
	col := 0
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		switch {
		case r == 0x1b:
			i += EscapeLength(text[i:])
			continue
		case r == '\t':
			pad := tabStop - col%tabStop
			b.WriteString(strings.Repeat(" ", pad))
			col += pad
		case r < 0x20:
			b.WriteRune(0x2400 + r)
			col++
		case r == 0x7f:
			b.WriteRune('␡')
			col++
		case r >= 0x80 && r <= 0x9f, r == utf8.RuneError && size == 1:
			b.WriteRune(utf8.RuneError)
			col++
		default:
			b.WriteString(text[i : i+size])
			col += Width(text[i : i+size])
		}
		i += size
	}
	return b.String()
}

// EscapeLength is how many bytes the escape sequence s starts with takes:
// a CSI to its final byte, an OSC or other string to its terminator, or
// ESC and one byte; all of s where it ends first.
func EscapeLength(s string) int {
	if len(s) < 2 {
		return len(s)
	}
	switch s[1] {
	case '[':
		for i := 2; i < len(s); i++ {
			if s[i] >= 0x40 && s[i] <= 0x7e {
				return i + 1
			}
		}
		return len(s)
	case ']', 'P', '_', '^', 'X':
		for i := 2; i < len(s); i++ {
			if s[i] == 0x07 {
				return i + 1
			}
			if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
				return i + 2
			}
		}
		return len(s)
	}
	return 2
}
