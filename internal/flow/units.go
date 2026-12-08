package flow

import (
	"slices"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// status is where a unit stands, as its row words it (decision 70.1).
type status uint8

// The statuses: starting OpenTofu until Terragrunt has started a unit,
// then queued until its own turn; planning, planned, with no changes, or
// waiting for a later round; applying, applied or failed; and how a unit
// that never ran ended, or was left out.
const (
	statusStarting status = iota
	statusQueued
	statusPlanning
	statusPlanned
	statusUnchanged
	statusWaits
	statusApplying
	statusApplied
	statusFailed
	statusSkipped
	statusCancelled
	statusNotReached
	statusUnknown
	statusExcluded
)

// working reports whether a unit at st is busy, so it has a spinner and
// a clock that runs.
func (st status) working() bool {
	return st == statusStarting || st == statusPlanning || st == statusApplying
}

// unitState is a unit as the view knows it.
type unitState struct {
	path   unit.Path
	status status
	// since is when its step under way began, and took how long the step it
	// settled last took.
	since time.Time
	took  time.Duration
	// latest is OpenTofu's latest line of its step that says something of
	// progress, and lines are all of the step's lines, as they come.
	latest string
	lines  []string
	// plan is OpenTofu's text of its latest plan, changes what it changes,
	// and outputs whether it changes its outputs.
	plan    []string
	changes []seam.Change
	outputs bool
	// round is the round it was planned in last, and wait why it waits for
	// the next one, nil where it doesn't.
	round int
	wait  *seam.Wait
	// needs is the failed unit that kept it from running; failure how it
	// failed, and diagnosed whether its round's risks printed the tools'
	// diagnostic of it; result how its part in the run ended; excluded the
	// reason Terragrunt gave for leaving it out.
	needs     unit.Path
	failure   *seam.UnitFailed
	diagnosed bool
	result    *seam.Result
	excluded  string
}

// start begins a step, or begins it over as Terragrunt retries it, what
// OpenTofu said before let go: an apply's is applying from the first, and
// a plan's is starting OpenTofu until OpenTofu says anything.
func (u *unitState) start(ph seam.Phase, at time.Time) {
	u.since, u.took, u.lines, u.latest = at, 0, nil, ""
	u.status = statusStarting
	if ph == seam.PhaseApply {
		u.status = statusApplying
	}
}

// output takes a line of OpenTofu's.
func (u *unitState) output(line string) {
	line = ink.Verbatim(line)
	u.lines = append(u.lines, line)
	if l, ok := latestLine(line); ok {
		u.latest = l
	}
	if u.status == statusStarting {
		u.status = statusPlanning
	}
}

// planned settles its plan, OpenTofu's text of it kept.
func (u *unitState) planned(ev seam.UnitPlanned) {
	u.took, u.changes, u.outputs, u.wait, u.round = ev.Duration, ev.Changes, len(ev.Outputs) > 0, ev.Wait, ev.Round
	u.plan = planText(u.lines)
	switch {
	case ev.Wait != nil:
		u.status = statusWaits
	case len(ev.Changes) == 0 && len(ev.Outputs) == 0:
		u.status = statusUnchanged
	default:
		u.status = statusPlanned
	}
}

// planRead reports whether its plan's text was read whole: there is one,
// and where it changes a resource, it has the Plan line OpenTofu always
// sums the resources' changes up with.
func (u *unitState) planRead() bool {
	sums := func(l string) bool { return strings.HasPrefix(l, "Plan:") }
	return len(u.plan) > 0 && (len(u.changes) == 0 || slices.ContainsFunc(u.plan, sums))
}

// applied settles its apply; one that changed nothing, and had nothing to
// change, is unchanged.
func (u *unitState) applied(ev seam.UnitApplied) {
	u.took = ev.Duration
	if len(ev.Changes) == 0 && len(u.changes) == 0 && !u.outputs {
		u.status = statusUnchanged
		return
	}
	u.status = statusApplied
	if len(ev.Changes) > 0 {
		u.changes = ev.Changes
	}
}

// failedWith settles its step failed. A plan that failed part way keeps
// the text OpenTofu wrote of it, which show prints (decision 74).
func (u *unitState) failedWith(ev seam.UnitFailed) {
	u.took, u.status, u.failure = ev.Duration, statusFailed, &ev
	if ev.Phase == seam.PhasePlan {
		u.plan = planText(u.lines)
	}
}

// ended takes how its part in the run ended, where it never ran.
func (u *unitState) ended(r seam.Result) {
	u.result = &r
	switch r.Outcome {
	case seam.OutcomeNotReached:
		u.status = statusNotReached
	case seam.OutcomeCancelled:
		u.status = statusCancelled
	case seam.OutcomeUnknown:
		u.status = statusUnknown
	case seam.OutcomeSkipped:
		u.status, u.needs = statusSkipped, r.Needs
	case seam.OutcomeApplied, seam.OutcomeFailed:
	}
}

// shown are the units the live block's rows are of, in run order: the
// phase's, but for those with no changes, which share a line, and those
// left out.
func (v *View) shown() []*unitState {
	var out []*unitState
	for _, u := range v.units {
		if v.phase.units[u.path] && u.status != statusUnchanged && u.status != statusExcluded {
			out = append(out, u)
		}
	}
	return out
}

// liveRows writes the live block's rows of the units shown at t,
// keeping keep of them on rows of their own, the rest folded into one
// line; then the units with no changes on one line, cut at the edge.
func (v *View) liveRows(s *sheet, t Tick, keep int) {
	us := v.shown()
	kept := keptRows(us, keep)
	nameW := nameColumn(s.f, v.nameOf, us)
	var folded []*unitState
	for _, u := range us {
		if !kept[u] {
			folded = append(folded, u)
			continue
		}
		*s.line() = v.row(s.f, u, t, nameW)
		s.next()
	}
	if len(folded) > 0 {
		foldRow(s, folded)
	}
	if names := v.noChanges(); len(names) > 0 {
		text := "no changes in " + Plural(len(names), "unit", "units") + "  " + strings.Join(names, ", ")
		s.line().Put(1, markNoChanges.Text, markNoChanges.Pen)
		s.line().Put(3, ink.Cut(text, s.f.end()-3), ink.Faint)
		s.next()
	}
}

// settledRows writes the rows of the units shown as they settle at t,
// then the units with no changes on one line, wrapped.
func (v *View) settledRows(s *sheet, t Tick) {
	us := v.shown()
	nameW := nameColumn(s.f, v.nameOf, us)
	for _, u := range us {
		v.settledRow(s, u, t, nameW)
	}
	v.noChangesSettled(s)
}

// keptRows are which of us keep rows of their own where keep do: the
// failed first, then the busy, then the rest, in run order.
func keptRows(us []*unitState, keep int) map[*unitState]bool {
	rank := func(u *unitState) int {
		switch {
		case u.status == statusFailed:
			return 0
		case u.status.working():
			return 1
		}
		return 2
	}
	order := slices.Clone(us)
	slices.SortStableFunc(order, func(a, b *unitState) int { return rank(a) - rank(b) })
	kept := map[*unitState]bool{}
	for _, u := range order[:min(max(keep, 0), len(order))] {
		kept[u] = true
	}
	return kept
}

// foldRow is the units with no room for rows of their own, on one line:
// how many, and how many stand where.
func foldRow(s *sheet, us []*unitState) {
	var words []string
	counts := map[string]int{}
	for _, u := range us {
		w := headWord(u.status)
		if counts[w] == 0 {
			words = append(words, w)
		}
		counts[w]++
	}
	parts := []string{Plural(len(us), "more unit", "more units")}
	for _, w := range words {
		parts = append(parts, itoa(counts[w])+" "+w)
	}
	row := s.line()
	row.Put(1, markQuiet.Text, markQuiet.Pen)
	row.Put(3, ink.Cut(strings.Join(parts, " · "), s.f.end()-3), ink.Faint)
	s.next()
}

// headWord is a status's first word, as the fold counts it.
func headWord(st status) string {
	switch st {
	case statusStarting:
		return "starting"
	case statusQueued:
		return "queued"
	case statusPlanning:
		return "planning"
	case statusPlanned:
		return "planned"
	case statusWaits:
		return "waiting"
	case statusApplying:
		return "applying"
	case statusApplied:
		return "applied"
	case statusFailed:
		return "failed"
	case statusSkipped, statusCancelled, statusNotReached:
		return "not run"
	case statusUnknown, statusUnchanged, statusExcluded:
	}
	return "other"
}

// noChangesHead opens the line of the phase's units with no changes.
const noChangesHead = "no changes  "

// noChanges are the names of the phase's units with no changes, which
// share a line (decision 70.2).
func (v *View) noChanges() []string {
	var names []string
	for _, u := range v.units {
		if v.phase.units[u.path] && u.status == statusUnchanged {
			names = append(names, v.name(u.path))
		}
	}
	return names
}

// noChangesSettled settles the line of the phase's units with no changes,
// faint, wrapped under its first name: whole, it names them all, so it
// needs no count, where the live line, cut at the edge, has one.
func (v *View) noChangesSettled(s *sheet) {
	if names := v.noChanges(); len(names) > 0 {
		noChangesRow(s, noChangesHead+strings.Join(names, ", "))
	}
}

// noChangesRow settles a line of units with no changes, text, faint,
// wrapped under its first name.
func noChangesRow(s *sheet, text string) {
	s.line().Put(1, markNoChanges.Text, markNoChanges.Pen)
	s.wrapSpans(3, 3+ink.Width(noChangesHead), s.f.end(), []ink.Span{ink.S(text, ink.Faint)})
}

// nameColumn is the width of the names' column among us: the longest,
// but for a third of the line, never less than leastNames.
func nameColumn(f form, nameOf func(*unitState) string, us []*unitState) int {
	w := 0
	for _, u := range us {
		w = max(w, ink.Width(nameOf(u)))
	}
	return min(w, max(f.end()/3, leastNames))
}

func (v *View) nameOf(u *unitState) string { return v.name(u.path) }

// row is a unit's live status row at t (decision 70.1): its mark, its
// name bold, its status in words, OpenTofu's latest line while it's busy,
// and its clock at the right edge. Short of room, the latest line gives
// way first, then the name, cut from its start; a name longer than the
// column pushes its status on rather than be cut where its row has room.
func (v *View) row(f form, u *unitState, t Tick, nameW int) ink.Row {
	var row ink.Row
	end := f.end()
	if c := v.clockOf(u, t); c != "" {
		row.Right(end, ink.S(c, ink.Faint))
		end -= ink.Width(c) + 2
	}
	m := v.mark(u, t, true)
	row.Put(1, m.Text, m.Pen)
	words := v.statusWords(u)
	name := ink.CutPath(v.name(u.path), max(end-3-2-ink.SpansWidth(words), leastNames))
	x := row.Put(3, name, ink.Bold)
	x = max(x, 3+nameW) + 2
	x = row.Run(x, ink.CutSpans(words, end-x)...)
	if latest := u.latest; u.status.working() && latest != "" && end-x-2 > 0 {
		row.Put(x+2, ink.Cut(latest, end-x-2), ink.Faint)
	}
	return row
}

// settledRow is a unit's row as it settles into the scrollback at t: its
// mark, its name bold, its status in words, and its clock at the right
// edge, as its live row has them. Short of room, nothing is cut: the
// name and the status wrap under the status's column.
func (v *View) settledRow(s *sheet, u *unitState, t Tick, nameW int) {
	first := s.f.end()
	if c := v.clockOf(u, t); c != "" {
		s.line().Right(first, ink.S(c, ink.Faint))
		first -= ink.Width(c) + 2
	}
	m := v.mark(u, t, false)
	s.line().Put(1, m.Text, m.Pen)
	name := v.name(u.path)
	pad := ink.S(strings.Repeat(" ", max(nameW-ink.Width(name), 0)+2), ink.Plain)
	s.wrapSpans(3, 3+nameW+2, first, append([]ink.Span{ink.S(name, ink.Bold), pad}, v.statusWords(u)...))
}

// mark is a unit's mark: the spinner while it's busy and the block live,
// ✓ applied, ✗ failed, ◆ planned, and · for the rest.
func (v *View) mark(u *unitState, t Tick, live bool) ink.Span {
	switch {
	case u.status.working() && live:
		return Spin(t.Frame)
	case u.status == statusApplied:
		return markApplied
	case u.status == statusFailed:
		return markFailed
	case u.status == statusPlanned:
		return markPlanned
	}
	return markQuiet
}

// clockOf is a unit's clock: how long its step has run while it's busy,
// how long the step it settled took, and nothing where it waits or never
// ran.
func (v *View) clockOf(u *unitState, t Tick) string {
	switch u.status {
	case statusStarting, statusPlanning, statusApplying:
		return Elapsed(t.Now.Sub(u.since))
	case statusPlanned, statusWaits, statusApplied, statusFailed:
		return Elapsed(u.took)
	case statusQueued, statusUnchanged, statusSkipped, statusCancelled, statusNotReached, statusUnknown, statusExcluded:
	}
	return ""
}

// statusWords are a unit's status in words, in their pens.
func (v *View) statusWords(u *unitState) []ink.Span {
	switch u.status {
	case statusStarting:
		return []ink.Span{ink.S("starting OpenTofu", ink.Faint)}
	case statusQueued:
		return []ink.Span{ink.S("queued", ink.Faint)}
	case statusPlanning:
		return []ink.Span{ink.S("planning", ink.Plain)}
	case statusApplying:
		return []ink.Span{ink.S("applying", ink.Plain)}
	case statusPlanned:
		if len(u.changes) == 0 {
			return []ink.Span{ink.S("planned · changes its outputs", ink.Plain)}
		}
		return append([]ink.Span{ink.S("planned · ", ink.Plain)}, toWords(seam.Count(u.changes))...)
	case statusWaits:
		return []ink.Span{ink.S(v.waitsWords(u), ink.CyanPen)}
	case statusApplied:
		return []ink.Span{ink.S("applied", ink.GreenPen)}
	case statusFailed:
		return v.failedWords(u)
	case statusSkipped:
		return []ink.Span{ink.S("not run · needs "+v.name(u.needs)+", which failed", ink.Faint)}
	case statusCancelled:
		return []ink.Span{ink.S("not run · cancelled before it started", ink.Faint)}
	case statusNotReached:
		return []ink.Span{ink.S(v.notReachedWords(u), ink.Faint)}
	case statusUnknown:
		return []ink.Span{ink.S("can't tell whether it applied", ink.Faint)}
	case statusUnchanged, statusExcluded:
	}
	return nil
}

// waitsWords are why a unit waits for the next round.
func (v *View) waitsWords(u *unitState) string {
	why := "waits for round " + itoa(u.round+1)
	from := make([]string, len(u.wait.From))
	for i, p := range u.wait.From {
		from[i] = v.name(p)
	}
	switch u.wait.Reason {
	case seam.WaitReasonMockOutputs:
		return why + " · needs " + strings.Join(from, ", ") + " applied first"
	case seam.WaitReasonOutputChange:
		return why + " · reads " + strings.Join(from, ", ") + "'s new outputs"
	case seam.WaitReasonDependency, seam.WaitReasonStale:
	}
	return why + " · " + waits(u.wait, v.name)
}

// failedWords are a failed unit's status: failed, and where its apply
// failed part of the way, how much applied and what didn't.
func (v *View) failedWords(u *unitState) []ink.Span {
	out := []ink.Span{ink.S("failed", ink.RedBold)}
	f := u.failure
	if f == nil || f.Phase != seam.PhaseApply || f.Planned == 0 {
		return out
	}
	more := []string{appliedOf(f.Applied, f.Planned)}
	for _, c := range f.NotApplied {
		more = append(more, ink.Verbatim(c.Address)+" "+notDone(c.Kind))
	}
	return append(out, ink.S(" · "+strings.Join(more, " · "), ink.Faint))
}

// notReachedWords say why a unit the run never reached didn't apply: its
// plan read mock outputs the run never makes real, or the round it waited
// for never started, named.
func (v *View) notReachedWords(u *unitState) string {
	switch r := u.result; {
	case r != nil && r.Mocks != nil:
		return "not run · its plan used mock outputs this run doesn't apply"
	case r != nil && r.Round > v.phase.round:
		return "not run · round " + itoa(r.Round) + " never started"
	case u.wait != nil:
		return "not run · round " + itoa(u.round+1) + " never started"
	}
	return "not run"
}

func appliedOf(applied, planned int) string {
	return itoa(applied) + " of " + Plural(planned, "change", "changes") + " applied"
}

// toWords are a plan's counts as OpenTofu words them, those it has none
// of left out: 1 to add, 2 to change.
func toWords(t seam.Totals) []ink.Span {
	var out []ink.Span
	for _, k := range seam.ChangeKinds() {
		n := t.Of(k)
		if n == 0 {
			continue
		}
		if len(out) > 0 {
			out = append(out, ink.S(", ", ink.Plain))
		}
		out = append(out, ink.S(itoa(n), countPen(k)), ink.S(" to "+string(k), ink.Plain))
	}
	return out
}

// countPen is the pen a count of kind k is drawn in.
func countPen(k seam.ChangeKind) ink.Pen {
	if k == seam.ChangeKindChange {
		return ink.YellowPen
	}
	return ChangeMark(k).Pen
}
