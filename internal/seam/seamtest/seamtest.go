// Package seamtest plays the frames' worlds as fixed events, as a run's
// record holds them: k7f2, the agent's apply of acme-prod/production in two
// rounds; its failure; p2g7, an apply that needs no approval; and h3w8, the
// click-only apply that expired (design/paper/round3/round3.py). Every view
// of a run draws from it in its tests. It is test support: only tests
// import it.
package seamtest

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// Run is a run's events, in the order its record holds them.
type Run struct {
	Entries []seam.Entry
	// Shown is when each round's summary is drawn in the run's frames, by
	// round, which its expiry counts down from.
	Shown map[int]time.Time
}

// ShownAt is when e is drawn in the run's frames: a summary as Shown has
// it, anything else at its own time.
func (r Run) ShownAt(e seam.Entry) time.Time {
	if sum, ok := e.Event.(seam.Summary); ok {
		if t, ok := r.Shown[sum.Round]; ok {
			return t
		}
	}
	return e.Time
}

// SignInMissing is the run where the delete sign-in its tier names isn't
// set up: each question that needs it says nothing can approve it (5.1.6).
func (r Run) SignInMissing() Run {
	return r.mapped(func(ev seam.Event) seam.Event {
		if w, ok := ev.(seam.ApprovalWaiting); ok && w.Needs == seam.NeedClickAndSignin {
			w.SignInMissing = true
			return w
		}
		return ev
	})
}

// AsPlan is the run as a person's plan: its first question the offer to
// apply its own saved plan, and once that's taken, an apply's.
func (r Run) AsPlan() Run {
	return r.mapped(func(ev seam.Event) seam.Event {
		if start, ok := ev.(seam.RunStarted); ok {
			start.Verb, start.By = config.VerbPlan, seam.ByYou
			return start
		}
		return ev
	})
}

// Needing is the run whose every summary and question needs need.
func (r Run) Needing(need seam.Need) Run {
	return r.mapped(func(ev seam.Event) seam.Event {
		switch ev := ev.(type) {
		case seam.Summary:
			ev.Needs = need
			return ev
		case seam.ApprovalWaiting:
			ev.Needs = need
			return ev
		}
		return ev
	})
}

// mapped is the run with each of its events as f makes it.
func (r Run) mapped(f func(seam.Event) seam.Event) Run {
	out := Run{Entries: slices.Clone(r.Entries), Shown: r.Shown}
	for i, e := range out.Entries {
		out.Entries[i].Event = f(e.Event)
	}
	return out
}

// After is the run's events recorded after t.
func (r Run) After(t time.Time) []seam.Entry {
	for i, e := range r.Entries {
		if e.Time.After(t) {
			return r.Entries[i:]
		}
	}
	return nil
}

// Until is the run's events recorded at or before t: the run as a view
// sees it at t.
func (r Run) Until(t time.Time) []seam.Entry {
	var out []seam.Entry
	for _, e := range r.Entries {
		if e.Time.After(t) {
			break
		}
		out = append(out, e)
	}
	return out
}

// Names are the names a view of the run must never cut where there's
// room: each unit's, and each address its plans change.
func (r Run) Names() []string {
	var names []string
	for _, e := range r.Entries {
		switch ev := e.Event.(type) {
		case seam.RunStarted:
			for _, u := range ev.Units {
				names = append(names, u.Name)
			}
		case seam.UnitPlanned:
			for _, c := range ev.Changes {
				names = append(names, c.Address)
			}
		}
	}
	return names
}

// Day is the frames' day; Zone the zone their clock times read in.
var (
	Zone = time.UTC
	Day  = time.Date(2026, time.November, 17, 0, 0, 0, 0, Zone)
)

// At is the frames' day at hh:mm:ss.
func At(hh, mm int, ss float64) time.Time {
	return Day.Add(time.Duration(hh)*time.Hour + time.Duration(mm)*time.Minute + seconds(ss))
}

func seconds(s float64) time.Duration { return time.Duration(math.Round(s * float64(time.Second))) }

// script builds a run's events, each at its time, in time order however
// they were added; events at one time keep the order they were added in.
type script struct {
	entries []seam.Entry
}

func (s *script) at(t time.Time, ev seam.Event) {
	s.entries = append(s.entries, seam.Entry{Time: t, Event: ev})
}

func (s *script) run(shown map[int]time.Time) Run {
	out := slices.Clone(s.entries)
	slices.SortStableFunc(out, func(a, b seam.Entry) int { return a.Time.Compare(b.Time) })
	return Run{Entries: out, Shown: shown}
}

// path is the unit path p names, which must be one.
func path(p string) unit.Path {
	u, err := unit.ParsePath(p)
	if err != nil {
		panic(fmt.Sprintf("seamtest: %q is no unit path: %v", p, err))
	}
	return u
}

// change is a change of kind k to address, changing attrs.
func change(k seam.ChangeKind, address string, attrs ...string) seam.Change {
	c := seam.Change{Kind: k, Address: address, Imports: k == seam.ChangeKindImport}
	for _, a := range attrs {
		c.Attributes = append(c.Attributes, seam.Attribute{Name: a})
	}
	return c
}

func add(address string, attrs ...string) seam.Change {
	return change(seam.ChangeKindAdd, address, attrs...)
}

func update(address string, attrs ...string) seam.Change {
	return change(seam.ChangeKindChange, address, attrs...)
}

func destroy(address string) seam.Change { return change(seam.ChangeKindDestroy, address) }

// timed is a unit and how long it took, or has run.
type timed struct {
	unit string
	took time.Duration
}

func t(unit string, took float64) timed { return timed{unit, seconds(took)} }

func mt(unit string, minutes int, s float64) timed {
	return timed{unit, time.Duration(minutes)*time.Minute + seconds(s)}
}
