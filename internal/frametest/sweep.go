package frametest

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// The width sweep's checks (design/terminal-ui.md, "The width sweep").
const (
	ColumnsMeet  = "a column run into the next"
	CutWithRoom  = "a cut name with room"
	FoldWithRoom = "a fold with rows spare"
	NothingDrawn = "nothing drawn"
	WastedThird  = "a wasted third"
	foldSpare    = 3
	leastView    = 6
	ruleGlyphs   = "─━┄┅┈┉╌╍═│┃┆┊╎┬┴┼├┤╵╷╴╶"
	columnGap    = "  "
	opensWith    = 4
)

// A name cut at its end keeps its start before `…`; one cut from its start
// keeps its end after it, `…` opening the name. A name led by its row's
// mark, as a unit's is, may be cut to `…` alone.
var (
	cutAtEnd   = regexp.MustCompile(`([\w./-]{2,})…`)
	cutAtStart = regexp.MustCompile(`(?:^ \S |\s)…([\w./-]+)|^ \S …()(?:\s|$)`)
)

// Sweep is what the width checks read a view by: the names that must never
// be cut where there's room; for a full-screen view, what a fold shows as
// and whether its rows draw what the view is for; and for a view in the
// flow, the widest it draws, past which it's judged at that width.
type Sweep struct {
	Names []string
	// Fold matches a row that folds a part or puts it out of view; nil
	// checks none.
	Fold *regexp.Regexp
	// Draws reports whether the view's rows draw what it's for; nil checks
	// none.
	Draws func(rows []string) bool
	// Most is the widest the view draws, zero where it fills the terminal.
	Most int
	// Columns are rows the view lays out in columns, each the texts its
	// columns open with, in order: a row that opens as the first does, past
	// its border and its mark, reads each whole, two cells clear of the
	// next, the last two clear of what follows or the row's end.
	Columns [][]string
}

// Break is a width check a view fails, and what shows it.
type Break struct {
	Rule, Shown string
}

// Check is the width checks g, a view width columns wide, breaks: a name
// cut short on a row with more room at its end than the cut took; a column
// run into the next; a fold
// while three or more rows are blank at the view's foot; a view of six rows
// or more that draws none of what it's for; and content that reaches less
// than two thirds of the width.
func (s Sweep) Check(g Grid, width int) []Break { return s.CheckView(g, g, width) }

// CheckView is Check for a view in the terminal's flow: the cut and reach
// checks read whole, every row it drew, scrolled away or not, and the fold
// and drawing checks read screen, what's in sight, its blank foot rows
// kept.
func (s Sweep) CheckView(whole, screen Grid, width int) []Break {
	if s.Most > 0 && width > s.Most {
		whole, screen, width = cropped(whole, s.Most), cropped(screen, s.Most), s.Most
	}
	var breaks []Break
	for _, t := range whole.Text() {
		breaks = append(breaks, s.cuts(t, width)...)
		breaks = append(breaks, s.meets(t)...)
	}
	texts := screen.Text()
	foot := 0
	for foot < len(texts) && strings.TrimSpace(texts[len(texts)-1-foot]) == "" {
		foot++
	}
	if s.Fold != nil && foot >= foldSpare {
		for _, t := range texts {
			if s.Fold.MatchString(t) {
				breaks = append(breaks, Break{FoldWithRoom, fmt.Sprintf("%q over %d blank rows", strings.TrimSpace(t), foot)})
				break
			}
		}
	}
	if s.Draws != nil && len(texts) >= leastView && !s.Draws(texts) {
		breaks = append(breaks, Break{NothingDrawn, fmt.Sprintf("none in %d rows of view", len(texts))})
	}
	if r := reach(whole); r*3 < width*2 {
		breaks = append(breaks, Break{WastedThird, fmt.Sprintf("content reaches %d of %d columns", r, width)})
	}
	return breaks
}

// cuts are the names cut short on row t, a row width wide, that had room
// at its end: cut at their end, the most the cut could have taken, or from
// their start, the least. A name cut to `…` alone kept nothing, so any
// blank on its row could have held some of it.
func (s Sweep) cuts(t string, width int) []Break {
	var breaks []Break
	check := func(shown string, took, spare int) {
		if took > 0 && spare > took {
			breaks = append(breaks, Break{CutWithRoom, fmt.Sprintf("%q: %d cells cut, %d blank on its row", shown, took, spare)})
		}
	}
	end := width - uniseg.StringWidth(t)
	for _, m := range cutAtEnd.FindAllStringSubmatch(t, -1) {
		check(m[0], s.took(m[1], strings.HasPrefix, larger), end)
	}
	for _, m := range cutAtStart.FindAllStringSubmatch(t, -1) {
		if m[1] != "" {
			check("…"+m[1], s.took(m[1], strings.HasSuffix, smaller), end)
			continue
		}
		check("…", s.took("", strings.HasSuffix, smaller), widestBlank(t, width))
	}
	return breaks
}

// meets are the columns on row t that run into the next, of the rows
// laid out in columns that t opens as.
func (s Sweep) meets(t string) []Break {
	var breaks []Break
	rest := opening(t)
	for _, cols := range s.Columns {
		if len(cols) == 0 || !strings.HasPrefix(rest, cols[0][:min(len(cols[0]), opensWith)]) {
			continue
		}
		if !apart(rest, cols) {
			breaks = append(breaks, Break{ColumnsMeet, fmt.Sprintf("%q reads %q", strings.Join(cols, columnGap), strings.TrimSpace(t))})
		}
	}
	return breaks
}

// apart reports whether row t reads each of cols whole, in order, each
// two cells clear of what follows it, or the last at the row's end.
func apart(t string, cols []string) bool {
	for i, c := range cols {
		after, ok := strings.CutPrefix(t, c)
		switch {
		case !ok:
			return false
		case strings.TrimSpace(after) == "":
			return i == len(cols)-1
		case !strings.HasPrefix(after, columnGap):
			return false
		}
		t = strings.TrimLeft(after, " ")
	}
	return true
}

// opening is row t from its first text: past its blanks, and the one-cell
// glyphs that are its border or its mark.
func opening(t string) string {
	for {
		t = strings.TrimLeft(t, " ")
		r, size := utf8.DecodeRuneInString(t)
		if size == 0 || unicode.IsLetter(r) || unicode.IsDigit(r) || len(t) > size && t[size] != ' ' {
			return t
		}
		t = t[size:]
	}
}

// widestBlank is the most blank cells in a row on t, a row width wide,
// its blank end included.
func widestBlank(t string, width int) int {
	most, run := width-uniseg.StringWidth(t), 0
	for _, r := range t {
		if r != ' ' {
			run = 0
			continue
		}
		run++
		most = max(most, run)
	}
	return most
}

func larger(a, b int) int  { return max(a, b) }
func smaller(a, b int) int { return min(a, b) }

// took is how many cells a cut took from the names that kept, as has
// says they keep it, picked by pick; zero where no name did.
func (s Sweep) took(kept string, has func(name, kept string) bool, pick func(a, b int) int) int {
	took := 0
	for _, n := range s.Names {
		if !has(n, kept) || len(n) <= len(kept) {
			continue
		}
		cut := uniseg.StringWidth(n) - uniseg.StringWidth(kept)
		if took == 0 {
			took = cut
		}
		took = pick(took, cut)
	}
	return took
}

// reach is how far across g content runs, rules left out: the column after
// the last cell drawn on.
func reach(g Grid) int {
	most := 0
	for _, row := range g {
		end := len(row)
		for end > 0 && (row[end-1].Glyph == " " || row[end-1].Glyph != "" && strings.Contains(ruleGlyphs, row[end-1].Glyph)) {
			end--
		}
		most = max(most, end)
	}
	return most
}

func cropped(g Grid, width int) Grid {
	out := make(Grid, len(g))
	for i, row := range g {
		out[i] = row[:min(len(row), width)]
	}
	return out
}
