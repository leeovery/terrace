package flow

import (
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

// view is a view of the run that reads no keys, as plain output's does.
func (r Record) view() *View {
	opt := r.Options
	opt.KeysUnread = true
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
// the round named where the run has more than one. A unit no round
// planned has its row as the run left it.
func (r Record) UnitRows(p unit.Path, width int) []ink.Row {
	v, plans := r.plansOf(p)
	s := v.titleSheet(width)
	for i := range plans {
		u := &plans[i]
		v.planRow(s, u)
		if u.changesAny() {
			v.planLines(s, u)
		}
	}
	if len(plans) == 0 {
		s.gap(1)
		v.lone(s, v.unit(p), Tick{Now: r.now()})
	}
	return s.done()
}

// ResourceRows are the resource at address in unit p laid out at a
// terminal width columns wide, under the run's title: the unit's row in
// the latest round that planned it, then each block of OpenTofu's text of
// that plan headed with the address. Where no heading names it, the
// unit's whole text follows a faint line that says so.
func (r Record) ResourceRows(p unit.Path, address string, width int) []ink.Row {
	v, plans := r.plansOf(p)
	s := v.titleSheet(width)
	if len(plans) == 0 {
		s.gap(1)
		v.lone(s, v.unit(p), Tick{Now: r.now()})
		return s.done()
	}
	u := &plans[len(plans)-1]
	v.planRow(s, u)
	blocks := resourceBlocks(u.plan, address)
	switch {
	case len(blocks) > 0:
		for _, l := range blocks {
			s.line().Run(3, planSpans(l)...)
			s.next()
		}
		return s.done()
	case len(u.plan) > 0:
		s.groups(3, []group{
			{ink.S("no block of its own for "+ink.Verbatim(address), ink.Faint)},
			{ink.S("its unit's whole plan", ink.Faint)},
		})
	}
	v.planLines(s, u)
	return s.done()
}

// plansOf is the run's view at its record's end, and unit p as each of
// its plans settled it, in order.
func (r Record) plansOf(p unit.Path) (*View, []unitState) {
	v := r.view()
	var plans []unitState
	for _, e := range r.Entries {
		v.Settle(e, MostWidth)
		if ev, ok := e.Event.(seam.UnitPlanned); ok && ev.Unit == p {
			plans = append(plans, *v.unit(p))
		}
	}
	return v, plans
}

// titleSheet is a sheet at a terminal width columns wide that opens on the
// run's title, and the line under it of the run as a whole.
func (v *View) titleSheet(width int) *sheet {
	s := newSheet(v.form(width))
	v.title(s, v.runFacts())
	return s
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

// lone lays out a unit's settled row on its own, its names' column its
// own name's.
func (v *View) lone(s *sheet, u *unitState, t Tick) {
	v.settledRow(s, u, t, nameColumn(s.f, v.nameOf, []*unitState{u}))
}

// changesAny reports whether the unit's plan changes anything: a
// resource, or its outputs.
func (u *unitState) changesAny() bool { return len(u.changes) > 0 || u.outputs }
