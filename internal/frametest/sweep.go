package frametest

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/rivo/uniseg"
)

// The width sweep's checks (design/terminal-ui.md, "The width sweep").
const (
	CutWithRoom    = "a cut name with room"
	FoldWithRoom   = "a fold with rows spare"
	NothingDrawn   = "nothing drawn"
	WastedThird    = "a wasted third"
	foldSpare      = 3
	leastView      = 6
	ruleGlyphs     = "─━┄┅┈┉╌╍═│┃┆┊╎┬┴┼├┤╵╷╴╶"
	cutNamePattern = `([\w./-]{2,})…`
)

var cutName = regexp.MustCompile(cutNamePattern)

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
}

// Break is a width check a view fails, and what shows it.
type Break struct {
	Rule, Shown string
}

// Check is the width checks g, a view width columns wide, breaks: a name
// cut short on a row with more room at its end than the cut took; a fold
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

// cuts are the names cut short on row t, a row width wide, that had room.
func (s Sweep) cuts(t string, width int) []Break {
	var breaks []Break
	spare := width - uniseg.StringWidth(t)
	for _, m := range cutName.FindAllStringSubmatch(t, -1) {
		took := 0
		for _, n := range s.Names {
			if strings.HasPrefix(n, m[1]) && len(n) > len(m[1]) {
				took = max(took, uniseg.StringWidth(n)-uniseg.StringWidth(m[1]))
			}
		}
		if took > 0 && spare > took {
			breaks = append(breaks, Break{CutWithRoom, fmt.Sprintf("%q: %d cells cut, %d blank at its row's end", m[0], took, spare)})
		}
	}
	return breaks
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
