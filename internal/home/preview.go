package home

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// labelW is the column the unit under the cursor's labels take.
const labelW = 11

// runLabel leads the label of the line of a run that holds the unit, its
// changes listed under it.
const runLabel = "run "

// line is a line of the unit under the cursor: its label, faint, what it
// says, and what joins it where there's room, after " · ".
type line struct {
	label string
	parts []ink.Span
	more  []ink.Span
}

// shown is the unit under the cursor as home shows it: its name and its
// folder, its lines, and its changes in a run that holds it.
type shown struct {
	name, folder string
	lines        []line
	changes      []seam.Change
}

// shownUnit is the unit at p as the unit under the cursor shows it, at
// now; false where there's none.
func (h *Home) shownUnit(p unit.Path, now time.Time) (shown, bool) {
	i := slices.IndexFunc(h.world.Units, func(u lists.Unit) bool { return u.Path == p })
	if i < 0 {
		return shown{}, false
	}
	u := h.world.Units[i]
	s := shown{name: h.est.nameOf(p), folder: folderOf(p)}
	tier := line{label: "tier", parts: []ink.Span{ink.S(ink.Verbatim(string(u.Tier)), ink.Plain)}}
	if words := policy(u.Levels); words != "" {
		tier.more = []ink.Span{faint(words)}
	}
	s.lines = append(s.lines, tier, line{label: "applied", parts: applied(u.LastApply, now)})
	if d := u.Drift; d != nil {
		s.lines = append(s.lines, h.drift(d, now))
	}
	if hd, ok := firstHolding(u); ok {
		s.lines = append(s.lines, holding(hd))
		s.changes = h.changesIn(hd.Run, p)
	}
	if len(u.Needs) > 0 {
		s.lines = append(s.lines, line{label: "needs", parts: h.named(u.Needs)})
	}
	if by := h.neededBy(p); len(by) > 0 {
		s.lines = append(s.lines, line{label: "needed by", parts: h.named(by)})
	}
	return s, true
}

// folderOf is the folder p sits in, as a path from the root.
func folderOf(p unit.Path) string {
	if parent, ok := p.Parent(); ok && !parent.IsRoot() {
		return ink.Verbatim(parent.String())
	}
	return "."
}

// policy is what levels need of a person, in words: the verbs that need
// the same, together.
func policy(l seam.TierLevels) string {
	if l.Apply == "" || l.Destroy == "" {
		return ""
	}
	if l.Apply == l.Destroy {
		return "apply and destroy " + needs[l.Apply].both
	}
	return "apply " + needs[l.Apply].one + ", destroy " + needs[l.Destroy].one
}

// needs is what each level needs, said of two verbs, and of one.
var needs = map[config.Level]struct{ both, one string }{
	config.LevelHuman: {"need you", "needs you"},
	config.LevelAllow: {"need no approval", "needs no approval"},
	config.LevelNever: {"never run here", "never runs here"},
}

// applied is a unit's last apply: how long ago, the run that made it, and
// how that run ended; that there's none on record where no kept run
// applied it.
func applied(a *runs.Apply, now time.Time) []ink.Span {
	if a == nil {
		return []ink.Span{faint("no apply on record")}
	}
	mark, _ := flow.RunMark(a.State)
	return []ink.Span{ink.S(flow.Age(now.Sub(a.At)), ink.Plain), faint(" in run "), ink.S(string(a.Run), ink.Plain),
		ink.S(" "+mark.Text, mark.Pen)}
}

// drift is a unit's drift line: the first resource changed outside it and
// how many more, then when it was found and by which run.
func (h *Home) drift(d *runs.Drift, now time.Time) line {
	l := line{label: "drift", parts: []ink.Span{ink.S("▲ ", ink.YellowPen)}}
	if len(d.Resources) > 0 {
		l.parts = append(l.parts, ink.S(ink.Verbatim(d.Resources[0]), ink.Plain))
	}
	if more := len(d.Resources) - 1; more > 0 {
		l.parts = append(l.parts, faint(" +"+strconv.Itoa(more)))
	}
	when := "at " + flow.Clock(d.At, h.world.zone())
	if !sameDay(now, d.At, h.world.zone()) {
		when = flow.Age(now.Sub(d.At))
	}
	l.more = []ink.Span{faint("found " + when + " by run " + string(d.Run))}
	return l
}

// firstHolding is the first readable run that holds u.
func firstHolding(u lists.Unit) (runs.Holding, bool) {
	for _, hd := range u.Holding {
		if hd.Unreadable == nil {
			return hd, true
		}
	}
	return runs.Holding{}, false
}

// holding is the line of a run that holds a unit: what it plans for it,
// and where the run stands, joining them where there's room: what it waits
// on the person for, or that its plan can still be applied, yellow; or its
// state, faint.
func holding(hd runs.Holding) line {
	l := line{label: runLabel + string(hd.Run), parts: []ink.Span{stands(hd)}}
	if hd.Totals != nil && !hd.Totals.IsZero() {
		l.parts, l.more = flow.CountSpans(*hd.Totals), l.parts
	}
	return l
}

// stands is where a run that holds a unit stands, as the unit under the
// cursor says it.
func stands(hd runs.Holding) ink.Span {
	switch hd.State {
	case seam.StateWaiting:
		if hd.SignInMissing {
			return ink.S(flow.SignInMissing, ink.YellowPen)
		}
		return ink.S("waits for your approval", ink.YellowPen)
	case seam.StateSigningIn:
		return ink.S("waits for your delete sign-in", ink.YellowPen)
	case seam.StatePlanned:
		if hd.SignInMissing {
			return ink.S(flow.SignInMissing, ink.YellowPen)
		}
		return ink.S("can still be applied", ink.YellowPen)
	case seam.StatePlanning, seam.StateApplying, seam.StateDestroying, seam.StateCancelling, seam.StateDone,
		seam.StateFailed, seam.StateCancelled, seam.StateRejected, seam.StateExpired:
	}
	return faint(string(hd.State))
}

// changesIn are the unit at p's changes in the plan of run code, where
// it's going or waiting.
func (h *Home) changesIn(code seam.Code, p unit.Path) []seam.Change {
	r := h.world.running(code)
	if r == nil || r.Summary == nil {
		return nil
	}
	for _, u := range r.Summary.Units {
		if u.Unit == p {
			return u.Changes
		}
	}
	return nil
}

// neededBy are the units that read p's outputs.
func (h *Home) neededBy(p unit.Path) []unit.Path {
	var out []unit.Path
	for _, u := range h.world.Units {
		if slices.Contains(u.Needs, p) {
			out = append(out, u.Path)
		}
	}
	return out
}

// named are units by their names, parted by faint commas.
func (h *Home) named(ps []unit.Path) []ink.Span {
	var out []ink.Span
	for i, p := range ps {
		if i > 0 {
			out = append(out, faint(", "))
		}
		out = append(out, ink.S(ink.Verbatim(h.est.nameOf(p)), ink.Plain))
	}
	return out
}

// box is where the unit under the cursor is drawn: from column x and row
// y, ending before end, in rows rows; short where its changes' addresses
// lose their provider's prefix.
type box struct {
	x, y, end, rows int
	short           bool
}

// room is the cells a line's value has.
func (b box) room() int { return b.end - b.x - labelW }

// laidOut are s's lines in b: what joins a line where there's room, else
// under it, wrapped under itself (decision 76), where there are rows for
// it whole, else goes; its changes after the line of the run that holds
// it, where rows are left for every one. Each row what goes under a line
// wraps to takes a row.
func (s shown) laidOut(b box) []line {
	need := len(s.lines)
	var out []line
	for _, l := range s.lines {
		under := wrapped(l.more, b.room())
		switch {
		case l.more != nil && ink.SpansWidth(l.parts)+ink.Width(sep.Text)+ink.SpansWidth(l.more) <= b.room():
			out = append(out, line{label: l.label, parts: joined(l.parts, l.more)})
		case l.more != nil && need+len(under) <= b.rows:
			out = append(append(out, line{label: l.label, parts: l.parts}), under...)
			need += len(under)
		default:
			out = append(out, line{label: l.label, parts: l.parts})
		}
	}
	if len(s.changes) > 0 && b.rows-len(out) >= len(s.changes) {
		at := slices.IndexFunc(out, func(l line) bool { return strings.HasPrefix(l.label, runLabel) }) + 1
		for at > 0 && at < len(out) && out[at].label == "" {
			at++
		}
		var items []line
		for _, ch := range bySeverity(s.changes) {
			items = append(items, line{parts: b.item(ch)})
		}
		out = slices.Insert(out, at, items...)
	}
	return out[:min(len(out), max(b.rows, 0))]
}

// wrapped are the rows more takes in room cells, broken at its spaces, in
// its first span's pen.
func wrapped(more []ink.Span, room int) []line {
	if len(more) == 0 {
		return nil
	}
	var out []line
	for _, w := range ink.Wrap(text(more), max(room, 1)) {
		out = append(out, line{parts: []ink.Span{ink.S(w, more[0].Pen)}})
	}
	return out
}

// draw draws s's lines in b.
func (s shown) draw(c *canvas, b box) {
	for i, l := range s.laidOut(b) {
		c.put(b.x, b.y+i, l.label, ink.Faint)
		c.run(b.x+labelW, b.y+i, ink.CutSpans(l.parts, b.room())...)
	}
}

// sameDay reports whether a and b fall on the same day in zone.
func sameDay(a, b time.Time, zone *time.Location) bool {
	ay, am, ad := a.In(zone).Date()
	by, bm, bd := b.In(zone).Date()
	return ay == by && am == bm && ad == bd
}

// severity is the order changes are listed in, most serious first.
var severity = []seam.ChangeKind{
	seam.ChangeKindReplace, seam.ChangeKindDestroy, seam.ChangeKindChange, seam.ChangeKindAdd,
	seam.ChangeKindImport, seam.ChangeKindMove, seam.ChangeKindForget,
}

func bySeverity(changes []seam.Change) []seam.Change {
	out := slices.Clone(changes)
	slices.SortStableFunc(out, func(a, b seam.Change) int {
		return cmp.Compare(slices.Index(severity, a.Kind), slices.Index(severity, b.Kind))
	})
	return out
}

// item is a change as a line's value in b: its mark, its address faint,
// then the attributes that change. Short of room, its provider's prefix
// goes from its address where b is short; then its attributes go from the
// end, whole; then its address is cut from its start at a word.
func (b box) item(ch seam.Change) []ink.Span {
	room := b.room()
	addr := ink.Verbatim(ch.Address)
	if b.short {
		addr = withoutProvider(addr)
	}
	var attrs []string
	for _, a := range ch.Attributes {
		attrs = append(attrs, ink.Verbatim(a.Name))
	}
	spans := func(addr string, attrs string) []ink.Span {
		out := []ink.Span{flow.ChangeMark(ch.Kind), ink.S(" ", ink.Plain), faint(addr)}
		if attrs != "" {
			out = append(out, ink.S(" "+attrs, ink.Plain))
		}
		return out
	}
	for n := len(attrs); n >= 0; n-- {
		words := strings.Join(attrs[:n], ", ")
		if n < len(attrs) && n > 0 {
			words += ", …"
		}
		if p := spans(addr, words); ink.SpansWidth(p) <= room {
			return p
		}
	}
	return spans(cutAddress(addr, room-2), "")
}

// withoutProvider is addr less its resource type's provider prefix: aws_
// from aws_db_instance.main.
func withoutProvider(addr string) string {
	typ, _, ok := strings.Cut(addr, ".")
	if !ok {
		return addr
	}
	if _, rest, ok := strings.Cut(typ, "_"); ok {
		return rest + addr[len(typ):]
	}
	return addr
}

// cutAddress is addr in n cells: whole where it fits, else cut from its
// start at a word, keeping its end: …policy.snapshot_export.
func cutAddress(addr string, n int) string {
	if ink.Width(addr) <= n {
		return addr
	}
	r := []rune(addr)
	for i := 1; i < len(r); i++ {
		if (r[i-1] == '_' || r[i-1] == '.') && len(r)-i+1 <= n {
			return "…" + string(r[i:])
		}
	}
	return ink.CutLeft(addr, n)
}
