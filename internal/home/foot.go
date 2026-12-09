package home

import (
	"slices"
	"strconv"
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/screen"
)

// loginRows is how many rows the logins take: one, and the login command
// under it where an account is signed out.
func (h *Home) loginRows() int {
	if h.command() != "" {
		return 2
	}
	return 1
}

// command is the first signed out account's login command, empty where
// none has one.
func (h *Home) command() string {
	for _, l := range h.world.Logins {
		if l.Command != "" {
			return l.Command
		}
	}
	return ""
}

// logins draws the account logins on row y at now (design/terminal-ui.md,
// "The logins"), in the first of loginsForms that fits, the last cut where
// none does. Under them, the first logged out's login command, alone on
// its line. A login of no account terrace knows is left out, and where
// every one is, the line says terrace doesn't know the accounts, and what
// names them. Until the logins first answer, the spinner and that they're
// being checked (decision 85).
func (h *Home) logins(c *canvas, y int, now time.Time) {
	if h.world.Logins == nil && h.world.CheckingLogins {
		c.run(1, y, flow.Spin(flow.FrameAt(now)), faint(" checking logins"))
		return
	}
	known := slices.DeleteFunc(slices.Clone(h.world.Logins), func(l Login) bool { return l.Unknown })
	if len(known) == 0 && len(h.world.Logins) > 0 {
		unknown := "· terrace doesn't know which accounts this repo uses: name them in an account_guard block in terrace.hcl"
		c.run(1, y, ink.CutSpans([]ink.Span{faint(unknown)}, c.end()-1)...)
		return
	}
	var line []ink.Span
	for _, f := range loginsForms {
		if line = f.line(known); 1+ink.SpansWidth(line) <= c.end() {
			break
		}
	}
	c.run(1, y, ink.CutSpans(line, c.end()-1)...)
	if cmd := h.command(); cmd != "" {
		c.put(3, y+1, ink.Verbatim(cmd), ink.CyanPen)
	}
}

// loginsForm is a form the logins line takes: every account by name after
// a faint word saying what they are, or short of room, those logged in
// counted; a login that can delete saying so, or marked ▲ alone; what
// follows an account logged out that has a login command; and the gap
// between accounts, three cells, or two at the narrowest.
type loginsForm struct {
	full, deleteWords bool
	follows, gap      string
}

// loginsForms are the logins line's forms, widest first. The accounts that
// aren't logged in, and every ▲, never give way: how many can delete goes
// first, then the words that lead to the login command, and last a cell of
// each gap.
var loginsForms = []loginsForm{
	{full: true, deleteWords: true, follows: "; to log in:", gap: "   "},
	{deleteWords: true, follows: "; to log in:", gap: "   "},
	{follows: "; to log in:", gap: "   "},
	{follows: ":", gap: "   "},
	{gap: "  "},
}

// line is known's logins in f.
func (f loginsForm) line(known []Login) []ink.Span {
	var accounts []ink.Span
	in, deleting := 0, 0
	for _, l := range known {
		if l.SignedIn {
			in++
			if l.CanDelete {
				deleting++
			}
			if !f.full {
				continue
			}
		}
		accounts = f.spaced(accounts, f.named(l)...)
	}
	if f.full {
		return slices.Concat([]ink.Span{faint("logins"), ink.S("  ", ink.Plain)}, accounts)
	}
	if in == 0 {
		return accounts
	}
	counted := []ink.Span{ink.S("✓", ink.GreenPen), ink.S(" "+flow.Plural(in, "account", "accounts")+" logged in", ink.Plain)}
	switch {
	case deleting > 0 && f.deleteWords:
		counted = f.spaced(counted, ink.S("▲ "+strconv.Itoa(deleting)+" can delete", ink.YellowPen))
	case deleting > 0:
		counted = append(counted, ink.S(" ", ink.Plain), ink.S("▲", ink.YellowPen))
	}
	return f.spaced(counted, accounts...)
}

// named is l in f: its mark and account, how it stands where it isn't
// logged in, that it can delete where it can, and where it has a login
// command, what follows.
func (f loginsForm) named(l Login) []ink.Span {
	out := []ink.Span{l.Mark, ink.S(" "+ink.Verbatim(l.Account), ink.Plain)}
	if !l.SignedIn {
		out = append(out, faint(" "+l.Short))
	}
	if l.CanDelete {
		deletes := "▲"
		if f.deleteWords {
			deletes += " can delete"
		}
		out = append(out, ink.S(" ", ink.Plain), ink.S(deletes, ink.YellowPen))
	}
	if !l.SignedIn && l.Command != "" {
		out = append(out, faint(f.follows))
	}
	return out
}

// spaced is spans, then more f's gap after them where they're any, as the
// logins part their accounts.
func (f loginsForm) spaced(spans []ink.Span, more ...ink.Span) []ink.Span {
	if len(spans) > 0 && len(more) > 0 {
		spans = append(spans, ink.S(f.gap, ink.Plain))
	}
	return append(spans, more...)
}

// keyLine draws the columns' keys on the last row.
func (h *Home) keyLine(c *canvas) {
	if r := c.row(c.h - 1); r != nil {
		*r = screen.KeyLine(c.w, keys, keysDrop...)
	}
}

// searchKeyLine draws the search's keys on the last row.
func (h *Home) searchKeyLine(c *canvas) {
	if r := c.row(c.h - 1); r != nil {
		*r = screen.KeyLine(c.w, searchKeys, searchKeysDrop...)
	}
}

// recentFit is the most recent runs, two at least, that fit in room rows
// a terminal width wide, with a row to say how many more where they don't
// all fit, and their rows; false where two don't (decision 31).
func (h *Home) recentFit(room, width int, now time.Time) (int, []ink.Row, bool) {
	when := listview.When{Now: now, Zone: h.world.zone()}
	runs := h.world.Recent
	for k := len(runs); k >= 2; k-- {
		rows := listview.RunTable(runs[:k], width, when)
		more := 0
		if k < len(runs) {
			more = 1
		}
		if len(rows)+more <= room {
			return k, rows, true
		}
	}
	return 0, nil, false
}

// recent draws recent runs from row y: the title, the runs that fit, and
// how many more.
func (h *Home) recent(c *canvas, y, k int, rows []ink.Row) {
	c.put(1, y, "recent runs", ink.Bold)
	for i, r := range rows {
		if row := c.row(y + 1 + i); row != nil {
			*row = r
		}
	}
	if more := len(h.world.Recent) - k; more > 0 {
		c.put(3, y+1+len(rows), "▼ "+strconv.Itoa(more)+" more runs", ink.Faint)
	}
}
