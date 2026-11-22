package engine

import (
	"context"
	"reflect"
	"slices"

	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// verdict is Terragrunt's report's word of a unit at its round's end, as
// the round reads it: an event to write, a result no event says, or the
// round a stale plan sends the unit on to.
type verdict struct {
	settlement
	result *seam.Result
	waits  int
	// unworded is whether the report has no word of the unit's own
	// (unworded), its result being the close's reading of that where the
	// unit didn't settle as it finished.
	unworded bool
	// yields is whether what the unit settled as as it finished stands
	// over it, as over an apply's error its errors block ignored: OpenTofu
	// applied, and the estate's config ignores the error.
	yields bool
}

// unworded reports whether a unit's status in Terragrunt's report gives it
// no word of its own: Terragrunt didn't run it, or can't say how it ended,
// as where it was killed at the end of its grace.
func unworded(st terragrunt.Status) bool {
	return st == terragrunt.StatusNotRun || st == terragrunt.StatusUnknown || st == terragrunt.StatusCancelled
}

// ending settles a round's units at its end, each as Terragrunt's report
// says, against what it settled as as it finished, and counts what it
// settles for the progress the round ends with.
type ending struct {
	l     *life
	phase seam.Phase
	round int
	total int
	// live are the units that settled as they finished.
	live            map[unit.Path]settlement
	done, unchanged int
}

// ending is the end of round n's phase, of total units, as ran went.
func (l *life) ending(phase seam.Phase, n int, ran ran, total int) *ending {
	return &ending{l: l, phase: phase, round: n, total: total, live: ran.live}
}

// conclude settles u as v, the report's word, says, and counts what
// stands. Where the report has no word of u's own, or its word yields, what
// u settled as as it finished stands. Where its word says the same, it's
// written no second time, and the tally holds it, its time Terragrunt's.
// Else it outranks what settled: its event is written, or its result
// added, either in that word's place in the tally, or u is sent on to a
// later round, that word forgotten, so the close holds u once (3.4.26). A
// unit the report has no word of, nor settled as it finished, is counted
// still queued, whatever the close reads of it.
func (e *ending) conclude(ctx context.Context, u unit.Path, v verdict) error {
	live, settled := e.live[u]
	if settled && (v.unworded || v.yields) {
		v = verdict{settlement: live}
	}
	var err error
	switch {
	case v.event != nil:
		if !settled || !agrees(live.event, v.event) {
			err = e.l.write(ctx, v.event)
		}
	case v.result != nil:
		e.l.tally.Add(*v.result)
	case v.waits > 0:
		e.l.tally.Forget(u, e.round)
		e.l.tally.Wait(u, v.waits)
	}
	e.hold(v.settlement)
	if !v.unworded {
		e.done++
	}
	if v.unchanged {
		e.unchanged++
	}
	return err
}

// hold has the tally hold s, the word that stands, where it's an apply, as
// OpenTofu's counts say better than its event can: unchanged where they say
// it changed nothing, and applied where it changed what its event names no
// change of, as an import or a forget.
func (e *ending) hold(s settlement) {
	applied, ok := s.event.(seam.UnitApplied)
	switch {
	case !ok:
	case s.unchanged:
		e.l.tally.Unchanged(applied.Unit, applied.Round)
	default:
		e.l.tally.Applied(applied)
	}
}

// progress writes the progress the round ends with, once its units have
// settled as the report says: each settled done, those of no changes
// counted, Terragrunt running none, and those it has no word of, nor
// settled as they finished, still queued.
func (e *ending) progress(ctx context.Context) error {
	return e.l.write(ctx, seam.Progress{
		Phase: e.phase, Round: e.round, Done: e.done, Total: e.total, Queued: e.total - e.done, NoChanges: e.unchanged,
	})
}

// agrees reports whether final, a unit's word at its round's end, says
// what live, its word as it finished, said, but for how long it took:
// the report's time is Terragrunt's, and live's the engine's clock.
func agrees(live, final seam.Event) bool {
	switch l := live.(type) {
	case seam.UnitPlanned:
		f, ok := final.(seam.UnitPlanned)
		return ok && l.Round == f.Round && sameChanges(l.Changes, f.Changes) && slices.Equal(l.Outputs, f.Outputs) &&
			reflect.DeepEqual(l.Wait, f.Wait) && reflect.DeepEqual(l.Mocks, f.Mocks)
	case seam.UnitApplied:
		f, ok := final.(seam.UnitApplied)
		return ok && l.Round == f.Round && sameChanges(l.Changes, f.Changes)
	}
	return false
}

// sameChanges reports whether a and b hold the same changes, none being
// none however it's held.
func sameChanges(a, b []seam.Change) bool {
	return slices.EqualFunc(a, b, func(x, y seam.Change) bool { return reflect.DeepEqual(x, y) })
}
