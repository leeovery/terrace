package engine

import (
	"context"
	"errors"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// applyFree applies or destroys every unit with no plan phase and no
// question, in a tier that allows the verb: Terragrunt plans as it applies
// (4.3.3).
func (l *life) applyFree(ctx, out, lines context.Context) (seam.State, error) {
	dir, err := l.run.RoundDir(1)
	if err != nil {
		return "", err
	}
	r := &round{n: 1, units: l.spec.Units, dir: dir, applies: l.spec.Units}
	if end, err := l.startApply(ctx, r); end != "" || err != nil {
		return end, err
	}
	return l.applyRound(ctx, out, lines, r, toldChanges{})
}

// applyRound applies round r: exactly its saved plans, from the folder its
// summary came from (4.5.1), or for a destroy Terragrunt's own destroy of
// the units they hold (decision 49), or where r has no plans, its units
// with no plan phase. Terragrunt orders the units. The credentials it
// applies with are recorded before Terragrunt starts (6.1.3, 6.2.1). Once
// Terragrunt is started, all it writes is on out, however the run's
// process stops: each unit's result and the round's finish; its lines, and
// each unit's apply as OpenTofu says it's done, are on lines. The delete
// sign-in's keys it applied with go as Terragrunt ends: a later round that
// deletes signs in again (4.5.8). It is how the run closes after it, or ""
// where units wait for the next round.
func (l *life) applyRound(ctx, out, lines context.Context, r *round, planned changes) (seam.State, error) {
	r.applyBegan = l.e.now()
	in := terragrunt.ApplyInput{Verb: l.applyVerb(), Plans: r.planDir}
	c := call{
		phase: seam.PhaseApply, round: r.n, command: string(in.Verb), units: r.applies, dir: r.dir, profile: l.applyProfile(),
		keyed: l.keyed(r), planned: planned,
	}
	ran, err := l.terragrunt(ctx, lines, c, func(ctx context.Context, ri terragrunt.RunInput) (terragrunt.Outcome, error) {
		l.keep(l.recordPhase(ri))
		in.RunInput = ri
		l.applyStarted = true
		return l.e.Terragrunt.Apply(ctx, in)
	})
	l.signIn.drop()
	if err != nil {
		return "", err
	}
	l.keep(ran.err)
	return l.finishApply(ctx, out, r, ran, planned)
}

// finishApply writes on out what round r's apply came to, and the round's
// finish, and is how the run closes after it, or "" where units wait for
// the next round. The run's process stopping as Terragrunt applied, or
// before the run goes on, fails the run, which goes no further: ctx's
// error is what that gives, and the round's finish waits for no next
// round, which won't begin (4.6.6).
func (l *life) finishApply(ctx, out context.Context, r *round, ran ran, planned changes) (seam.State, error) {
	s, err := l.settle(out, r.n, r.applies, ran, planned)
	end, stopped := l.afterApply(r.n, ran, s), ran.stopped
	if end == "" {
		stopped = ctx.Err()
	}
	if stopped != nil {
		end, l.stopped = seam.StateFailed, true
	}
	if err != nil {
		return "", errors.Join(err, stopped)
	}
	finish := seam.RoundFinished{Round: r.n, Applied: s.applied, Totals: s.totals, Duration: min(l.e.now().Sub(r.applyBegan), seam.MaxDuration)}
	if end == "" {
		finish.Waiting = l.pending
	}
	st, err := l.record(out, finish)
	if err != nil {
		end, err = interrupted(err)
		return end, errors.Join(err, stopped)
	}
	if landed := endOf(st); landed != "" {
		end = landed
	}
	return end, stopped
}

// afterApply is how the run closes once round n's apply has settled as s,
// or "" where it goes on: failed where a unit failed, which keeps the run
// from its next round (4.6.3), where Terragrunt failed or was interrupted,
// which is never a success, or where units wait though nothing applied
// since they were planned, which would only plan them again; done where
// none waits. A cancel that landed outranks them all, as the record says
// once the round has finished. The units the apply sends on wait for the
// next round, which the run's rounds count.
func (l *life) afterApply(n int, ran ran, s settled) seam.State {
	l.pending = append(l.pending, s.waits...)
	if len(s.waits) > 0 {
		l.rounds = max(l.rounds, n+1)
	}
	switch {
	case s.failed || ran.err != nil || ran.outcome.Signalled:
		return seam.StateFailed
	case len(l.pending) == 0:
		return seam.StateDone
	case !s.progressed:
		return seam.StateFailed
	}
	return ""
}

// settled is what a round's apply came to.
type settled struct {
	applied []unit.Path
	totals  seam.Totals
	failed  bool
	// waits are the units the apply sends to the next round: those whose
	// saved plan OpenTofu refused as stale (4.5.3), and those Terragrunt
	// stopped for one that was.
	waits []seam.UnitWait
	// progressed is whether anything changed since the round planned: a
	// unit applied, or its state changed under a stale plan.
	progressed bool
}

// settle writes each of units' results of round n's apply, in run order,
// as Terragrunt's results say: never re-derived (decision 56). Each goes
// through the round's end (ending.conclude), against what the unit settled
// as as it finished. Each is the run's whether or not its event could be
// written, which the error says, and the round's progress ends counting
// them. A unit Terragrunt didn't run has no result of its own, and fails
// the round: the close reads it not reached, as the run ends. A unit whose
// error its errors block ignored reads unknown, but applied where OpenTofu
// said its apply was done, and is left out of the run from then on, as one
// its exclude block leaves out is. Where Terragrunt reported none, as where
// it refused the apply before it started, every unit is held back alike.
func (l *life) settle(ctx context.Context, n int, units []terragrunt.Unit, ran ran, planned changes) (settled, error) {
	results := byUnit(ran.outcome.Results)
	if len(results) == 0 {
		return settled{failed: true}, nil
	}
	stale := staleOnes(units, results)
	a := &roundApply{l: l, n: n, ran: ran, planned: planned}
	end := l.ending(seam.PhaseApply, n, ran, len(units))
	var errs []error
	for _, u := range units {
		res := results[u.Path]
		res.Unit = u.Path
		errs = append(errs, end.conclude(ctx, u.Path, a.verdictOf(res, stale[u.Path])))
	}
	errs = append(errs, end.progress(ctx))
	return a.settled, errors.Join(errs...)
}

// roundApply is round n's apply as ran went, its units to change what
// planned says, and what its units' results come to as each is read.
type roundApply struct {
	l       *life
	n       int
	ran     ran
	planned changes
	settled settled
}

// verdictOf is the report's word res of its unit's apply, counted into the
// round's. Where the report has no word of its own of a unit that settled
// as it finished, or ignored its error, the unit's apply stands
// (ending.conclude), and counts as the round's. A stale plan sends its unit
// on to the next round.
func (a *roundApply) verdictOf(res terragrunt.Result, stale *seam.Wait) verdict {
	s := &a.settled
	_, live := a.ran.live[res.Unit]
	ignored := res.Status == terragrunt.StatusErrorIgnored
	if ignored || res.Status == terragrunt.StatusExcluded {
		a.l.leftOut[res.Unit] = true
	}
	switch {
	case stale != nil:
		s.waits, s.progressed = append(s.waits, seam.UnitWait{Unit: res.Unit, Wait: *stale}), true
		return verdict{waits: a.n + 1}
	case live && (unworded(res.Status) || ignored):
		s.apply(res.Unit, a.planned.applied(res.Unit, a.ran.tofu))
		return verdict{yields: true}
	case res.Status == terragrunt.StatusSucceeded:
		done := a.planned.applied(res.Unit, a.ran.tofu)
		s.apply(res.Unit, done)
		return verdict{event: seam.UnitApplied{Unit: res.Unit, Round: a.n, Changes: done.changes, Duration: duration(res)}, unchanged: done.unchanged}
	case res.Status == terragrunt.StatusFailed:
		s.failed = true
		return verdict{event: applyFailedOf(a.n, res, a.ran, a.planned)}
	case res.Status == terragrunt.StatusEarlyExit:
		return verdict{event: skippedOf(a.n, res)}
	case res.Status == terragrunt.StatusExcluded:
		return verdict{event: excludedOf(res)}
	case res.Status == terragrunt.StatusNotRun:
		s.failed = true
		return verdict{unworded: true}
	case ignored:
		return verdict{result: new(unfinishedResult(res, a.n, a.ran, a.planned))}
	default:
		s.failed = s.failed || res.Status != terragrunt.StatusCancelled
		return verdict{result: new(unfinishedResult(res, a.n, a.ran, a.planned)), unworded: true}
	}
}

// apply counts u's apply, which applied a, into the round's: its totals,
// and u among the units applied where it changed anything.
func (s *settled) apply(u unit.Path, a appliedChanges) {
	s.totals, s.progressed = s.totals.Plus(a.totals), true
	if !a.unchanged {
		s.applied = append(s.applied, u)
	}
}

// staleOnes are why units whose plan can't hold wait: OpenTofu refused
// each's saved plan as stale, or Terragrunt stopped it for a unit that
// waits so.
func staleOnes(units []terragrunt.Unit, results map[unit.Path]terragrunt.Result) map[unit.Path]*seam.Wait {
	waits := map[unit.Path]*seam.Wait{}
	for _, u := range units {
		if res := results[u.Path]; res.Status == terragrunt.StatusFailed && res.Stale {
			waits[u.Path] = &seam.Wait{Reason: seam.WaitReasonStale}
		}
	}
	for joined := true; joined; {
		joined = false
		for _, u := range units {
			res := results[u.Path]
			if res.Status == terragrunt.StatusEarlyExit && waits[u.Path] == nil && waits[res.Ancestor] != nil {
				waits[u.Path] = &seam.Wait{Reason: seam.WaitReasonDependency, From: []unit.Path{res.Ancestor}}
				joined = true
			}
		}
	}
	return waits
}

func applyFailedOf(n int, res terragrunt.Result, ran ran, planned changes) seam.UnitFailed {
	result := unfinishedResult(res, n, ran, planned)
	result.Diagnostic = diagnosticOf(res, ran.outcome)
	return seam.UnitFailed{
		Unit: res.Unit, Phase: seam.PhaseApply, Round: n, Applied: result.Applied, Planned: result.Planned,
		Duration: duration(res), Failure: result.Failure,
	}
}

// unfinishedResult is the result of round n of a unit whose apply didn't
// finish, failed, cancelled or unknown, as Terragrunt's report says how it
// ended: what of its plan OpenTofu's own lines say it applied, and didn't.
// An unknown unit may have applied what no line says, as may a failed one
// where the log was read short, the lines that would say so missing: it
// never claims a change didn't apply, or a resource stands as it was
// (decision 56). An unknown unit of a Terragrunt killed at the end of its
// grace says so (4.8.11).
func unfinishedResult(res terragrunt.Result, n int, ran ran, planned changes) seam.Result {
	result := resultOf(res, n)
	result.Applied, result.Planned, result.Failure = planned.unfinished(res.Unit, ran.tofu)
	if result.Outcome == seam.OutcomeUnknown || result.Outcome == seam.OutcomeFailed && ran.short {
		result.NotApplied, result.Standing = nil, nil
	}
	if result.Outcome == seam.OutcomeUnknown && ran.outcome.Killed {
		result.Why = seam.UnknownWhyKilled
	}
	return result
}

// resultOf is a unit's result of round n as Terragrunt's report says how
// it ended: mapped, never re-derived. A status Terragrunt adds, as a unit
// whose error its errors block ignored, which applied nothing it can say,
// reads unknown. A unit not run, or left out, has no result of its own.
func resultOf(res terragrunt.Result, n int) seam.Result {
	r := seam.Result{Unit: res.Unit, Round: n, Duration: duration(res), Outcome: seam.OutcomeUnknown}
	switch res.Status {
	case terragrunt.StatusSucceeded:
		r.Outcome = seam.OutcomeApplied
	case terragrunt.StatusFailed:
		r.Outcome = seam.OutcomeFailed
	case terragrunt.StatusEarlyExit:
		r.Outcome, r.Needs = seam.OutcomeSkipped, res.Ancestor
	case terragrunt.StatusCancelled:
		r.Outcome = seam.OutcomeCancelled
	case terragrunt.StatusUnknown, terragrunt.StatusErrorIgnored, terragrunt.StatusNotRun, terragrunt.StatusExcluded:
	}
	return r
}

// appliedChanges are what a unit's apply changed.
type appliedChanges struct {
	changes []seam.Change
	totals  seam.Totals
	// unchanged is whether it had nothing to change, which folds it into
	// the no-changes count (4.3.3).
	unchanged bool
}

// changes says what an apply's units were to change, and what they did: a
// unit applied, and one whose apply didn't finish.
type changes interface {
	applied(u unit.Path, tofu *tofuLines) appliedChanges
	unfinished(u unit.Path, tofu *tofuLines) (applied, planned int, f seam.Failure)
}

// savedChanges are a round's saved plans: a unit applied applied its plan
// whole, and a unit whose apply didn't finish applied what OpenTofu's own
// lines say of each change, and nothing they don't.
type savedChanges struct {
	facts map[unit.Path]plan.Unit
}

func (c savedChanges) applied(u unit.Path, _ *tofuLines) appliedChanges {
	f := c.facts[u]
	return appliedChanges{changes: f.Changes, totals: f.Totals()}
}

func (c savedChanges) unfinished(u unit.Path, tofu *tofuLines) (int, int, seam.Failure) {
	var (
		applied int
		f       seam.Failure
	)
	planned := c.facts[u].Changes
	claimed := map[string]bool{}
	for _, change := range planned {
		if change.Deposed != "" {
			claimed[change.Deposed] = true
		}
	}
	for _, change := range planned {
		switch told, stands := tofu.tell(u, change, claimed); told {
		case toldApplied:
			applied++
		case toldNotApplied:
			f.NotApplied = append(f.NotApplied, change)
			if stands {
				f.Standing = append(f.Standing, change.Address)
			}
		case toldNothing:
		}
	}
	return applied, len(planned), f
}

// planned are what round r's apply was to change: its saved plans.
func (l *life) planned(r *round) changes {
	saved := savedChanges{facts: r.facts}
	if l.st.Verb == config.VerbDestroy {
		return destroyedChanges{saved}
	}
	return saved
}

// destroyedChanges are a destroy's reviewed plans. Terragrunt's destroy
// plans again (decision 49), so a unit destroyed destroyed what OpenTofu's
// own lines say, as of an apply with no plan phase; one whose destroy
// didn't finish is told against its reviewed plan.
type destroyedChanges struct {
	savedChanges
}

func (destroyedChanges) applied(u unit.Path, tofu *tofuLines) appliedChanges {
	return toldChanges{}.applied(u, tofu)
}

// toldChanges are an apply's with no plan phase, which only OpenTofu's own
// lines say: each resource it finished, its plan's count, and its apply's
// counts, a unit that changed nothing folding into no changes.
type toldChanges struct{}

func (toldChanges) applied(u unit.Path, tofu *tofuLines) appliedChanges {
	done := tofu.changes(u)
	totals, counted := tofu.complete[u]
	if !counted {
		totals = seam.Count(done)
	}
	return appliedChanges{changes: done, totals: totals, unchanged: counted && totals.IsZero() && len(done) == 0}
}

func (toldChanges) unfinished(u unit.Path, tofu *tofuLines) (int, int, seam.Failure) {
	applied := len(tofu.finished[u])
	return applied, max(tofu.planned[u], applied), seam.Failure{}
}

// startApply begins round r's apply, which every round's apply records
// before anything applies (4.4.7), once the account guard lets it (2.5.3).
// A round that applies with the delete sign-in's keys begins only with
// keys the run took for it, still live: a sign-in on the record with none
// taken, or keys that lapsed before its apply began, apply nothing, and
// fail the run.
func (l *life) startApply(ctx context.Context, r *round) (seam.State, error) {
	if r.keyed {
		k, ok := l.signIn.live(l.e.now())
		if !ok {
			return "", ErrNoSignInKeys
		}
		r.keys = &k
	}
	if err := l.ensureAccounts(ctx, r); err != nil {
		return "", err
	}
	if _, err := l.record(ctx, seam.ApplyStarted{Round: r.n}); err != nil {
		return interrupted(err)
	}
	return "", nil
}
