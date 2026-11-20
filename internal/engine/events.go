package engine

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// stream turns a Terragrunt run's log, as it's written, into the run's
// events: one of the run's units started at its first line, each line of
// the tools' own output, each unit settled as OpenTofu's last line of its
// command says it finished, where that line is all its event needs, and
// the round's progress as units start and settle. It keeps what OpenTofu's
// lines say of each unit for the unit's result, and what settled, which
// Terragrunt's report outranks at the round's end.
type stream struct {
	run     writer
	phase   seam.Phase
	round   int
	mayWait bool
	planned changes
	now     func() time.Time
	// began is when the run started, which the estimate counts from.
	began time.Time
	// units are the run's units, each with the units it depends on among
	// them.
	units map[unit.Path][]unit.Path
	// started is when each unit's first line came, and settled each
	// unit's event as it finished, the record having taken it, kept in
	// the order they settled too.
	started   map[unit.Path]time.Time
	settled   map[unit.Path]seam.Event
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
		run: run, phase: c.phase, round: c.round, mayWait: c.mayWait, planned: c.planned, now: now, began: now(),
		units: units, started: map[unit.Path]time.Time{}, settled: map[unit.Path]seam.Event{},
		mocked: map[unit.Path]bool{}, tofu: newTofuLines(),
	}
}

// see takes e, one line of the run's log about a unit or the run.
func (s *stream) see(ctx context.Context, e terragrunt.Event) {
	if e.Unit.IsZero() {
		return
	}
	s.start(ctx, e.Unit)
	switch e.Kind {
	case terragrunt.EventOutput, terragrunt.EventDiagnostic:
		if strings.TrimSpace(e.Text) != "" {
			s.write(ctx, seam.UnitOutput{Unit: e.Unit, Line: e.Text})
		}
	case terragrunt.EventMockOutputs:
		s.mocked[e.Unit] = true
	case terragrunt.EventRetry, terragrunt.EventLog, terragrunt.EventText:
	}
	if e.Kind == terragrunt.EventOutput {
		s.finish(ctx, e.Unit, s.tofu.read(e.Unit, e.Text))
	}
}

// start starts u, one of the run's units, at its first line. A line of a
// unit the run doesn't take, as of a dependency whose outputs Terragrunt
// reads, starts nothing.
func (s *stream) start(ctx context.Context, u unit.Path) {
	_, ours := s.units[u]
	if _, started := s.started[u]; !ours || started {
		return
	}
	s.started[u] = s.now()
	s.write(ctx, seam.UnitStarted{Unit: u, Phase: s.phase, Round: s.round})
	s.progress(ctx)
}

// finish settles u as end, OpenTofu's line, ends its command, where the
// line is all u's event needs, the first time it's said.
func (s *stream) finish(ctx context.Context, u unit.Path, end unitEnd) {
	if _, settled := s.settled[u]; settled {
		return
	}
	ev, ok := s.settling(u, end)
	if !ok || !s.write(ctx, ev) {
		return
	}
	s.settled[u] = ev
	s.order = append(s.order, ev)
	if changesNothing(ev) {
		s.noChanges++
	}
	s.progress(ctx)
}

// settling is u's event as end ends its command, and whether end is all it
// needs: a plan of no changes, where u can't wait for the next round, and
// an apply or destroy done, which applied what its saved plan holds or
// OpenTofu's lines say. A plan saved holds the changes its JSON says,
// which Terragrunt writes once OpenTofu's last line has come, so its unit
// settles at the round's end.
func (s *stream) settling(u unit.Path, end unitEnd) (seam.Event, bool) {
	started, ours := s.started[u]
	if !ours {
		return nil, false
	}
	took := min(max(s.now().Sub(started), 0), seam.MaxDuration)
	switch {
	case s.phase == seam.PhasePlan && end == unitEndUnchanged && !s.mayWaitNext(u):
		return seam.UnitPlanned{Unit: u, Round: s.round, Duration: took}, true
	case s.phase == seam.PhaseApply && end == unitEndApplied:
		return seam.UnitApplied{Unit: u, Round: s.round, Changes: s.planned.applied(u, s.tofu).changes, Duration: took}, true
	}
	return nil, false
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

// changesNothing reports whether ev, a unit settled, changed nothing, which
// adds it to the round's no-changes count.
func changesNothing(ev seam.Event) bool {
	switch ev := ev.(type) {
	case seam.UnitPlanned:
		return len(ev.Changes) == 0 && len(ev.Outputs) == 0
	case seam.UnitApplied:
		return len(ev.Changes) == 0
	}
	return false
}

// progress writes how far the run has got: the units settled, running and
// queued, as the events written say, and the estimate.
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
// has run for each unit settled, for each unit still to settle, as coarse
// as the design reads an estimate. It's zero before a unit has settled,
// with nothing to reckon from, and once none is left.
func (s *stream) estimate() time.Duration {
	done, left := len(s.settled), len(s.units)-len(s.settled)
	if done == 0 || left == 0 {
		return 0
	}
	each := max(s.now().Sub(s.began), 0) / time.Duration(done)
	return coarse(min(each*time.Duration(left), seam.MaxDuration))
}

// coarse is d as the design's times read an estimate: whole seconds under a
// minute, else whole minutes.
func coarse(d time.Duration) time.Duration {
	if seconds := d.Round(time.Second); seconds < time.Minute {
		return seconds
	}
	return d.Round(time.Minute)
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

// conclude settles u, a unit of round n, at the round's end as final says,
// its word as Terragrunt reported how it went, nil where the report gives
// it none of its own. Where live, its word as it finished, says the same,
// it stands; else the report outranks it: final is written, which the
// tally takes in live's place, or where there's no final, the tally
// forgets live.
func (l *life) conclude(ctx context.Context, n int, u unit.Path, live, final seam.Event) error {
	switch {
	case live != nil && agrees(live, final):
		return nil
	case final != nil:
		return l.write(ctx, final)
	case live != nil:
		l.tally.Forget(u, n)
	}
	return nil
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
