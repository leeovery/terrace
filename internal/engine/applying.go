package engine

import (
	"context"

	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// applyFree applies or destroys every unit with no plan phase and no
// question, in a tier that allows the verb: Terragrunt plans as it applies
// (4.3.3).
func (l *life) applyFree(ctx context.Context) (seam.State, error) {
	dir, err := l.run.RoundDir(1)
	if err != nil {
		return "", err
	}
	r := &round{n: 1, units: l.spec.Units, dir: dir, applies: l.spec.Units}
	if end, err := l.startApply(ctx, r); end != "" || err != nil {
		return end, err
	}
	return l.applyRound(ctx, r, toldChanges{})
}

// applyRound applies round r: exactly its saved plans, from the folder its
// summary came from (4.5.1), or for a destroy Terragrunt's own destroy of
// the units they hold (decision 49), or where r has no plans, its units
// with no plan phase. Terragrunt orders the units. It writes each unit's
// result and the round's finish, and is how the run closes after it, or ""
// where units wait for the next round.
func (l *life) applyRound(ctx context.Context, r *round, planned changes) (seam.State, error) {
	started := l.e.now()
	in := terragrunt.ApplyInput{Verb: l.applyVerb(), Plans: r.planDir}
	c := call{phase: seam.PhaseApply, round: r.n, units: r.applies, dir: r.dir, profile: l.applyProfile()}
	ran, err := l.terragrunt(ctx, c, func(ctx context.Context, ri terragrunt.RunInput) (terragrunt.Outcome, error) {
		in.RunInput = ri
		return l.e.Terragrunt.Apply(ctx, in)
	})
	if err != nil {
		return "", err
	}
	if !ran.cancelled {
		l.keep(ran.err)
	}
	s, err := l.settle(ctx, r.n, r.applies, ran, planned)
	if err != nil {
		return "", err
	}
	end := l.afterApply(ran, s)
	finish := seam.RoundFinished{Round: r.n, Applied: s.applied, Totals: s.totals, Duration: min(l.e.now().Sub(started), seam.MaxDuration)}
	if end == "" {
		finish.Waiting = l.pending
	}
	st, err := l.record(ctx, finish)
	if err != nil {
		return interrupted(err)
	}
	if landed := endOf(st); landed != "" {
		return landed, nil
	}
	return end, nil
}

// afterApply is how the run closes once a round's apply has settled as s,
// or "" where it goes on: failed where a unit failed, which keeps the run
// from its next round (4.6.3), or where units wait though nothing applied
// since they were planned, which would only plan them again; done where
// none waits. A cancel that landed outranks them all, as the record says
// once the round has finished.
func (l *life) afterApply(ran ran, s settled) seam.State {
	l.pending = append(l.pending, s.waits...)
	switch {
	case s.failed || ran.err != nil:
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
// as Terragrunt's results say: never re-derived (decision 56).
func (l *life) settle(ctx context.Context, n int, units []terragrunt.Unit, ran ran, planned changes) (settled, error) {
	results := byUnit(ran.outcome.Results)
	stale := staleOnes(units, results)
	var s settled
	for _, u := range units {
		res := results[u.Path]
		var err error
		switch {
		case stale[u.Path] != nil:
			s.waits, s.progressed = append(s.waits, seam.UnitWait{Unit: u.Path, Wait: *stale[u.Path]}), true
		case res.Status == terragrunt.StatusSucceeded:
			a := planned.applied(res.Unit, ran.tofu)
			s.totals, s.progressed = s.totals.Plus(a.totals), true
			if !a.unchanged {
				s.applied = append(s.applied, res.Unit)
			}
			err = l.writeApplied(ctx, n, res, a)
		case res.Status == terragrunt.StatusFailed:
			s.failed = true
			err = l.writeApplyFailed(ctx, n, res, ran, planned)
		case res.Status == terragrunt.StatusEarlyExit:
			err = l.writeSkipped(ctx, n, res)
		case res.Status == terragrunt.StatusExcluded:
			err = l.write(ctx, excludedOf(res))
		default:
			s.failed = s.failed || res.Status != terragrunt.StatusCancelled && res.Status != terragrunt.StatusErrorIgnored
			l.results = append(l.results, resultOf(res, n))
		}
		if err != nil {
			return settled{}, err
		}
	}
	return s, nil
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

// writeApplied writes a unit that applied a, or folds it into no changes
// where it had none.
func (l *life) writeApplied(ctx context.Context, n int, res terragrunt.Result, a appliedChanges) error {
	if a.unchanged {
		l.unchanged[res.Unit] = true
		return nil
	}
	l.totals = l.totals.Plus(a.totals)
	l.results = append(l.results, seam.Result{
		Unit: res.Unit, Outcome: seam.OutcomeApplied, Round: n, Duration: duration(res),
		Applied: len(a.changes), Planned: len(a.changes),
	})
	return l.write(ctx, seam.UnitApplied{Unit: res.Unit, Round: n, Changes: a.changes, Duration: duration(res)})
}

func (l *life) writeApplyFailed(ctx context.Context, n int, res terragrunt.Result, ran ran, planned changes) error {
	applied, of, failure := planned.failed(res.Unit, ran.tofu)
	failure.Diagnostic = diagnosticOf(res, ran.outcome)
	result := resultOf(res, n)
	result.Applied, result.Planned, result.Failure = applied, of, failure
	l.results = append(l.results, result)
	return l.write(ctx, seam.UnitFailed{
		Unit: res.Unit, Phase: seam.PhaseApply, Round: n, Applied: applied, Planned: of,
		Duration: duration(res), Failure: failure,
	})
}

// resultOf is a unit's result of round n as Terragrunt's report says how
// it ended: mapped, never re-derived. A status Terragrunt adds, as a unit
// whose error its errors block ignored, which applied nothing it can say,
// reads unknown.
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
	case terragrunt.StatusNotRun:
		r.Outcome, r.Unreached = seam.OutcomeNotReached, seam.StateFailed
	case terragrunt.StatusUnknown, terragrunt.StatusErrorIgnored, terragrunt.StatusExcluded:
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

// changes says what an apply's units were to change, and what they did.
type changes interface {
	applied(u unit.Path, tofu *tofuLines) appliedChanges
	failed(u unit.Path, tofu *tofuLines) (applied, planned int, f seam.Failure)
}

// savedChanges are a round's saved plans: a unit applied applied its plan
// whole, and a unit that failed applied what OpenTofu's own lines say of
// each change, and nothing they don't.
type savedChanges struct {
	facts map[unit.Path]plan.Unit
}

func (c savedChanges) applied(u unit.Path, _ *tofuLines) appliedChanges {
	f := c.facts[u]
	return appliedChanges{changes: f.Changes, totals: f.Totals()}
}

func (c savedChanges) failed(u unit.Path, tofu *tofuLines) (int, int, seam.Failure) {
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

func (toldChanges) failed(u unit.Path, tofu *tofuLines) (int, int, seam.Failure) {
	applied := len(tofu.finished[u])
	return applied, max(tofu.planned[u], applied), seam.Failure{}
}

// startApply begins round r's apply, which every round's apply records
// before anything applies (4.4.7), once the account guard lets it (2.5.3),
// and records the credentials it applies with (6.1.3).
func (l *life) startApply(ctx context.Context, r *round) (seam.State, error) {
	if err := l.ensureAccounts(ctx, r); err != nil {
		return "", err
	}
	if _, err := l.record(ctx, seam.ApplyStarted{Round: r.n}); err != nil {
		return interrupted(err)
	}
	l.begun = true
	l.keep(l.recordPhase())
	return "", nil
}
