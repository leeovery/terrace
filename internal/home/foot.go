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

// deletes is a login's ▲, where its everyday credentials can delete.
var deletes = []ink.Span{ink.S(" ", ink.Plain), ink.S("▲", ink.YellowPen)}

// logins draws the account logins on row y at now (design/terminal-ui.md,
// "The logins"): each account's mark and name, as accounts marks it, ▲
// where its everyday credentials can delete, and those signed out saying
// so; short of room, how many are signed in, ▲ where one of them can
// delete, and those that aren't, each with its own ▲. Under them, the
// first signed out's login command, alone on its line. A login of no
// account terrace knows is left out, and where every one is, the line
// says the accounts are unknown, and what names them. Until the logins
// first answer, the spinner and that they're being checked (decision 85).
func (h *Home) logins(c *canvas, y int, now time.Time) {
	if h.world.Logins == nil && h.world.CheckingLogins {
		c.run(1, y, flow.Spin(flow.FrameAt(now)), faint(" checking logins"))
		return
	}
	known := slices.DeleteFunc(slices.Clone(h.world.Logins), func(l Login) bool { return l.Unknown })
	if len(known) == 0 && len(h.world.Logins) > 0 {
		c.run(1, y, ink.CutSpans([]ink.Span{faint("· accounts unknown: add an account_guard to terrace.hcl")}, c.end()-1)...)
		return
	}
	var full, short []ink.Span
	in, warned := 0, false
	for _, l := range known {
		name := []ink.Span{l.Mark, ink.S(" "+ink.Verbatim(l.Account), ink.Plain)}
		if l.CanDelete {
			name = append(name, deletes...)
		}
		full = spaced(full, name...)
		if l.Command != "" {
			full = append(full, faint(" signed out; to sign in:"))
		}
		if l.SignedIn {
			in++
			warned = warned || l.CanDelete
			continue
		}
		short = spaced(short, name...)
		if l.Command != "" {
			short = append(short, faint(" signed out:"))
		}
	}
	if in > 0 {
		counted := []ink.Span{ink.S("✓", ink.GreenPen), ink.S(" "+strconv.Itoa(in)+" signed in", ink.Plain)}
		if warned {
			counted = append(counted, deletes...)
		}
		short = spaced(counted, short...)
	}
	line := full
	if 1+ink.SpansWidth(full) > c.end() {
		line = ink.CutSpans(short, c.end()-1)
	}
	c.run(1, y, line...)
	if cmd := h.command(); cmd != "" {
		c.put(3, y+1, ink.Verbatim(cmd), ink.CyanPen)
	}
}

// spaced is spans, then more three cells after them where they're any,
// as the logins part their accounts.
func spaced(spans []ink.Span, more ...ink.Span) []ink.Span {
	if len(spans) > 0 && len(more) > 0 {
		spans = append(spans, ink.S("   ", ink.Plain))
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
		c.put(3, y+1+len(rows), "▼ "+strconv.Itoa(more)+" more", ink.Faint)
	}
}
