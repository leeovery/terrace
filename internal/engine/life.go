package engine

import (
	"context"
	"errors"
	"io"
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
	e     Engine
	run   *record.Run
	spec  Spec
	st    record.RunState // the record's start
	watch *watch
	log   io.Writer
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
	// taken is whether a plan's offer was taken: its approval landed.
	taken bool
	// stopping is whether the run's process began to stop while Terragrunt
	// applied, whose report the run wrote once it had exited: its close is
	// written as it stops too.
	stopping bool
	// failures are what went wrong beside the run's story: what followed an
	// event recorded, and what the tools wrote that couldn't be read.
	failures []error
}

// stopGrace is how long a run's process that's stopping takes to write
// what Terragrunt reported and the run's close.
const stopGrace = 5 * time.Second

// live lives the run to its close.
func (l *life) live(ctx context.Context) error {
	l.unchanged, l.refused = map[unit.Path]bool{}, map[unit.Path]*seam.AccountMismatch{}
	if end := endOf(l.st); end != "" {
		return l.close(ctx, end, nil)
	}
	if l.st.Verb != config.VerbPlan && l.spec.Policy.Level == config.LevelAllow {
		end, err := l.applyFree(ctx)
		return l.close(ctx, end, err)
	}
	units := l.spec.Units
	for n := 1; ; n++ {
		end, err := l.runRound(ctx, &round{n: n, units: units})
		if end != "" || err != nil {
			return l.close(ctx, end, err)
		}
		units = l.unitsOf(l.pending)
	}
}

// runRound plans round r, asks where it must, and applies it, and is how
// the run closes after it, or "" where it goes on to the next round. The
// units that waited for it are its own from its start.
func (l *life) runRound(ctx context.Context, r *round) (seam.State, error) {
	l.round, l.pending = r.n, nil
	if end, err := l.planRound(ctx, r); end != "" || err != nil {
		return end, err
	}
	if len(r.applies) == 0 {
		return l.unapplied(), nil
	}
	if end, err := l.approve(ctx, r); end != "" || err != nil {
		return end, err
	}
	return l.applyRound(ctx, r, l.planned(r))
}

// unapplied is how a round with nothing to apply closes the run (4.3.9,
// 4.5.6): done, but where units still wait in a run that applies, which
// would plan them again with nothing applied since: failed. A plan whose
// offer was taken applies as an apply does.
func (l *life) unapplied() seam.State {
	if len(l.pending) > 0 && (l.st.Verb != config.VerbPlan || l.taken) {
		return seam.StateFailed
	}
	return seam.StateDone
}

// close writes the run's close, ending as end, or failed where cause is an
// error, which comes back beside what closing it gave; but a cancel that
// landed outranks both, as does an end the record came to itself (4.8).
// Where ctx has ended, the run's process is stopping, and the record closes
// the run once it has gone (4.6.6); but one stopping mid-apply has written
// what Terragrunt reported, and its close is written as it stops, on a
// context of its own (go-concurrency 5), as is an end the run came to.
func (l *life) close(ctx context.Context, end seam.State, cause error) error {
	if ctx.Err() != nil {
		if cause != nil && !l.stopping {
			return cause
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.WithoutCancel(ctx), stopGrace)
		defer cancel()
	}
	if cause != nil {
		end = seam.StateFailed
	}
	// A record that can't be read fails the close's append as well, which
	// says so.
	if st, err := l.state(ctx); err == nil && endOf(st) != "" {
		end = endOf(st)
	}
	return errors.Join(cause, l.recordClose(ctx, end))
}

// recordClose records the run's close, ending as end, or as the run ended
// where another process ended it first: an ended run is never left without
// its close. A run closed already needs none.
func (l *life) recordClose(ctx context.Context, end seam.State) error {
	_, err := l.record(ctx, l.finished(end))
	refused, ok := errors.AsType[*record.RefusedError](err)
	switch {
	case !ok:
	case refused.Run.Finished != nil:
		err = nil
	case refused.Run.State.Ended():
		_, err = l.record(ctx, l.finished(refused.Run.State))
	}
	return err
}

// record appends ev to the run, and is the state it leaves. A refusal is
// a *record.RefusedError.
func (l *life) record(ctx context.Context, ev seam.Event) (record.RunState, error) {
	_, st, err := l.run.Append(ctx, ev)
	return l.kept(st, err)
}

// write records ev, an event the run's state doesn't fold from, as record
// does.
func (l *life) write(ctx context.Context, ev seam.Event) error {
	_, err := l.run.Write(ctx, ev)
	_, err = l.kept(record.RunState{}, err)
	return err
}

// state is the run as its record stands.
func (l *life) state(ctx context.Context) (record.RunState, error) {
	return l.kept(l.run.State(ctx))
}

// kept is st and err, but where err is an event recorded whose aftermath
// failed: the event took, so the run carries on, and Run gives the error.
func (l *life) kept(st record.RunState, err error) (record.RunState, error) {
	if recorded, ok := errors.AsType[*record.RecordedError](err); ok {
		l.keep(recorded)
		return recorded.Run, nil
	}
	return st, err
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
	// started is whether Terragrunt's process started.
	started bool
	// cancelled is whether a cancel had landed by the time Terragrunt was
	// done, which interrupted it where it was still running, or by the time
	// it was to start, which it then never did.
	cancelled bool
	// err is Terragrunt's own: a run it couldn't read, or one it was
	// interrupted in, as for a process group that couldn't be recorded.
	err error
}

// terragrunt runs c through do, its events and log the run's, its process
// group recorded on the run while it runs. Where a cancel has landed, or
// the run has ended, by the time it's to start, it starts nothing. A cancel
// landing ends do's context, which has the runner interrupt Terragrunt
// alone and wait for it to exit and report (decision 52), as does a
// process group that can't be recorded, which would leave the run's tools
// unseen were its process to stop. Where ctx ends, Terragrunt is
// interrupted alike, and its report is still given.
func (l *life) terragrunt(ctx context.Context, c call, do func(context.Context, terragrunt.RunInput) (terragrunt.Outcome, error)) (ran, error) {
	st, err := l.state(ctx)
	if err != nil {
		return ran{}, err
	}
	if endOf(st) != "" {
		return ran{tofu: newTofuLines(), cancelled: true}, nil
	}
	runCtx, interrupt := context.WithCancel(ctx)
	defer interrupt()
	var wg sync.WaitGroup
	wg.Go(func() {
		select {
		case <-l.watch.cancelled:
			interrupt()
		case <-runCtx.Done():
		}
	})
	s := newStream(l.run, c.phase, c.round, len(c.units))
	var (
		started  bool
		startErr error
	)
	o, err := do(runCtx, terragrunt.RunInput{
		Root:        l.spec.Root,
		Units:       c.units,
		Profile:     c.profile,
		SourceMap:   l.spec.SourceMap,
		Parallelism: l.spec.Parallelism,
		Dir:         c.dir,
		Events:      func(e terragrunt.Event) { s.see(ctx, e) },
		Log:         l.log,
		OnStart: func(p runner.Started) {
			started = true
			if startErr = l.run.ToolsStarted(p.Pid); startErr != nil {
				interrupt()
			}
		},
	})
	interrupt()
	wg.Wait()
	l.keep(errors.Join(l.run.ToolsExited(), s.err, o.LogErr))
	return ran{outcome: o, tofu: s.tofu, started: started, cancelled: l.watch.isCancelled(), err: errors.Join(err, startErr)}, nil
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
