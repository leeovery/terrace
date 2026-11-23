package engine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// stream turns a Terragrunt run's log, as it's written, into the run's
// events: one of the run's units started at its first line of the run's
// command, each line of the tools' own output, each unit settled as
// OpenTofu's last line of the command says it finished, where that line is
// all its event needs, and the round's progress as units start and settle.
// It keeps what OpenTofu's lines say of each unit for the unit's result,
// and what settled, which Terragrunt's report outranks at the round's end.
type stream struct {
	run     writer
	phase   seam.Phase
	round   int
	command string
	mayWait bool
	planned changes
	now     func() time.Time
	// began is when the run started, which the estimate counts from.
	began time.Time
	// units are the run's units, each with the units it depends on among
	// them.
	units map[unit.Path][]unit.Path
	// started is when each unit's first line of the run's command came, and
	// settled what each unit settled as as it finished, the record having
	// taken its event, kept in the order they settled too.
	started   map[unit.Path]time.Time
	settled   map[unit.Path]settlement
	order     []seam.Event
	noChanges int
	// mocked are the units that read mock outputs, as Terragrunt said.
	mocked map[unit.Path]bool
	tofu   *tofuLines
	// err is the first error writing an event gave, and why the stream
	// stopped beside it, and stopped whether the record stopped taking
	// them: an event it took, though an error came with it, doesn't stop
	// them, nor does a write its context's end gave up on.
	err     error
	stopped bool
}

// writer records an event the run's state doesn't fold from, as the run's
// record does.
type writer interface {
	Write(ctx context.Context, e seam.Event) (seam.Entry, error)
}

// settlement is a unit's word of how its plan or apply went: its event,
// and whether it changed nothing, which counts it among the round's units
// of no changes.
type settlement struct {
	event     seam.Event
	unchanged bool
}

// newStream is the stream of c, one Terragrunt run of the run's units, its
// events written to run and timed by now.
func newStream(run writer, c call, now func() time.Time) *stream {
	units := make(map[unit.Path][]unit.Path, len(c.units))
	for _, u := range c.units {
		units[u.Path] = nil
	}
	for _, u := range c.units {
		units[u.Path] = filter(u.Dependencies, func(d unit.Path) bool { _, ok := units[d]; return ok })
	}
	return &stream{
		run: run, phase: c.phase, round: c.round, command: c.command, mayWait: c.mayWait, planned: c.planned,
		now: now, began: now(), units: units, started: map[unit.Path]time.Time{}, settled: map[unit.Path]settlement{},
		mocked: map[unit.Path]bool{}, tofu: newTofuLines(),
	}
}

// see takes e, one line of the run's log about a unit or the run.
func (s *stream) see(ctx context.Context, e terragrunt.Event) {
	if e.Unit.IsZero() {
		return
	}
	if (e.Kind == terragrunt.EventOutput || e.Kind == terragrunt.EventDiagnostic) && e.Command == s.command {
		s.start(ctx, e.Unit)
	}
	switch e.Kind {
	case terragrunt.EventOutput, terragrunt.EventDiagnostic:
		if strings.TrimSpace(e.Text) != "" {
			s.write(ctx, seam.UnitOutput{Unit: e.Unit, Line: e.Text})
		}
	case terragrunt.EventMockOutputs:
		s.mocked[e.Unit] = true
	case terragrunt.EventRetry:
		if e.StartsRetry() {
			s.restart(ctx, e.Unit)
		}
	case terragrunt.EventLog, terragrunt.EventText:
	}
	if e.Kind == terragrunt.EventOutput {
		s.finish(ctx, e.Unit, s.tofu.read(e.Unit, e.Text))
	}
}

// start starts u, one of the run's units, at its first line of the run's
// command: Terragrunt inits a unit to read its outputs for a dependent long
// before it runs the unit's own command, as a destroy does at its start. A
// line of a unit the run doesn't take starts nothing.
func (s *stream) start(ctx context.Context, u unit.Path) {
	_, ours := s.units[u]
	if _, started := s.started[u]; !ours || started {
		return
	}
	s.started[u] = s.now()
	s.write(ctx, seam.UnitStarted{Unit: u, Phase: s.phase, Round: s.round})
	s.progress(ctx)
}

// restart starts u over as Terragrunt runs its command again, where u has
// started and not settled: what OpenTofu said of it is of an attempt that's
// over, and its clock counts from the new one.
func (s *stream) restart(ctx context.Context, u unit.Path) {
	_, started := s.started[u]
	if _, settled := s.settled[u]; !started || settled {
		return
	}
	s.started[u] = s.now()
	s.write(ctx, seam.UnitStarted{Unit: u, Phase: s.phase, Round: s.round})
}

// finish settles u as end, OpenTofu's line, ends its command, where the
// line is all u's event needs, the first time it's said.
func (s *stream) finish(ctx context.Context, u unit.Path, end unitEnd) {
	if _, settled := s.settled[u]; settled {
		return
	}
	settled, ok := s.settling(u, end)
	if !ok || !s.write(ctx, settled.event) {
		return
	}
	s.settled[u] = settled
	s.order = append(s.order, settled.event)
	if settled.unchanged {
		s.noChanges++
	}
	s.progress(ctx)
}

// settling is what u settles as as end ends its command, and whether end
// is all its event needs: a plan of no changes, where u can't wait for the
// next round, and an apply or destroy done, which applied what its saved
// plan holds or OpenTofu's lines say, and changed nothing where its counts
// say so. A plan saved holds the changes its JSON says, which Terragrunt
// writes once OpenTofu's last line has come, so its unit settles at the
// round's end.
func (s *stream) settling(u unit.Path, end unitEnd) (settlement, bool) {
	started, ours := s.started[u]
	if !ours {
		return settlement{}, false
	}
	took := min(max(s.now().Sub(started), 0), seam.MaxDuration)
	switch {
	case s.phase == seam.PhasePlan && end == unitEndUnchanged && !s.mayWaitNext(u):
		return settlement{event: seam.UnitPlanned{Unit: u, Round: s.round, Duration: took}, unchanged: true}, true
	case s.phase == seam.PhaseApply && end == unitEndApplied:
		a := s.planned.applied(u, s.tofu)
		return settlement{event: seam.UnitApplied{Unit: u, Round: s.round, Changes: a.changes, Duration: took}, unchanged: a.unchanged}, true
	}
	return settlement{}, false
}

// mayWaitNext reports whether u's plan of no changes may yet wait for the
// next round, as the round's end weighs it (waitsOf), so can't settle until
// then: where the round's units may wait, u read mock outputs, or a unit
// it depends on has yet to settle with no changes, as its outputs may
// change, or it may wait itself.
func (s *stream) mayWaitNext(u unit.Path) bool {
	if !s.mayWait {
		return false
	}
	return s.mocked[u] || slices.ContainsFunc(s.units[u], func(d unit.Path) bool { _, ok := s.settled[d]; return !ok })
}

// progress writes how far the run has got: the units settled, running and
// queued, as the events written say, and the estimate. A unit is queued
// until its first line of the run's command, which only the run's units
// start, so none is queued below zero.
func (s *stream) progress(ctx context.Context) {
	s.write(ctx, seam.Progress{
		Phase:     s.phase,
		Round:     s.round,
		Done:      len(s.settled),
		Total:     len(s.units),
		Running:   len(s.started) - len(s.settled),
		Queued:    len(s.units) - len(s.started),
		NoChanges: s.noChanges,
		Estimate:  s.estimate(),
	})
}

// estimate is how long the run has left at its pace so far: the time it
// has run for each unit settled, for each unit still to settle, unrounded,
// as of now; the view rounds it and counts it down. It's zero before a unit
// has settled, with nothing to reckon from, and once none is left.
func (s *stream) estimate() time.Duration {
	done, left := len(s.settled), len(s.units)-len(s.settled)
	if done == 0 || left == 0 {
		return 0
	}
	each := max(s.now().Sub(s.began), 0) / time.Duration(done)
	return min(each*time.Duration(left), seam.MaxDuration)
}

// write records ev, keeping the first error, and reports whether the record
// took it: the run's output is never held up for the record. An event the
// record didn't take stops the stream, as taken says, and why is kept
// beside it; but where ctx's end gave up on it as the record was busy,
// it's dropped, its line kept by the run's log alone, and keeps no error,
// since a later write may find the record free.
func (s *stream) write(ctx context.Context, ev seam.Event) bool {
	if s.stopped {
		return false
	}
	kept, met := taken(s.run.Write(ctx, ev))
	recorded := met == nil
	if ctx.Err() != nil && errors.Is(met, ctx.Err()) {
		met = nil
	}
	if met != nil {
		s.err = errors.Join(s.err, kept, met)
	} else if s.err == nil {
		s.err = kept
	}
	s.stopped = met != nil
	return recorded
}
