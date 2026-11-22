package record

import (
	"slices"

	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// Tally is what a run's units came to, as its close says (3.4.26, 4.6.4):
// each unit's result, what applied, what's unchanged and what Terragrunt
// left out. It takes the run's unit events in the order they're recorded:
// the run's process takes each it writes, whether or not the record took
// it, and the record those a run whose process has gone left in its events
// file. Each unit's latest word in a round stands: a unit settles as it
// finishes, and Terragrunt's report at the round's end replaces that word
// with its own. What no event says, the run's process adds itself: a result
// Terragrunt reported cancelled or unknown, whether an apply changed
// nothing as OpenTofu's counts say, a plan read before its event is
// written, a unit its stale plan sends on to a round the run may never
// reach, and the account guard's refusals.
type Tally struct {
	results   []seam.Result
	unchanged map[unit.Path]bool
	excluded  []seam.UnitExcluded
	rounds    map[int]*roundTally
	// plans are each unit's latest plan.
	plans map[unit.Path]plannedIn
	// waits are the round each unit that waits for a later one waits for.
	waits   map[unit.Path]int
	refused map[unit.Path]*seam.AccountMismatch
}

// roundTally is what a round's events say of it: whether its apply began
// and finished, and what it applied, as its finish counts it, or until
// then each unit's apply, which a later word of the unit takes back.
type roundTally struct {
	began, finished bool
	finishTotals    seam.Totals
	units           map[unit.Path]seam.Totals
}

// totals are what the round applied.
func (r *roundTally) totals() seam.Totals {
	if r.finished {
		return r.finishTotals
	}
	var t seam.Totals
	for _, u := range r.units {
		t = t.Plus(u)
	}
	return t
}

// plannedIn is a unit's plan: its round, and how many changes it holds.
type plannedIn struct {
	round, changes int
}

// Settled is what a run's close says of its units.
type Settled struct {
	Results   []seam.Result
	Totals    seam.Totals
	Unchanged []unit.Path
	Excluded  []seam.UnitExcluded
}

// NewTally is a tally of a run that has recorded nothing yet.
func NewTally() *Tally {
	return &Tally{
		unchanged: map[unit.Path]bool{},
		rounds:    map[int]*roundTally{},
		plans:     map[unit.Path]plannedIn{},
		waits:     map[unit.Path]int{},
		refused:   map[unit.Path]*seam.AccountMismatch{},
	}
}

// Take takes e, the run's next event: a unit's plan, apply, failure, skip
// or exclusion, and a round's apply begun or finished. It passes over
// every other. A unit's plan, apply, failure or skip replaces what an
// earlier one said of its outcome in the round, and its exclusion whatever
// the tally held of it, which can only be of the round Terragrunt leaves it
// out of, a unit with a result going on to no later round: a unit is in one
// of the close's lists alone (3.4.26). So does a round's finish sending it
// on to the next round. An apply of no changes, of a unit the tally read
// no plan of in its round, as an apply with no plan phase, is unchanged.
// Its event can't say what OpenTofu's counts do, where the run's process
// holds them (Applied, Unchanged): an apply that only imports or forgets,
// which the process holds applied, reads unchanged here, and a destroy of
// nothing, which it holds unchanged, reads applied, of none.
func (t *Tally) Take(e seam.Event) {
	switch ev := e.(type) {
	case seam.UnitPlanned:
		t.Forget(ev.Unit, ev.Round)
		t.planned(ev)
	case seam.UnitApplied:
		if p, read := t.plans[ev.Unit]; len(ev.Changes) == 0 && (!read || p.round != ev.Round) {
			t.Unchanged(ev.Unit, ev.Round)
		} else {
			t.Applied(ev)
		}
	case seam.UnitFailed:
		t.Forget(ev.Unit, ev.Round)
		t.results = append(t.results, seam.Result{
			Unit: ev.Unit, Outcome: seam.OutcomeFailed, Round: ev.Round, Duration: ev.Duration,
			Applied: ev.Applied, Planned: ev.Planned, Failure: ev.Failure,
		})
	case seam.UnitSkipped:
		t.Forget(ev.Unit, ev.Round)
		t.results = append(t.results, seam.Result{
			Unit: ev.Unit, Outcome: seam.OutcomeSkipped, Round: ev.Round, Duration: ev.Duration, Needs: ev.Needs,
		})
	case seam.UnitExcluded:
		t.forget(ev.Unit, func(int) bool { return true })
		t.excluded = append(t.excluded, ev)
	case seam.ApplyStarted:
		t.round(ev.Round).began = true
	case seam.RoundFinished:
		r := t.round(ev.Round)
		r.finished, r.finishTotals = true, ev.Totals
		for _, w := range ev.Waiting {
			t.Forget(w.Unit, ev.Round)
			t.waits[w.Unit] = ev.Round + 1
		}
	}
}

// planned takes a unit's plan: one against mock outputs no round makes
// real never applies, so its result is in from its plan; one that waits
// waits for the next round; and one that changes nothing, an output
// included, is unchanged, until a later plan of it says otherwise.
func (t *Tally) planned(ev seam.UnitPlanned) {
	t.Read(ev.Unit, ev.Round, len(ev.Changes))
	delete(t.waits, ev.Unit)
	if ev.Wait != nil {
		t.waits[ev.Unit] = ev.Round + 1
	}
	if ev.Mocks != nil {
		t.results = append(t.results, seam.Result{
			Unit: ev.Unit, Outcome: seam.OutcomeNotReached, Round: ev.Round, Planned: len(ev.Changes), Mocks: ev.Mocks,
		})
	}
	if ev.Unchanged() {
		t.unchanged[ev.Unit] = true
	} else {
		delete(t.unchanged, ev.Unit)
	}
}

// Applied takes ev, a unit's apply, applied, its changes counted in the
// round's totals, in place of what the tally held of the unit's outcome in
// its round, as OpenTofu's counts say of an apply that only imports or
// forgets, which its event names no change of.
func (t *Tally) Applied(ev seam.UnitApplied) {
	t.Forget(ev.Unit, ev.Round)
	t.results = append(t.results, seam.Result{
		Unit: ev.Unit, Outcome: seam.OutcomeApplied, Round: ev.Round, Duration: ev.Duration,
		Applied: len(ev.Changes), Planned: len(ev.Changes),
	})
	t.round(ev.Round).units[ev.Unit] = seam.Count(ev.Changes)
}

// Unchanged marks u unchanged in round, as OpenTofu's counts of its apply
// say it changed nothing, in place of what the tally held of its outcome
// there (4.3.3).
func (t *Tally) Unchanged(u unit.Path, round int) {
	t.Forget(u, round)
	t.unchanged[u] = true
}

// Add adds r, a unit's result no event of its own says: one Terragrunt
// reported cancelled or unknown, its error ignored by its errors block
// included. It replaces what the tally held of the unit's outcome in r's
// round, as a later event does.
func (t *Tally) Add(r seam.Result) {
	t.Forget(r.Unit, r.Round)
	t.results = append(t.results, r)
}

// Forget drops what the tally holds of u's outcome in round: its result
// there, what its apply added to the round's totals, and its being
// unchanged, as a later word of u in the round replaces it, or a stale plan
// sends u on to a later round.
func (t *Tally) Forget(u unit.Path, round int) {
	t.forget(u, func(n int) bool { return n == round })
}

// forget drops what the tally holds of u's outcome in the rounds in says.
func (t *Tally) forget(u unit.Path, in func(round int) bool) {
	delete(t.unchanged, u)
	t.results = slices.DeleteFunc(t.results, func(r seam.Result) bool { return r.Unit == u && in(r.Round) })
	for n, r := range t.rounds {
		if in(n) {
			delete(r.units, u)
		}
	}
}

// Refuse marks u held back from its apply by the account guard, with the
// mismatch it found (2.5.3).
func (t *Tally) Refuse(u unit.Path, m *seam.AccountMismatch) { t.refused[u] = m }

// Read notes u's plan in round read, of changes changes, which a unit the
// run never reaches carries (3.4.27), though its plan's event is never
// written.
func (t *Tally) Read(u unit.Path, round, changes int) {
	t.plans[u] = plannedIn{round: round, changes: changes}
}

// Wait marks u waiting for round, as a stale plan sends it on (4.5.3),
// which only its round's finish says, and only where the run goes on.
func (t *Tally) Wait(u unit.Path, round int) { t.waits[u] = round }

// Settle is what the close of a run of units, in run order, ending as end
// in round, says of them: each result in the order it came, and where the
// run didn't end done, a unit nothing settled as not reached, as the run
// ended (4.6.4, 4.8.4). One that waits for a later round reads that
// round, which never planned it; any other the round the run is in, its
// plan's count of changes there where it has one (3.4.27), and the account
// guard's mismatch where it held it back. Totals count what applied in
// every round: a round finished as its finish counts it, and one that
// never finished as its units' applies do. Unchanged are in run order.
func (t *Tally) Settle(units []unit.Path, round int, end seam.State) Settled {
	s := Settled{Results: slices.Clone(t.results), Excluded: slices.Clone(t.excluded)}
	for _, r := range t.rounds {
		s.Totals = s.Totals.Plus(r.totals())
	}
	for _, u := range units {
		if t.unchanged[u] {
			s.Unchanged = append(s.Unchanged, u)
		}
	}
	if end == seam.StateDone {
		return s
	}
	settled := t.settled()
	for _, u := range units {
		if settled[u] {
			continue
		}
		r := seam.Result{Unit: u, Outcome: seam.OutcomeNotReached, Round: round, Unreached: end, Mismatch: t.refused[u]}
		if t.waits[u] > round {
			r.Round = t.waits[u]
		} else if p, ok := t.plans[u]; ok && p.round == round {
			r.Planned = p.changes
		}
		s.Results = append(s.Results, r)
	}
	return s
}

// unheard adds a result of unknown for each of units nothing settles that
// was in a round whose apply began, as the record's close of a run whose
// process has gone reads them: its Terragrunt may have applied them, and
// nothing heard how they ended (4.8.11). Such a unit's round is its latest
// plan's, or the first for an apply with no plan phase; a unit that waits
// for a later round wasn't in it.
func (t *Tally) unheard(units []unit.Path) {
	settled := t.settled()
	for _, u := range units {
		p, planned := t.plans[u]
		if !planned {
			p.round = 1
		}
		if r := t.rounds[p.round]; settled[u] || t.waits[u] > p.round || r == nil || !r.began {
			continue
		}
		t.results = append(t.results, seam.Result{Unit: u, Outcome: seam.OutcomeUnknown, Round: p.round, Planned: p.changes})
	}
}

// settled are the units the tally holds a result of, or finds unchanged
// or left out.
func (t *Tally) settled() map[unit.Path]bool {
	settled := map[unit.Path]bool{}
	for _, r := range t.results {
		settled[r.Unit] = true
	}
	for _, ex := range t.excluded {
		settled[ex.Unit] = true
	}
	for u := range t.unchanged {
		settled[u] = true
	}
	return settled
}

// round is what the tally holds of round n.
func (t *Tally) round(n int) *roundTally {
	r, ok := t.rounds[n]
	if !ok {
		r = &roundTally{units: map[unit.Path]seam.Totals{}}
		t.rounds[n] = r
	}
	return r
}

// tallies reports whether events of type typ are ones a Tally takes. It
// agrees with Take, which a test holds it to.
func tallies(typ seam.Type) bool {
	switch typ {
	case seam.TypeUnitPlanned, seam.TypeUnitApplied, seam.TypeUnitFailed, seam.TypeUnitSkipped,
		seam.TypeUnitExcluded, seam.TypeApplyStarted, seam.TypeRoundFinished:
		return true
	case seam.TypeRunStarted, seam.TypeUnitStarted, seam.TypeUnitOutput, seam.TypeProgress, seam.TypeSummary,
		seam.TypeNoteAttached, seam.TypeApprovalWaiting, seam.TypeAnswered, seam.TypeClickHeld,
		seam.TypeCancelRequested, seam.TypeSignInStarted, seam.TypeSignedIn, seam.TypeRunFinished:
		return false
	}
	return false
}

// tallyOf is the tally of the events in b, an events file's whole lines:
// each line of a type a Tally takes, read where it can be. A line this
// terrace can't read is passed over, as a later terrace's may be.
func tallyOf(b []byte) *Tally {
	t := NewTally()
	for _, line := range splitLines(b) {
		line = line[:len(line)-1]
		if typ, ok := leadingType(line); !ok || !tallies(typ) {
			continue
		}
		if e, ok, err := readLine(line); ok && err == nil {
			t.Take(e.Event)
		}
	}
	return t
}
