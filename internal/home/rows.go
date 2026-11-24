package home

import (
	"strconv"
	"strings"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
)

// titleOf is the title and rollup of the column at level: the repo and how
// many accounts; the open account and its units, with every run that holds
// any; the open folder and its units, with its drift and the runs that
// hold every one. A count still growing says so.
func (h *Home) titleOf(level int) (name, rollup []ink.Span) {
	switch level {
	case levelAccounts:
		n := h.accountsWord() + soFar[h.world.Finding]
		return []ink.Span{ink.S(ink.Verbatim(h.world.Repo), ink.Bold)}, []ink.Span{faint(n)}
	case levelFolders:
		a, ok := h.place(levelAccounts)
		if !ok {
			return nil, nil
		}
		name = []ink.Span{ink.S(ink.Verbatim(strings.Join(a.chain, "/")), ink.Bold)}
		return name, joined([]ink.Span{faint(h.unitsOf(a))}, h.runsOf(a, 1))
	}
	f, ok := h.place(levelFolders)
	if !ok {
		return nil, nil
	}
	name = []ink.Span{ink.S(ink.Verbatim(f.chain[0]), ink.Bold)}
	for _, n := range f.chain[1:] {
		name = append(name, faint(" · "+ink.Verbatim(n)))
	}
	var drift []ink.Span
	if n := h.drifted(f); n > 0 {
		drift = []ink.Span{ink.S("▲"+strconv.Itoa(n)+" drift", ink.YellowPen)}
	}
	return name, joined([]ink.Span{faint(h.unitsOf(f))}, drift, h.runsOf(f, len(f.units)))
}

// unitsOf is how many units p holds, so far where discovery is still
// reading them.
func (h *Home) unitsOf(p place) string {
	return flow.Plural(len(p.units), "unit", "units") + soFar[h.world.reading(p.path)]
}

// soFar is what follows a count, by whether it's still growing.
var soFar = map[bool]string{true: " so far"}

// place is the row open at level, false where there's none.
func (h *Home) place(level int) (place, bool) {
	list := h.est.list(level, h.open)
	if i := at(list, h.open[level]); i >= 0 {
		return list[i], true
	}
	return place{}, false
}

// drifted is how many of p's units have drifted.
func (h *Home) drifted(p place) int {
	n := 0
	for _, at := range p.units {
		if h.world.Units[at].Drift != nil {
			n++
		}
	}
	return n
}

// runsOf are the runs that hold at least least of p's units, each by its
// mark and code, parted by " · ".
func (h *Home) runsOf(p place, least int) []ink.Span {
	held := map[seam.Code]int{}
	var holding []runs.Holding
	for _, at := range p.units {
		for _, hd := range h.world.Units[at].Holding {
			if hd.Unreadable != nil {
				continue
			}
			if held[hd.Run] == 0 {
				holding = append(holding, hd)
			}
			held[hd.Run]++
		}
	}
	var out []ink.Span
	for _, hd := range holding {
		if held[hd.Run] < least {
			continue
		}
		if len(out) > 0 {
			out = append(out, sep)
		}
		mark, _ := flow.RunMark(hd.State)
		mark.Pen.Bold = false
		out = append(out, ink.S(mark.Text+" ", mark.Pen), faint(string(hd.Run)))
	}
	return out
}

// list draws col's rows from row top, in rows rows: as many as fit, from
// where the cursor is in sight, then how many more.
func (h *Home) list(c *canvas, col column, top, rows int) {
	places := h.est.list(col.level, h.open)
	cursor := at(places, h.open[col.level])
	from, shown := window(len(places), rows, cursor)
	for i := range shown {
		h.drawRow(c, col, top+i, places[from+i], ink.Plain)
	}
	if cursor >= from && cursor < from+shown {
		h.drawOpen(c, col, top+cursor-from, places[cursor])
	}
	if more := len(places) - from - shown; more > 0 {
		c.put(col.x+2, top+shown, "▼ "+strconv.Itoa(more)+" more", ink.Faint)
	}
}

// window is which of n rows show in room rows, the cursor's among them:
// the first, and how many; where they don't all fit, a row is kept to say
// how many more are below.
func window(n, room, cursor int) (from, shown int) {
	if n <= room {
		return 0, n
	}
	shown = max(room-1, 0)
	if cursor >= shown {
		from = cursor - shown + 1
	}
	return from, min(shown, n-from)
}

// drawRow draws p, a row of col, at row y, its name in pen.
func (h *Home) drawRow(c *canvas, col column, y int, p place, pen ink.Pen) {
	switch col.level {
	case levelAccounts:
		h.accountRow(c, col.x, y, p, pen)
	case levelFolders:
		h.folderRow(c, col.x, y, p, pen)
	default:
		h.unitRow(c, col.x, y, p, pen)
	}
}

// drawOpen draws p, col's open row, at row y: its name bold, › after it
// where a column to its right shows what it holds, and where the cursor is
// in col, its mark and band.
func (h *Home) drawOpen(c *canvas, col column, y int, p place) {
	h.drawRow(c, col, y, p, ink.Bold)
	if col.level != levelUnits {
		c.put(col.x+h.openMark(col.level), y, "›", ink.AccentBold)
	}
	if col.level == h.level {
		c.cursor(col.x-1, col.edge(), y)
	}
}

// openMark is where the open row of the column at level puts its ›.
func (h *Home) openMark(level int) int {
	if level == levelAccounts {
		return h.accountCols().open
	}
	return h.folderCols().open
}

// accountColumns are where an account's row puts its mark, and its open
// mark.
type accountColumns struct{ mark, open int }

func (h *Home) accountCols() accountColumns {
	name := 0
	for _, a := range h.est.accounts {
		name = max(name, ink.Width(ink.Verbatim(strings.Join(a.chain, "/"))))
	}
	return accountColumns{mark: 2 + name + 1, open: 2 + name + 3}
}

// accountRow is an account's row from column x: its name in pen, and its
// state's mark.
func (h *Home) accountRow(c *canvas, x, y int, p place, pen ink.Pen) {
	cols := h.accountCols()
	c.put(x+2, y, ink.Verbatim(strings.Join(p.chain, "/")), pen)
	if m, ok := h.accountMark(p); ok {
		c.run(x+cols.mark, y, m)
	}
}

// accountMark is an account's state: a run waiting on a person that holds
// its units, a run going that does, or its login signed out.
func (h *Home) accountMark(p place) (ink.Span, bool) {
	going := false
	for _, at := range p.units {
		for _, hd := range h.world.Units[at].Holding {
			if hd.State.Asking() {
				return ink.S("?", ink.YellowBold), true
			}
			going = going || hd.Unreadable == nil
		}
	}
	if going {
		return ink.S("⠋", ink.AccentPen), true
	}
	for _, l := range h.world.Logins {
		if !l.SignedIn && h.world.Accounts != nil && p.path.Under(l.Dir) {
			return l.Mark, true
		}
	}
	return ink.Span{}, false
}

// folderColumns are where a folder's row puts its count, its drift and
// its open mark.
type folderColumns struct{ count, drift, open int }

func (h *Home) folderCols() folderColumns {
	a, _ := h.place(levelAccounts)
	name, count, drift := 0, 0, 2
	for _, f := range h.est.folders[a.path] {
		name = max(name, ink.Width(ink.Verbatim(f.chain[0])))
		count = max(count, ink.Width(flow.Plural(len(f.units), "unit", "units")))
		drift = max(drift, ink.Width(folderDrift(h.drifted(f))))
	}
	f := folderColumns{count: 2 + name + 1}
	f.drift = f.count + count + 2
	f.open = f.drift + drift + 2
	return f
}

// folderDrift is a folder row's count of units drifted, ▲1, empty where
// none has.
func folderDrift(n int) string {
	if n == 0 {
		return ""
	}
	return "▲" + strconv.Itoa(n)
}

// folderRow is a folder's row from column x: its first folder's name in
// pen, how many units it holds, ⠋ while they're still being found, and its
// drift.
func (h *Home) folderRow(c *canvas, x, y int, p place, pen ink.Pen) {
	cols := h.folderCols()
	c.put(x+2, y, ink.Verbatim(p.chain[0]), pen)
	count := flow.Plural(len(p.units), "unit", "units")
	c.put(x+cols.count, y, count, ink.Faint)
	if h.world.reading(p.path) {
		c.put(x+cols.count+ink.Width(count)+1, y, "⠋", ink.AccentPen)
	}
	c.put(x+cols.drift, y, folderDrift(h.drifted(p)), ink.YellowPen)
}

// unitColumns are where a unit's row puts its tier, its last apply and its
// drift.
type unitColumns struct{ tier, applied, drift int }

// The least widths of a unit row's name, tier and last apply.
const (
	leastName    = 9
	leastTier    = 10
	leastApplied = 7
)

func (h *Home) unitCols() unitColumns {
	f, _ := h.place(levelFolders)
	name, tier := leastName, leastTier
	for _, u := range h.est.units[f.path] {
		name = max(name, ink.Width(ink.Verbatim(u.chain[0])))
		tier = max(tier, ink.Width(ink.Verbatim(string(h.world.Units[u.units[0]].Tier))))
	}
	cols := unitColumns{tier: 2 + name + 2}
	cols.applied = cols.tier + tier + 2
	cols.drift = cols.applied + leastApplied + 2
	return cols
}

// unitHeadings draws the units' headings at row y.
func (h *Home) unitHeadings(c *canvas, x, y int) {
	cols := h.unitCols()
	c.put(x+2, y, "unit", ink.Faint)
	c.put(x+cols.tier, y, "tier", ink.Faint)
	c.put(x+cols.applied, y, "applied", ink.Faint)
}

// unitRow is a unit's row from column x: its name in pen, its tier and its
// last apply, faint, and ▲ where it has drifted.
func (h *Home) unitRow(c *canvas, x, y int, p place, pen ink.Pen) {
	cols := h.unitCols()
	u := h.world.Units[p.units[0]]
	c.put(x+2, y, ink.Verbatim(p.chain[0]), pen)
	c.put(x+cols.tier, y, ink.Verbatim(string(u.Tier)), ink.Faint)
	c.put(x+cols.applied, y, h.age(u.LastApply), ink.Faint)
	if u.Drift != nil {
		c.put(x+cols.drift, y, "▲", ink.YellowPen)
	}
}

// age is how long ago a unit was last applied, never where it wasn't.
func (h *Home) age(a *runs.Apply) string {
	if a == nil {
		return "never"
	}
	return flow.Age(h.drawnAt.Sub(a.At))
}
