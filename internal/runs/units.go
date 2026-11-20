package runs

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// History is what the repo's kept runs say of a unit (spec 3.1.17, 3.4.14):
// its last apply, the drift its newest plan found, and the runs that hold
// it. Runs are kept 30 days (10.3.3), so older facts are gone.
type History struct {
	// LastApply is the newest apply of the unit, nil where no kept run
	// applied it.
	LastApply *Apply
	// Drift is what the unit's newest plan found changed outside its
	// management, nil where that plan found none, or where an apply of the
	// unit since has put it back (7.3.7).
	Drift *Drift
	// Holding are the runs under way over the unit, newest first.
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

// Holding is a run under way over a unit: its verb and where it stands,
// and the unit's changes in its latest plan, nil where that plan doesn't
// change the unit or it hasn't planned yet.
type Holding struct {
	Run    seam.Code
	Verb   config.Verb
	State  seam.State
	Totals *seam.Totals
}

// Histories are what the repo's kept runs in store say of each of units,
// read from their events: never a new plan. A run whose record can't be
// read whole says nothing of them.
func Histories(ctx context.Context, store *record.Store, units []unit.Path) (map[unit.Path]History, error) {
	states, err := store.List(ctx)
	if err != nil {
		return nil, err
	}
	h := histories{units: units, applied: map[unit.Path]Apply{}, planned: map[unit.Path]Drift{}, holding: map[unit.Path][]Holding{}}
	for _, st := range states {
		if st.Unreadable != nil {
			continue
		}
		run, err := store.Run(st.Code)
		if err != nil {
			return nil, err
		}
		entries, err := run.Entries()
		if err != nil {
			return nil, fmt.Errorf("read run %s's events: %w", st.Code, err)
		}
		h.read(st, entries)
	}
	return h.each(), nil
}

// histories gathers what the runs say of units as each is read.
type histories struct {
	units   []unit.Path
	applied map[unit.Path]Apply
	// planned is each unit's newest plan, and what it found drifted.
	planned map[unit.Path]Drift
	holding map[unit.Path][]Holding
}

// read reads the run at st, whose events are entries.
func (h histories) read(st record.RunState, entries []seam.Entry) {
	for _, e := range entries {
		switch ev := e.Event.(type) {
		case seam.UnitApplied:
			h.apply(ev.Unit, Apply{At: e.Time, Run: st.Code, Verb: st.Verb, State: st.State})
		case seam.Summary:
			h.plan(ev, st.Code, e.Time)
		}
	}
	if !st.Live() {
		return
	}
	for _, u := range st.UnitPaths() {
		if slices.Contains(h.units, u) {
			h.holding[u] = append(h.holding[u], Holding{Run: st.Code, Verb: st.Verb, State: st.State, Totals: totalsOf(st.Summary, u)})
		}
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
