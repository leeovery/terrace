package home

import (
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/seam"
)

// keys are home's keys, and the order they drop in short of room (design/
// terminal-ui.md, "Home's keys").
var (
	keys = []screen.Key{
		{Key: "↑↓", Does: "move"}, {Key: "←→", Does: "columns"}, {Key: "⏎", Does: "open"}, {Key: "/", Does: "search"},
		{Key: "s", Does: "show run"}, {Key: "w", Does: "watch run"}, {Key: "p", Does: "plan"}, {Key: "a", Does: "apply"},
		{Key: "q", Does: "quit"},
	}
	keysDrop = []string{"p", "a", "w", "s", "←→"}
	// searchKeys are the search's keys, which name only those that work
	// there (decision 76).
	searchKeys = []screen.Key{
		{Key: "↑↓", Does: "move"}, {Key: "⏎", Does: "open"}, {Key: "esc", Does: "clears"}, {Key: "ctrl-c", Does: "quit"},
	}
	searchKeysDrop = []string{"esc", "⏎"}
)

// sep parts the items of a line.
var sep = ink.S(" · ", ink.Faint)

func faint(text string) ink.Span { return ink.S(text, ink.Faint) }

// joined is groups parted by sep.
func joined(groups ...[]ink.Span) []ink.Span {
	var out []ink.Span
	for _, g := range groups {
		if len(g) == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, sep)
		}
		out = append(out, g...)
	}
	return out
}

// The narrowest a full-screen view draws its runs going on one row each,
// with their state beside them.
const oneRowRuns = 90

// header draws home's header on row 0: terrace, the repo, and on the right
// the first of its forms that fits: how many accounts and units, or while
// discovery finds them, that it's finding them, or the spinner alone, the
// spinner turning at its frame (decisions 76 and 85).
func (h *Home) header(c *canvas, now time.Time) {
	lead := []ink.Span{ink.S(" ", ink.Plain), ink.S("terrace", ink.AccentBold), ink.S(" ", ink.Plain), faint("─"),
		ink.S(" ", ink.Plain), ink.S(ink.Verbatim(h.world.Repo), ink.Plain)}
	c.run(0, 0, lead...)
	for _, r := range h.headerRights(now) {
		if ink.SpansWidth(lead)+2+ink.SpansWidth(r) <= c.end() {
			c.right(c.end(), 0, r...)
			return
		}
	}
}

// headerRights are the forms of the header's right side, widest first.
func (h *Home) headerRights(now time.Time) [][]ink.Span {
	if h.world.Finding {
		spin := flow.Spin(flow.FrameAt(now))
		return [][]ink.Span{{spin, faint(" finding units")}, {spin}}
	}
	units := flow.Plural(len(h.world.Units), "unit", "units")
	return [][]ink.Span{{faint(h.accountsWord() + " · " + units)}, {faint(units)}}
}

// accountsWord is how many accounts the columns hold: without the account
// guard, folders, which stand in for them.
func (h *Home) accountsWord() string {
	if h.world.Accounts == nil {
		return flow.Plural(len(h.est.accounts), "folder", "folders")
	}
	return flow.Plural(len(h.est.accounts), "account", "accounts")
}

// The columns the runs going put their code and their verb at, and the
// least their state starts at on a row of their own.
const (
	goingCode  = 3
	goingVerb  = 9
	goingState = 42
)

// head draws the header and the runs going or waiting, and is the row the
// view goes on from.
func (h *Home) head(c *canvas, now time.Time) int {
	h.header(c, now)
	if len(h.world.Going) > 0 {
		h.going(c, 2, now)
	}
	return h.headRows(c.w)
}

// headRows is the row a view goes on from below its head, a terminal width
// wide: after the header's row and a blank one, and the runs going or
// waiting and a blank one after them, where there are any.
func (h *Home) headRows(width int) int {
	if len(h.world.Going) == 0 {
		return 2
	}
	return 2 + len(h.world.Going)*goingRows(width) + 1
}

// goingRows is how many rows a run going takes on a terminal width wide:
// one, or two below oneRowRuns columns.
func goingRows(width int) int {
	if width < oneRowRuns {
		return 2
	}
	return 1
}

// going draws the runs going or waiting from row y, each in goingRows
// rows.
func (h *Home) going(c *canvas, y int, now time.Time) {
	two := goingRows(c.w) == 2
	stateX := goingState
	for _, r := range h.world.Going {
		stateX = max(stateX, goingVerb+ink.Width(what(r))+2)
	}
	for _, r := range h.world.Going {
		mark, _ := flow.RunMark(r.State)
		c.run(1, y, mark)
		c.put(goingCode, y, string(r.Code), ink.Bold)
		at := faint(h.goingAt(r, now))
		c.right(c.end(), y, at)
		if two {
			c.put(goingVerb, y, cutWhat(r, c.end()-ink.Width(at.Text)-2-goingVerb), ink.Plain)
			y++
			room := c.end() - goingVerb
			c.run(goingVerb, y, ink.CutSpans(h.goingState(r, room), room)...)
		} else {
			h.goingOnOneRow(c, y, r, stateX, c.end()-ink.Width(at.Text)-2)
		}
		y++
	}
}

// goingOnOneRow draws r's verb and target, and from stateX its state up to
// end, on row y: where a waiting run's flags wouldn't fit, its state starts
// as far left as they need, its target cut to make room.
func (h *Home) goingOnOneRow(c *canvas, y int, r listview.Run, stateX, end int) {
	if r.State.Asking() {
		stateX = min(stateX, end-ink.SpansWidth(leastState(r)))
	}
	c.put(goingVerb, y, cutWhat(r, stateX-2-goingVerb), ink.Plain)
	room := end - stateX
	c.run(stateX, y, ink.CutSpans(h.goingState(r, room), room)...)
}

// cutWhat is r's verb and target in room cells, its target cut from its
// start.
func cutWhat(r listview.Run, room int) string {
	verb := string(r.Verb) + " "
	return verb + ink.CutPath(ink.Verbatim(r.Target), room-ink.Width(verb))
}

// what is r's verb and target.
func what(r listview.Run) string { return string(r.Verb) + " " + ink.Verbatim(r.Target) }

// goingAt is when r stands at now, on its row's right: how long until its
// plan expires, where it waits; else how long it has run.
func (h *Home) goingAt(r listview.Run, now time.Time) string {
	if r.State.Asking() && !r.ExpiresAt.IsZero() {
		return "plan expires in " + flow.Countdown(r.ExpiresAt.Sub(now))
	}
	return flow.Elapsed(now.Sub(r.StartedAt))
}

// goingState is how r stands, in room cells. A run that asks: what it
// will destroy, where it destroys anything, then what it waits for,
// yellow, and its flags counted by level after the word that says they're
// flags. Short of room, the word before the flags goes first, then the
// words give way a clause at a time, down to their shortest form, which
// still says the run waits for the person; what it destroys, those words
// and the counts never give way. Or who started it and how far it's come,
// faint: "started by" shortened to "by" where it alone keeps them from
// fitting, then cut whole.
func (h *Home) goingState(r listview.Run, room int) []ink.Span {
	if r.State.Asking() {
		words, pen := r.Stands(listview.When{})
		lead := destroying(r)
		forms := clauses(words)
		if r.SignInMissing {
			forms = forms[:1]
		}
		forms = append(forms, briefly(r)...)
		for i, flags := range [][]ink.Span{flagged(r.Summary), flagCounts(r.Summary)} {
			for _, w := range forms {
				if s := joined(lead, []ink.Span{ink.S(w, pen)}, flags); ink.SpansWidth(s) <= room {
					return s
				}
				if i == 0 {
					break
				}
			}
		}
		return leastState(r)
	}
	how := r.Progressed()
	if how == "" && r.State == seam.StateCancelling {
		how = string(r.State)
	}
	var words string
	for _, who := range []string{"started by ", "by "} {
		if words = joinedWords(who+flow.Who(r.By), how); ink.Width(words) <= room {
			break
		}
	}
	return []ink.Span{faint(cutWhole(words, room))}
}

// destroying is what approving r's question destroys, replacements among
// it, counted, yellow, where it destroys anything, which its state leads
// with in the flags' own words, as a row has room for few.
func destroying(r listview.Run) []ink.Span {
	if r.Summary == nil {
		return nil
	}
	if gone := len(r.Summary.Applying().Deletions()); gone > 0 {
		return []ink.Span{ink.S("destroys "+flow.Plural(gone, "resource", "resources"), ink.YellowPen)}
	}
	return nil
}

// joinedWords is words, then more after " · " where there's more.
func joinedWords(words, more string) string {
	if more == "" {
		return words
	}
	return words + sep.Text + more
}

// clauses are words, then each shorter run of their whole clauses, longest
// first: a clause cut short says nothing of what the run waits for.
func clauses(words string) []string {
	forms := []string{words}
	for _, by := range []string{", ", sep.Text} {
		parts := strings.Split(words, by)
		for k := len(parts) - 1; k > 0; k-- {
			forms = append(forms, strings.Join(parts[:k], by))
		}
	}
	return forms
}

// briefly are the short words that say how r, which asks, stands, the
// shortest last: that it waits for the person, that it can't be approved,
// or that its plan can still be applied.
func briefly(r listview.Run) []string {
	switch {
	case r.SignInMissing:
		return []string{"can't be approved"}
	case r.State == seam.StatePlanned:
		return []string{"planned"}
	}
	return []string{"waits for you", "needs you"}
}

// leastState is the least a row of r, which asks, says of it: what it
// destroys, the shortest words of how it stands, and its flags' counts.
func leastState(r listview.Run) []ink.Span {
	_, pen := r.Stands(listview.When{})
	short := briefly(r)
	return joined(destroying(r), []ink.Span{ink.S(short[len(short)-1], pen)}, flagCounts(r.Summary))
}

// cutWhole is words in room cells: whole where they fit, else cut at the
// last clause that fits, or else the last word, and marked cut with " …";
// cut mid-word only where not even the first word fits.
func cutWhole(words string, room int) string {
	if ink.Width(words) <= room {
		return words
	}
	for _, by := range []string{", ", " "} {
		parts := strings.Split(words, by)
		for k := len(parts) - 1; k > 0; k-- {
			if cut := strings.Join(parts[:k], by) + " " + ink.Ellipsis; ink.Width(cut) <= room {
				return cut
			}
		}
	}
	return ink.Cut(words, room)
}

// flagged are a plan's red and amber flags, counted, after the faint word
// that says they are: flags ✖1 ▲3. None where it has none.
func flagged(s *seam.Summary) []ink.Span {
	counts := flagCounts(s)
	if len(counts) == 0 {
		return nil
	}
	return append([]ink.Span{faint("flags ")}, counts...)
}

// flagCounts are a plan's red and amber flags, each level counted after
// its mark: ✖1 ▲3.
func flagCounts(s *seam.Summary) []ink.Span {
	if s == nil {
		return nil
	}
	var red, amber int
	for _, f := range s.Flags {
		switch f.Level {
		case seam.FlagLevelRed:
			red++
		case seam.FlagLevelAmber:
			amber++
		case seam.FlagLevelNote, seam.FlagLevelError:
		}
	}
	var out []ink.Span
	if red > 0 {
		out = append(out, ink.S("✖"+strconv.Itoa(red), ink.RedPen))
	}
	if amber > 0 {
		if len(out) > 0 {
			out = append(out, ink.S(" ", ink.Plain))
		}
		out = append(out, ink.S("▲"+strconv.Itoa(amber), ink.YellowPen))
	}
	return out
}
