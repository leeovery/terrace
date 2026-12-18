package flow

import (
	"slices"
	"time"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// Record is a run's record as show prints it (decision 72): the run as
// its view settles it where no live block shows and no key is read, as
// watch prints it, or one unit's plans, or one resource's block.
type Record struct {
	Entries []seam.Entry
	// Options word the run as its view does. Its clock, where it has one,
	// is the time a run still going is printed at.
	Options Options
}

// view is show's view of the run, which reads no keys, as plain output's
// does.
func (r Record) view() *View {
	opt := r.Options
	opt.KeysUnread, opt.Showing = true, true
	return NewView(opt)
}

// Rows are the run laid out at a terminal width columns wide, every row
// its view has settled: the title and its line, each round's plan with
// its risks and outcome, the apply's rows and the close. A run that waits
// on a person ends on what it waits for, as watch's view of it does; one
// still going on its live rows as they stand, that it goes on, and where
// to follow it.
func (r Record) Rows(width int) []ink.Row {
	v := r.view()
	var rows []ink.Row
	for _, e := range r.Entries {
		rows = append(rows, v.Settle(e, width)...)
		rows = append(rows, v.SettleTitle(width)...)
	}
	switch {
	case v.Waiting():
		rows = append(rows, v.Waits(width)...)
	case !v.Finished():
		rows = append(rows, v.goesOn(r.now(), width)...)
	}
	return rows
}

// now is the time the run is printed at: the view's clock, or else the
// time of the record's last entry.
func (r Record) now() time.Time {
	if r.Options.Now != nil {
		return r.Options.Now()
	}
	if len(r.Entries) == 0 {
		return time.Time{}
	}
	return r.Entries[len(r.Entries)-1].Time
}

// UnitRows are unit p's plans laid out at a terminal width columns wide,
// under the run's title: for each round that planned it, its row, with
// OpenTofu's text of its plan under it where the plan changes anything,
// the round named where the run has more than one. A plan that failed
// part way has the text OpenTofu wrote before it failed, then the tools'
// diagnostic. A unit no round planned has its row as the run left it.
func (r Record) UnitRows(p unit.Path, width int) []ink.Row {
	v, plans := r.plansOf(p)
	s := v.titleSheet(width)
	if len(plans) == 0 {
		v.unplanned(s, p, r.now())
	}
	for i := range plans {
		u := &plans[i]
		v.planRow(s, u)
		switch {
		case u.status == statusFailed:
			v.failedPlan(s, u)
		case u.changesAny():
			v.planLines(s, u)
		}
	}
	return s.done()
}

// ResourceRows are the resource at address in unit p laid out at a
// terminal width columns wide, under the run's title: the unit's row as
// round planned it, then each block of OpenTofu's text of that plan
// headed with the address. Where no heading names it, the unit's whole
// text follows a faint line that says so. Where round didn't plan the
// unit, its row is as the run left it.
func (r Record) ResourceRows(p unit.Path, round int, address string, width int) []ink.Row {
	v, plans := r.plansOf(p)
	s := v.titleSheet(width)
	var u *unitState
	for i := range slices.Backward(plans) {
		if plans[i].round == round {
			u = &plans[i]
			break
		}
	}
	if u == nil {
		v.unplanned(s, p, r.now())
		return s.done()
	}
	v.planRow(s, u)
	blocks := resourceBlocks(u.plan, address)
	switch {
	case len(blocks) > 0 && u.planRead():
		textLines(s, blocks)
		return s.done()
	case u.planRead():
		s.groups(3, []group{
			{ink.S("OpenTofu's plan has no section for "+ink.Verbatim(address)+" alone", ink.Faint)},
			{ink.S("here's its unit's whole plan", ink.Faint)},
		})
	}
	v.planLines(s, u)
	return s.done()
}

// plansOf is the run's view at its record's end, and unit p as each of
// its plans settled it, in order, a plan that failed among them.
func (r Record) plansOf(p unit.Path) (*View, []unitState) {
	v := r.view()
	var plans []unitState
	for _, e := range r.Entries {
		v.Settle(e, MostWidth)
		if plannedIn(e.Event, p) {
			plans = append(plans, *v.unit(p))
		}
	}
	return v, plans
}

// plannedIn reports whether ev ends a plan of unit p: planned, or failed
// while planning.
func plannedIn(ev seam.Event, p unit.Path) bool {
	switch ev := ev.(type) {
	case seam.UnitPlanned:
		return ev.Unit == p
	case seam.UnitFailed:
		return ev.Unit == p && ev.Phase == seam.PhasePlan
	}
	return false
}

// failedPlan lays out what a plan that failed part way left: OpenTofu's
// text of it, where it wrote any, then the tools' diagnostic, after a
// blank row.
func (v *View) failedPlan(s *sheet, u *unitState) {
	textLines(s, u.plan)
	if u.failure != nil && len(u.failure.Diagnostic) > 0 {
		s.gap(1)
		diagnostic(s, trimBlank(u.failure.Diagnostic))
	}
}

// titleSheet is a sheet at a terminal width columns wide that opens on the
// run's title, and the line under it of the run as a whole.
func (v *View) titleSheet(width int) *sheet {
	s := newSheet(v.form(width))
	v.title(s, v.runFacts())
	return s
}

// unplanned lays out unit p, which no plan of the run's settled, as the
// run left it at now, after a blank row.
func (v *View) unplanned(s *sheet, p unit.Path, now time.Time) {
	s.gap(1)
	v.lone(s, v.unit(p), Tick{Now: now})
}

// planRow lays out a unit's row as a plan of it settled it, after a blank
// row, and under the round that planned it where the run has more than
// one.
func (v *View) planRow(s *sheet, u *unitState) {
	s.gap(1)
	if v.rounds > 1 {
		factsLine(s, []string{"round " + itoa(u.round) + " of " + itoa(v.rounds)})
	}
	v.lone(s, u, Tick{})
}

// lone lays out a unit on its own as the view settles it at t: one with
// no changes on the line of units with no changes, one left out on its
// excluded row with why, and any other on its row, its names' column its
// own name's.
func (v *View) lone(s *sheet, u *unitState, t Tick) {
	switch u.status {
	case statusUnchanged:
		noChangesRow(s, noChangesHead+v.name(u.path))
	case statusExcluded:
		v.excludedRow(s, u.path, u.excluded)
	case statusStarting, statusQueued, statusPlanning, statusPlanned, statusWaits, statusApplying, statusApplied,
		statusFailed, statusSkipped, statusCancelled, statusNotReached, statusUnknown:
		v.settledRow(s, u, t, nameColumn(s.f, v.nameOf, []*unitState{u}))
	}
}

// changesAny reports whether the unit's plan changes anything: a
// resource, or its outputs.
func (u *unitState) changesAny() bool { return len(u.changes) > 0 || u.outputs }
