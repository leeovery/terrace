package home

import (
	"time"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/screen"
)

// Plain is home as bare terrace prints it where stdout is no terminal
// (spec 3.1.3): the runs going or waiting, as home's head shows them, or a
// line saying there are none; then the logins, where they're known; at
// now, a row width wide each.
func Plain(w World, width int, now time.Time) []ink.Row {
	h := &Home{world: w, est: estateOf(w), drawnAt: now}
	runs := max(len(w.Going)*goingRows(width), 1)
	rows := runs
	if len(w.Logins) > 0 {
		rows += 1 + h.loginRows()
	}
	c := newCanvas(screen.Size{Cols: width, Rows: rows})
	if len(w.Going) == 0 {
		c.put(1, 0, "no runs going or waiting", ink.Faint)
	} else {
		h.going(c, 0, now)
	}
	if len(w.Logins) > 0 {
		h.logins(c, runs+1, now)
	}
	return c.rows
}
