package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// life is one run's life in its process: what it has done so far, which
// its close says.
type life struct {
	e    Engine
	run  *record.Run
	spec Spec
	// st is the run as the engine last read it from its record: its start,
	// and whether its offer was taken since.
	st    record.RunState
	watch *watch
	// round is the round the run is in, of the rounds it has so far
	// (4.5.7).
	round, rounds int
	results       []seam.Result
	totals        seam.Totals
	unchanged     map[unit.Path]bool
	excluded      []seam.UnitExcluded
	// pending are the units that wait for a round the run hasn't reached.
	pending []seam.UnitWait
	// refused are the units the account guard held back, with its mismatch.
	refused map[unit.Path]*seam.AccountMismatch
	// changed is whether any of the run's plans changes something.
	changed bool
	// plannedChanges are how many changes each unit's plan in the round the
	// run is in holds, of the plans read.
	plannedChanges map[unit.Path]int
	// applyStarted is whether the run has handed an apply to Terragrunt,
	// even where its process had stopped by then and Terragrunt started
	// nothing: from then on, it writes its close however it stops, so what
	// applied is kept.
	applyStarted bool
	// grace is the one grace the run's process has to write once it stops.
	grace *grace
	// stopped is whether the run's process stopping cut the run short,
	// which a failed close says.
	stopped bool
	// leftOut are the units Terragrunt has left out of the run's rounds so
	// far, by its exclude block or its errors block, whose outputs no round
	// makes real.
	leftOut map[unit.Path]bool
	// stoppedWhile is what the run was doing when its process stopped
	// before the run came to its end, which a failed close says (4.6.6).
	stoppedWhile seam.State
	// failures are what Run gives beside the run's close: what followed an
	// event recorded, what the tools wrote that couldn't be read, the
	// record's errors over the tools and their log, and Terragrunt's own
	// errors of an apply.
	failures []error
}

// stopGrace is how long a run's process that's stopping has to write what
// Terragrunt reported and the run's close, from its stop or Terragrunt's
// exit, whichever is later, and to write each line Terragrunt streams, from
// its stop.
const stopGrace = 5 * time.Second

// stopLimit is the longest a run's process that's stopping writes for after
// its stop, whatever Terragrunt does: the runner's grace for Terragrunt to
// end before it's killed, a grace to read what it wrote, and one to write
// what it reported.
const stopLimit = runner.Grace + 2*stopGrace

// outlive is out, a context of ctx's values that outlives it
// (go-concurrency 5), which a run's process that's stopping writes what
// Terragrunt reported and the run's close on; lines, out's, which
// Terragrunt's streamed lines are written on; and the grace that ends them.
// Terragrunt winds down as it's interrupted, bounded by the runner's own
// grace and kill, so out waits for it: its grace begins once ctx has ended
// and no Terragrunt runs, and ends it stopLimit after ctx at the latest.
// Terragrunt hands over its every line before it exits, which a line's
// write the record holds up would hold back, so lines ends stopGrace after
// ctx: a line's write is then given up on wherever the record is busy, the
// run's log keeping every line regardless (decision 58).
func outlive(ctx context.Context) (out, lines context.Context, g *grace) {
	out, cancel := context.WithCancel(context.WithoutCancel(ctx))
	lines, endLines := context.WithCancel(out)
	g = &grace{cancel: cancel, endLines: endLines}
	g.unwatch = context.AfterFunc(ctx, g.stopped)
	return out, lines, g
}

// grace is the one grace a stopping run's process has: it begins once the
// run's context has ended and no Terragrunt runs, whichever is later, and
// ends the contexts outlive gave as it runs out, lines first. Its one owner
// releases it once done with them.
type grace struct {
	mu sync.Mutex
	// cancel ends out, and lines with it; endLines, lines alone.
	cancel, endLines context.CancelFunc
	unwatch          func() bool
	// timer ends out as the grace runs out, linesEnd ends lines, and limit
	// ends out at stopLimit.
	timer, linesEnd, limit *time.Timer
	// ended is whether the run's context has ended; running, whether a
	// Terragrunt runs; done, whether it's been released.
	ended, running, done bool
}

// stopped marks the run's context ended.
func (g *grace) stopped() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.ended = true
	if !g.done {
		g.linesEnd = time.AfterFunc(stopGrace, g.endLines)
		g.limit = time.AfterFunc(stopLimit, g.cancel)
	}
	g.begin()
}

// terragrunt marks a Terragrunt running, or exited.
func (g *grace) terragrunt(running bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.running = running
	g.begin()
}

// begin begins the grace where the run's context has ended and no
// Terragrunt runs, once.
func (g *grace) begin() {
	if g.ended && !g.running && !g.done && g.timer == nil {
		g.timer = time.AfterFunc(stopGrace, g.cancel)
	}
}

// release ends the contexts outlive gave, and the grace with them.
func (g *grace) release() {
	g.unwatch()
	g.mu.Lock()
	g.done = true
	for _, t := range []*time.Timer{g.timer, g.linesEnd, g.limit} {
		if t != nil {
			t.Stop()
		}
	}
	g.mu.Unlock()
	g.cancel()
}

// live lives the run to its close, what follows an apply's Terragrunt
// written on out, which outlives ctx, and Terragrunt's streamed lines on
// lines.
func (l *life) live(ctx, out, lines context.Context) error {
	l.unchanged, l.refused, l.leftOut = map[unit.Path]bool{}, map[unit.Path]*seam.AccountMismatch{}, map[unit.Path]bool{}
	if end := endOf(l.st); end != "" {
		return l.close(ctx, out, end, nil)
	}
	if l.st.Verb != config.VerbPlan && l.spec.Policy.Level == config.LevelAllow {
		end, err := l.applyFree(ctx, out, lines)
		return l.close(ctx, out, end, err)
	}
	units := l.spec.Units
	for n := 1; ; n++ {
		end, err := l.runRound(ctx, out, lines, &round{n: n, units: units})
		if end != "" || err != nil {
			return l.close(ctx, out, end, err)
		}
		units = l.unitsOf(l.pending)
	}
}

// runRound plans round r, asks where it must, and applies it, and is how
// the run closes after it, or "" where it goes on to the next round. The
// units that waited for it are its own from its start.
func (l *life) runRound(ctx, out, lines context.Context, r *round) (seam.State, error) {
	l.round, l.pending, l.plannedChanges = r.n, nil, map[unit.Path]int{}
	if end, err := l.planRound(ctx, lines, r); end != "" || err != nil {
		return end, err
	}
	if len(r.applies) == 0 {
		return l.unapplied(), nil
	}
	if end, err := l.approve(ctx, r); end != "" || err != nil {
		return end, err
	}
	return l.applyRound(ctx, out, lines, r, l.planned(r))
}

// unapplied is how a round with nothing to apply closes the run (4.3.9,
// 4.5.6): done, but where units still wait in an apply, which would plan
// them again with nothing applied since: failed.
func (l *life) unapplied() seam.State {
	if len(l.pending) > 0 && l.isApply() {
		return seam.StateFailed
	}
	return seam.StateDone
}

// isApply reports whether the run applies, as the record last read says.
func (l *life) isApply() bool { return l.st.Applies() }

// close writes the run's close on out, ending as end, or failed where
// cause is an error, which comes back beside what closing it gave; but a
// cancel that landed outranks both, as does an end the record came to
// itself (4.8). Where the run's process stops, ctx ended with a cause,
// before the run has handed an apply to Terragrunt, the record closes the
// run once it has gone (4.6.6). From then on, the close is written as it
// stops, so what applied is kept, saying what the run was doing where the
// stop cut it short, as a cause that's ctx's end says it did.
func (l *life) close(ctx, out context.Context, end seam.State, cause error) error {
	if cause != nil && ctx.Err() != nil && !l.applyStarted {
		return cause
	}
	cause = l.cutShort(ctx, cause)
	if cause != nil {
		end = seam.StateFailed
	}
	// A record that can't be read fails the close's append as well, which
	// says so.
	if st, err := l.state(out); err == nil {
		if endOf(st) != "" {
			end = endOf(st)
		}
		if l.stopped {
			l.stoppedWhile = st.State
		}
	}
	return errors.Join(cause, l.recordClose(out, end))
}

// recordClose records the run's close, ending as end, or as what landed on
// it from elsewhere says where that came first, as endOf says: an ended run
// is never left without its close, nor a cancel outranked. A run closed
// already needs none.
func (l *life) recordClose(ctx context.Context, end seam.State) error {
	_, err := l.record(ctx, l.finished(end))
	refused, ok := errors.AsType[*record.RefusedError](err)
	switch {
	case !ok:
	case refused.Run.Finished != nil:
		err = nil
	case endOf(refused.Run) != "":
		_, err = l.record(ctx, l.finished(endOf(refused.Run)))
	}
	return err
}

// record appends ev to the run, and is the state it leaves. A refusal is
// a *record.RefusedError, and the run as it refused it is the one the
// engine last read.
func (l *life) record(ctx context.Context, ev seam.Event) (record.RunState, error) {
	entry, st, err := l.run.Append(ctx, ev)
	kept, err := taken(entry, err)
	l.keep(kept)
	if refused, ok := errors.AsType[*record.RefusedError](err); ok {
		l.read(refused.Run)
	} else if err == nil {
		l.read(st)
	}
	return st, l.cutShort(ctx, err)
}

// write records ev, an event the run's state doesn't fold from, as record
// does.
func (l *life) write(ctx context.Context, ev seam.Event) error {
	kept, err := taken(l.run.Write(ctx, ev))
	l.keep(kept)
	return l.cutShort(ctx, err)
}

// state is the run as its record stands, which the engine last read. A
// close or expiry the record settled it with stands, though what followed
// it failed, which Run gives.
func (l *life) state(ctx context.Context) (record.RunState, error) {
	st, err := l.run.State(ctx)
	if _, settled := errors.AsType[*record.RecordedError](err); settled {
		l.keep(err)
		err = nil
	}
	if err == nil {
		l.read(st)
	}
	return st, l.cutShort(ctx, err)
}

// cutShort is err, which work on ctx gave, marking the run cut short by its
// process's stop where err is ctx's end: the stop kept the work from its
// end. Each of the run's contexts ends only once it stops.
func (l *life) cutShort(ctx context.Context, err error) error {
	if err != nil && errors.Is(err, ctx.Err()) {
		l.stopped = true
	}
	return err
}

// stop is ctx's error, which has ended: the run's process stopping cuts
// the run short.
func (l *life) stop(ctx context.Context) error {
	l.stopped = true
	return ctx.Err()
}

// read takes st as the run the engine last read, where it was read whole:
// a record that can't be read in full gives what its readable lines fold
// to, which may be no start at all, no verb among it.
func (l *life) read(st record.RunState) {
	if st.Unreadable == nil && st.State != "" {
		l.st = st
	}
}

// taken sorts err, what the record gave of an event beside its entry, into
// what the run gives, kept, and what the event met, met. Where the event
// was recorded, its entry given, any error that came with it is kept, as
// note takes it, and it met none. Where it wasn't, it met the refusal or
// failure, with whatever else came beside it, and the events the record
// recorded first whose aftermath failed, as an expiry's, are kept.
func taken(entry seam.Entry, err error) (kept, met error) {
	if entry.Event != nil {
		return err, nil
	}
	rest, recorded := apart(err)
	if rest == nil {
		return nil, err
	}
	return recorded, rest
}

// apart takes err, which the record gave beside no entry, apart: the
// events it recorded before it refused or failed, whose aftermath failed,
// and the rest. The record joins those beside the rest, and may hold the
// whole as a *record.StateError, which each part keeps.
func apart(err error) (rest, recorded error) {
	switch e := err.(type) { //nolint:errorlint // apart takes err apart itself, a wrapper at a time
	case *record.RecordedError:
		return nil, e
	case *record.StateError:
		if rest, recorded := apart(e.Err); recorded != nil {
			return stateError(rest), stateError(recorded)
		}
	case interface{ Unwrap() []error }:
		var rests, recs []error
		for _, b := range e.Unwrap() {
			r, rec := apart(b)
			rests, recs = append(rests, r), append(recs, rec)
		}
		if recorded := errors.Join(recs...); recorded != nil {
			return errors.Join(rests...), recorded
		}
	}
	return err, nil
}

// stateError is err as the state folder failing, and nil where it's nil.
func stateError(err error) error {
	if err == nil {
		return nil
	}
	return &record.StateError{Err: err}
}

// keep keeps err, where there's one, for Run to give.
func (l *life) keep(err error) {
	if err != nil {
		l.failures = append(l.failures, err)
	}
}

// trouble is what the run kept for Run to give.
func (l *life) trouble() error { return errors.Join(l.failures...) }

// endOf is how a run in st must close for what landed on it from
// elsewhere: as it ended, or cancelled where a cancel landed; "" where
// nothing has ended it.
func endOf(st record.RunState) seam.State {
	switch {
	case st.State.Ended():
		return st.State
	case st.Cancel != nil:
		return seam.StateCancelled
	}
	return ""
}

// interrupted is how the run closes where the record refused an event for
// what landed on it from elsewhere, as endOf says. Any other error is err.
func interrupted(err error) (seam.State, error) {
	if refused, ok := errors.AsType[*record.RefusedError](err); ok {
		if end := endOf(refused.Run); end != "" {
			return end, nil
		}
	}
	return "", err
}

// call is one Terragrunt run of some of the run's units.
type call struct {
	phase   seam.Phase
	round   int
	units   []terragrunt.Unit
	dir     string
	profile config.ProfileName
}

// ran is how a Terragrunt run went.
type ran struct {
	outcome terragrunt.Outcome
	tofu    *tofuLines
	// cancelled is whether a cancel had landed by the time Terragrunt was
	// done, which interrupted it where it was still running, or by the time
	// it was to start, which it then never did.
	cancelled bool
	// stopped is the context's error where the run's process stopping
	// interrupted Terragrunt, or had it start nothing; nil otherwise.
	stopped error
	// short is whether Terragrunt's log couldn't be followed whole, so the
	// lines that would say what its units applied may be the ones missing.
	short bool
	// err is Terragrunt's own: a run it couldn't read, one that failed
	// beyond its units, or an interrupted run whose log couldn't be followed
	// whole or whose report couldn't be read. The interrupt's own error is
	// none, as the outcome's Signalled and the run's end say it.
	err error
}

// errOwnInterrupt is why the run interrupts Terragrunt itself: a cancel
// landed, its process group couldn't be recorded, or it has exited.
var errOwnInterrupt = errors.New("interrupted by the run")

// terragrunt runs c through do, its events written to the run on lines, and
// its output to the run's raw log, opened for it alone, its process group
// recorded on the run while it runs. Where a cancel has landed, or the run
// has ended, by the time it's to start, it starts nothing. A cancel
// landing ends do's context, which has the runner interrupt Terragrunt
// alone and wait for it to exit and report (decision 52), as does a
// process group that can't be recorded, which would leave the run's tools
// unseen were its process to stop: the record's error is kept for Run to
// give. Where ctx ends, Terragrunt is interrupted alike, and its report is
// still given.
func (l *life) terragrunt(ctx, lines context.Context, c call, do func(context.Context, terragrunt.RunInput) (terragrunt.Outcome, error)) (ran, error) {
	st, err := l.state(ctx)
	if err != nil {
		return ran{}, err
	}
	if endOf(st) != "" {
		return ran{tofu: newTofuLines(), cancelled: true}, nil
	}
	log, err := l.run.LogFile()
	if err != nil {
		return ran{}, err
	}
	defer func() { l.keep(log.Close()) }()
	runCtx, interrupt := context.WithCancelCause(ctx)
	defer interrupt(errOwnInterrupt)
	var wg sync.WaitGroup
	wg.Go(func() {
		select {
		case <-l.watch.cancelled:
			interrupt(errOwnInterrupt)
		case <-runCtx.Done():
		}
	})
	s := newStream(l.run, c.phase, c.round, len(c.units))
	l.grace.terragrunt(true)
	o, err := do(runCtx, terragrunt.RunInput{
		Root:        l.spec.Root,
		Units:       c.units,
		Profile:     c.profile,
		SourceMap:   l.spec.SourceMap,
		Parallelism: l.spec.Parallelism,
		Dir:         c.dir,
		Events:      func(e terragrunt.Event) { s.see(lines, e) },
		LogFile:     log,
		OnStart: func(p runner.Started) {
			if err := l.run.ToolsStarted(p.Pid); err != nil {
				l.keep(err)
				interrupt(errOwnInterrupt)
			}
		},
	})
	l.grace.terragrunt(false)
	interrupt(errOwnInterrupt)
	wg.Wait()
	l.keep(errors.Join(l.run.ToolsExited(), s.err))
	r := ran{outcome: o, tofu: s.tofu, cancelled: l.watch.isCancelled(), short: errors.Is(err, runner.ErrFollowFailed), err: err}
	if o.Signalled {
		r.err = beyondInterrupt(err)
		if cause := context.Cause(runCtx); !errors.Is(cause, errOwnInterrupt) {
			r.stopped = cause
		}
	}
	return r, nil
}

// beyondInterrupt is what err, an interrupted Terragrunt's, says beyond
// the interrupt: its log couldn't be followed whole, or its report
// couldn't be read; nil where it says nothing more, or nothing told apart
// from the interrupt. The branches of err that say it are kept alone, so
// the interrupt's own error, its context's end, is never among them, led
// by the words of what wraps them, where those lead what they wrap.
func beyondInterrupt(err error) error {
	_, unread := errors.AsType[*terragrunt.FolderError](err)
	switch {
	case !unread && !errors.Is(err, runner.ErrFollowFailed):
		return nil
	case !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded):
		return err
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var kept []error
		for _, branch := range joined.Unwrap() {
			kept = append(kept, beyondInterrupt(branch))
		}
		return errors.Join(kept...)
	}
	wrapped := errors.Unwrap(err)
	kept := beyondInterrupt(wrapped)
	if kept == nil {
		return nil
	}
	if words, ok := strings.CutSuffix(err.Error(), wrapped.Error()); ok {
		return fmt.Errorf("%s%w", words, kept)
	}
	return kept
}

// applyVerb is the verb the run applies with: destroy for a destroy, apply
// for an apply and a plan's offer taken.
func (l *life) applyVerb() config.Verb {
	if l.st.Verb == config.VerbDestroy {
		return config.VerbDestroy
	}
	return config.VerbApply
}

// applyPolicy is what the run's apply needs: a plan's offer is applied as
// an apply.
func (l *life) applyPolicy() config.Policy {
	if l.st.Verb == config.VerbPlan {
		return l.spec.Apply
	}
	return l.spec.Policy
}

// applyState is the run's state once an approval lets it apply.
func (l *life) applyState() seam.State {
	if l.st.Verb == config.VerbDestroy {
		return seam.StateDestroying
	}
	return seam.StateApplying
}

// unitsOf are the run's units that waits name, in run order.
func (l *life) unitsOf(waits []seam.UnitWait) []terragrunt.Unit {
	var units []terragrunt.Unit
	for _, u := range l.spec.Units {
		for _, w := range waits {
			if w.Unit == u.Path {
				units = append(units, u)
				break
			}
		}
	}
	return units
}
