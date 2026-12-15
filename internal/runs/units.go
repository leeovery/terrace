package runs

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// History is what the repo's kept runs say of a unit (spec 3.1.17, 3.4.14):
// its last apply, the drift its newest plan found, whether Terragrunt left
// it out, and the runs that hold it. Runs are kept 30 days (10.3.3), so
// older facts are gone.
type History struct {
	// LastApply is the newest apply of the unit, nil where no kept run
	// applied it.
	LastApply *Apply
	// Drift is what the unit's newest plan found changed outside its
	// management, nil where that plan found none, or where an apply of the
	// unit since has put it back (7.3.7).
	Drift *Drift
	// Excluded is Terragrunt's leaving the unit out of the newest kept run
	// whose report spoke of it, nil where that run took it, or no kept
	// run's report spoke of it.
	Excluded *Excluded
	// Holding are the runs that hold the unit against other applies and
	// destroys (4.2.3), newest first.
	Holding []Holding
}

// Apply is a unit's apply: when, by which run, the run's verb, and how
// that run ended, or where it stands while it's under way.
type Apply struct {
	At    time.Time
	Run   seam.Code
	Verb  config.Verb
	State seam.State
}

// Drift is the resources a unit's plan found changed outside its
// management, which its apply would put back, by their addresses, and the
// run whose plan found them, and when.
type Drift struct {
	Resources []string
	Run       seam.Code
	At        time.Time
}

// Excluded is a unit Terragrunt left out of a run, with its reason as its
// report gave it, such as its exclude block.
type Excluded struct {
	Reason string
	Run    seam.Code
}

// Holding is a run that holds a unit: its verb and where it stands, and
// the unit's changes in its latest plan, nil where that plan doesn't
// change the unit or it hasn't planned yet. Unreadable is why its record
// can't be read in full, as record.RunState's is: one whose start can't be
// read has no verb or state, and holds every unit. SignInMissing is
// whether its question can't be approved, as record.RunState's says.
type Holding struct {
	Run           seam.Code
	Verb          config.Verb
	State         seam.State
	Totals        *seam.Totals
	Unreadable    error
	SignInMissing bool
}

// Histories are what the repo's kept runs in store say of each of units,
// read from their events, never a new plan, and passing over their output
// lines. A run whose record can't be read whole says nothing of them but
// which it holds (record.RunState.HoldsUnit); one pruned as it's read says
// nothing. A record this terrace can't read past its start is an error: a
// *record.UnreadableError.
func Histories(ctx context.Context, store *record.Store, units []unit.Path) (map[unit.Path]History, error) {
	states, err := store.List(ctx)
	if err != nil {
		return nil, err
	}
	h := histories{units: units, applied: map[unit.Path]Apply{}, planned: map[unit.Path]Drift{}, covered: map[unit.Path]bool{},
		excluded: map[unit.Path]Excluded{}, holding: map[unit.Path][]Holding{}}
	for _, st := range states {
		h.hold(st)
		if st.Unreadable != nil {
			continue
		}
		entries, err := entriesOf(store, st.Code)
		if _, gone := errors.AsType[*record.NotFoundError](err); gone {
			continue
		}
		if err != nil {
			return nil, err
		}
		h.read(st, entries)
	}
	return h.each(), nil
}

// entriesOf are the events of the run with code, but its output lines.
func entriesOf(store *record.Store, code seam.Code) ([]seam.Entry, error) {
	run, err := store.Run(code)
	if err != nil {
		return nil, err
	}
	entries, err := run.Entries(seam.TypeUnitOutput)
	if err != nil {
		return nil, fmt.Errorf("read run %s's events: %w", code, err)
	}
	return entries, nil
}

// histories gathers what the runs say of units as each is read, newest
// first.
type histories struct {
	units   []unit.Path
	applied map[unit.Path]Apply
	// planned is each unit's newest plan, and what it found drifted.
	planned map[unit.Path]Drift
	// covered are the units a newer run read spoke of, whose exclusion
	// that run said: by an event of the unit's own, as a run still
	// planning records them, or in its summary's or close's unchanged or
	// excluded units. A run that has said nothing of a unit, as one that
	// failed before Terragrunt reported on it, leaves it uncovered.
	covered  map[unit.Path]bool
	excluded map[unit.Path]Excluded
	holding  map[unit.Path][]Holding
}

// hold adds the run at st to the runs holding each of the units it's
// known to hold.
func (h histories) hold(st record.RunState) {
	for _, u := range h.units {
		if st.HoldsUnit(u) {
			h.holding[u] = append(h.holding[u], Holding{Run: st.Code, Verb: st.Verb, State: st.State, Totals: totalsOf(st.Summary, u), Unreadable: st.Unreadable,
				SignInMissing: st.SignInMissing && st.AwaitsApproval()})
		}
	}
}

// read reads the run at st, whose events are entries.
func (h histories) read(st record.RunState, entries []seam.Entry) {
	r := runRead{spoke: map[unit.Path]bool{}, excluded: map[unit.Path]string{}}
	for _, e := range entries {
		switch ev := e.Event.(type) {
		case seam.UnitApplied:
			h.apply(ev.Unit, Apply{At: e.Time, Run: st.Code, Verb: st.Verb, State: st.State})
			r.spoke[ev.Unit] = true
		case seam.UnitPlanned:
			r.spoke[ev.Unit] = true
		case seam.UnitFailed:
			r.spoke[ev.Unit] = true
		case seam.UnitSkipped:
			r.spoke[ev.Unit] = true
		case seam.UnitExcluded:
			r.hear(nil, []seam.UnitExcluded{ev})
		case seam.Summary:
			h.plan(ev, st.Code, e.Time)
			r.hear(ev.Unchanged, ev.Excluded)
		case seam.ApplyStarted:
			r.applying = true
		case seam.RunFinished:
			if r.applying {
				// A unit an applied run found unchanged counts as applied (4.3.3).
				for _, u := range ev.Unchanged {
					h.apply(u, Apply{At: e.Time, Run: st.Code, Verb: st.Verb, State: st.State})
				}
			}
			r.hear(ev.Unchanged, ev.Excluded)
		}
	}
	for u := range r.spoke {
		if h.covered[u] {
			continue
		}
		h.covered[u] = true
		if reason, ok := r.excluded[u]; ok {
			h.excluded[u] = Excluded{Reason: reason, Run: st.Code}
		}
	}
}

// runRead is what a run's events say as they're read: the units its
// report spoke of, which it planned, applied, failed or skipped, found
// unchanged or left out, those it left out with their reasons, and whether
// it began to apply. A close's results speak of no unit of their own: one
// not reached is in them, which the report never named.
type runRead struct {
	spoke    map[unit.Path]bool
	excluded map[unit.Path]string
	applying bool
}

// hear hears a report's unchanged units and those it left out.
func (r runRead) hear(unchanged []unit.Path, excluded []seam.UnitExcluded) {
	for _, u := range unchanged {
		r.spoke[u] = true
	}
	for _, x := range excluded {
		r.spoke[x.Unit] = true
		r.excluded[x.Unit] = x.Reason
	}
}

// apply keeps a as u's last apply where it's the newest.
func (h histories) apply(u unit.Path, a Apply) {
	if last, ok := h.applied[u]; !ok || a.At.After(last.At) {
		h.applied[u] = a
	}
}

// plan keeps sum, recorded at at by run, as the newest plan of each unit
// it planned, with the drift it found there.
func (h histories) plan(sum seam.Summary, run seam.Code, at time.Time) {
	units := slices.Clone(sum.Unchanged)
	for _, u := range sum.Units {
		units = append(units, u.Unit)
	}
	for _, u := range units {
		if last, ok := h.planned[u]; ok && !at.After(last.At) {
			continue
		}
		d := Drift{Run: run, At: at}
		for _, f := range sum.Flags {
			if f.Kind == seam.FlagKindDrift && f.Unit == u {
				d.Resources = append(d.Resources, f.Address)
			}
		}
		h.planned[u] = d
	}
}

// each is every unit's history, as the runs read say.
func (h histories) each() map[unit.Path]History {
	out := make(map[unit.Path]History, len(h.units))
	for _, u := range h.units {
		var hist History
		applied, wasApplied := h.applied[u]
		if wasApplied {
			hist.LastApply = &applied
		}
		if d, ok := h.planned[u]; ok && len(d.Resources) > 0 && (!wasApplied || d.At.After(applied.At)) {
			hist.Drift = &d
		}
		if x, ok := h.excluded[u]; ok {
			hist.Excluded = &x
		}
		hist.Holding = h.holding[u]
		out[u] = hist
	}
	return out
}

// totalsOf are u's changes in sum, nil where sum is nil or doesn't change
// u.
func totalsOf(sum *seam.Summary, u unit.Path) *seam.Totals {
	if sum == nil {
		return nil
	}
	for _, c := range sum.Units {
		if c.Unit == u {
			t := c.Totals()
			return &t
		}
	}
	return nil
}
