package engine

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// round is one of a run's rounds: the units it plans, what their plans
// hold, and what it applies (4.5.4).
type round struct {
	n     int
	units []terragrunt.Unit
	// dir is the round's folder in the record, and planDir the folder of its
	// saved plans in it.
	dir, planDir         string
	plannedAt, expiresAt time.Time
	// applyBegan is when its apply began, which its finish counts from.
	applyBegan time.Time
	need       seam.Need
	// keyed is whether it applies with the delete sign-in's keys, as its
	// plan needs the sign-in (6.1.1), and keys are the keys taken for it
	// once its apply begins.
	keyed  bool
	keys   *cloud.Keys
	facts  map[unit.Path]plan.Unit
	waits  map[unit.Path]seam.Wait
	mocked map[unit.Path]seam.Mocks
	// applies are the units it applies: those whose plan changes something,
	// that don't wait and weren't planned against mocks from outside.
	applies []terragrunt.Unit
	// flags are the flags its plans raise beside their changes': the units
	// that wait, those mocked, and those that failed.
	flags    []seam.Flag
	excluded []seam.UnitExcluded
	// notPlanned are the units that neither planned nor were left out: their
	// plan failed, or didn't run or end as Terragrunt can say. Any fails the
	// round.
	notPlanned []seam.UnitNotPlanned
}

// planRound plans r's units with their plans saved in the round's folder
// (4.3.1), and writes each unit's plan and the round's summary, and is how
// the run closes after it, or "" where it goes on: cancelled where a cancel
// landed, failed where a unit's plan failed, or where Terragrunt was
// interrupted for its process group, as the record's error kept says.
// Where ctx has ended, the run's process is stopping, and the round goes
// no further: no summary, no question. Its plans are as old as its start,
// which their expiry runs from. Terragrunt's lines are written on lines.
func (l *life) planRound(ctx, lines context.Context, r *round) (seam.State, error) {
	dir, err := l.run.RoundDir(r.n)
	if err != nil {
		return "", err
	}
	r.dir, r.plannedAt = dir, l.e.now()
	in := terragrunt.PlanInput{Destroy: l.st.Verb == config.VerbDestroy, Args: l.spec.Policy.PlanArgs}
	c := call{
		phase: seam.PhasePlan, round: r.n, command: "plan", units: r.units, dir: dir, profile: l.spec.Policy.Profiles[config.PhasePlan],
		mayWait: l.st.Verb != config.VerbDestroy,
	}
	ran, err := l.terragrunt(ctx, lines, c, func(ctx context.Context, ri terragrunt.RunInput) (terragrunt.Outcome, error) {
		in.RunInput = ri
		return l.e.Terragrunt.Plan(ctx, in)
	})
	switch {
	case err != nil:
		return "", err
	case ran.cancelled:
		l.keep(ran.err)
		return seam.StateCancelled, nil
	case ctx.Err() != nil:
		return "", errors.Join(l.stop(ctx), ran.err)
	case ran.err != nil:
		return "", fmt.Errorf("plan round %d: %w", r.n, ran.err)
	case ran.outcome.Signalled:
		return seam.StateFailed, nil
	}
	r.planDir = ran.outcome.PlanDir
	results := byUnit(ran.outcome.Results)
	if err := l.readPlans(r, ran.outcome); err != nil {
		return "", err
	}
	l.weigh(r, results)
	l.prunePlans(r, ran.outcome)
	if err := l.writePlans(ctx, r, results, ran); err != nil {
		return "", err
	}
	if _, err := l.record(ctx, l.summary(r)); err != nil {
		return interrupted(err)
	}
	if len(r.notPlanned) > 0 {
		return seam.StateFailed, nil
	}
	return "", nil
}

// readPlans reads the facts of each unit's saved plan, and keeps its JSON,
// masked, in the record (7.5.2). The facts are held, never read back from
// the masked copy, which reads both sides of a change hidden on both alike,
// and the plan's count of changes with them, which a unit the run never
// reaches carries.
// The plan's own JSON holds secrets in plain text, so it goes once read,
// but for a destroy's, which its destroy refuses a unit without (decision
// 49).
func (l *life) readPlans(r *round, o terragrunt.Outcome) error {
	r.facts = map[unit.Path]plan.Unit{}
	for _, u := range r.units {
		saved, ok := o.Plans[u.Path]
		if !ok {
			continue
		}
		data, err := os.ReadFile(saved.JSON)
		if err != nil {
			return fmt.Errorf("read the plan of %s: %w", u.Path, err)
		}
		f, err := plan.Read(u.Path, data, l.spec.Holding)
		if err != nil {
			return err
		}
		if err := l.run.SavePlanJSON(r.n, u.Path, f.Masked); err != nil {
			return err
		}
		r.facts[u.Path] = f
		l.tally.Read(u.Path, r.n, len(f.Changes))
		if l.st.Verb != config.VerbDestroy {
			l.keep(os.Remove(saved.JSON))
		}
	}
	return nil
}

// weigh settles what round r does with its plans: which units wait, which
// apply, the approval that needs (5.1), when its plan expires (2.4.3), and
// how many rounds the run now has (4.5.7). A destroy is one round, which
// Terragrunt orders (decision 49). A plan whose offer the apply's tiers
// refuse applies nothing.
func (l *life) weigh(r *round, results map[unit.Path]terragrunt.Result) {
	if l.st.Verb != config.VerbDestroy {
		r.waits, r.mocked = waitsOf(r.units, r.facts, results, l.mayApply)
	}
	offerRefused := l.st.Verb == config.VerbPlan && l.spec.Apply.Level == ""
	for _, u := range r.units {
		f, planned := r.facts[u.Path]
		_, waits := r.waits[u.Path]
		_, mocked := r.mocked[u.Path]
		if planned && f.HasChanges() && !waits && !mocked && !offerRefused {
			r.applies = append(r.applies, u)
		}
	}
	r.need = l.need(r)
	r.expiresAt = r.plannedAt.Add(l.spec.Policy.Expiry)
	l.rounds = max(l.rounds, r.n+layers(r.units, r.waits))
	l.pending = nil
	for _, u := range r.units {
		if w, ok := r.waits[u.Path]; ok {
			l.pending = append(l.pending, seam.UnitWait{Unit: u.Path, Wait: w})
		}
	}
}

// prunePlans deletes the saved plans of round r's units that don't apply in
// it, as soon as it knows which: unchanged, waiting or mocked. A plan holds
// secrets in plain text, and only an apply needs one.
func (l *life) prunePlans(r *round, o terragrunt.Outcome) {
	for _, u := range r.units {
		saved, ok := o.Plans[u.Path]
		if !ok || slices.ContainsFunc(r.applies, func(a terragrunt.Unit) bool { return a.Path == u.Path }) {
			continue
		}
		for _, file := range []string{saved.File, saved.JSON} {
			if file == "" {
				continue
			}
			if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
				l.keep(err)
			}
		}
	}
}

// need is the approval round r needs (5.1): none for nothing to apply or a
// tier that allows the apply; the click and the delete sign-in for a
// destroy, or a plan that deletes or replaces a resource, where the tier
// names a delete sign-in; else the click.
func (l *life) need(r *round) seam.Need {
	if len(r.applies) == 0 || l.applyPolicy().Level == config.LevelAllow {
		return seam.NeedNone
	}
	deletes := slices.ContainsFunc(r.applies, func(u terragrunt.Unit) bool { return r.facts[u.Path].Deletes() })
	if (l.st.Verb == config.VerbDestroy || deletes) && l.signInNamed() != "" {
		return seam.NeedClickAndSignin
	}
	return seam.NeedClick
}

// signInNamed is the delete sign-in the run's apply tier names, set up or
// not; empty where it names none.
func (l *life) signInNamed() config.ProfileName {
	return l.applyPolicy().Profiles[config.PhaseDeleteSignin]
}

// mayApply reports whether p is one of the run's units that Terragrunt has
// left out of none of its rounds so far.
func (l *life) mayApply(p unit.Path) bool {
	inRun := slices.ContainsFunc(l.spec.Units, func(u terragrunt.Unit) bool { return u.Path == p })
	return inRun && !l.leftOut[p]
}

// writePlans settles each of r's units' plan, in run order, as Terragrunt's
// results say how it went, each through the round's end (ending.conclude),
// against what the unit settled as as it finished, and the round's progress
// ends counting them. A unit that neither planned nor was left out fails
// the round, and its summary says it has no plan, with the unit it needed
// where Terragrunt skipped it for that unit's failure (4.6.4). A plan
// applies nothing, so one Terragrunt didn't run, or can't say how it ended,
// has no result of its own: the close reads it not reached, as the run
// ends; but where it settled as it finished, its plan stands.
func (l *life) writePlans(ctx context.Context, r *round, results map[unit.Path]terragrunt.Result, ran ran) error {
	whole := []terragrunt.Status{terragrunt.StatusSucceeded, terragrunt.StatusExcluded, terragrunt.StatusErrorIgnored}
	end := l.ending(seam.PhasePlan, r.n, ran, len(r.units))
	for _, u := range r.units {
		res := results[u.Path]
		v, err := l.planOf(r, res, ran.outcome)
		if err != nil {
			return err
		}
		if err := end.conclude(ctx, u.Path, v); err != nil {
			return err
		}
		_, live := ran.live[u.Path]
		if planned := slices.Contains(whole, res.Status) || live && unworded(res.Status); !planned {
			missing := seam.UnitNotPlanned{Unit: u.Path}
			if res.Status == terragrunt.StatusEarlyExit {
				missing.Needs = res.Ancestor
			}
			r.notPlanned = append(r.notPlanned, missing)
		}
	}
	return end.progress(ctx)
}

// planOf is the report's word res of its unit's plan in round r, flagged
// in the round's summary where it waits, was mocked or failed; none where
// Terragrunt didn't run it, or can't say how it ended.
func (l *life) planOf(r *round, res terragrunt.Result, o terragrunt.Outcome) (verdict, error) {
	var ev seam.Event
	switch res.Status {
	case terragrunt.StatusSucceeded:
		planned, err := l.plannedOf(r, res)
		if err != nil {
			return verdict{}, err
		}
		return verdict{event: planned, unchanged: planned.Unchanged()}, nil
	case terragrunt.StatusExcluded, terragrunt.StatusErrorIgnored:
		ex := excludedOf(res)
		r.excluded = append(r.excluded, ex)
		l.leftOut[ex.Unit] = true
		ev = ex
	case terragrunt.StatusFailed:
		ev = planFailedOf(r, res, o)
	case terragrunt.StatusEarlyExit:
		ev = skippedOf(r.n, res)
	case terragrunt.StatusNotRun, terragrunt.StatusUnknown, terragrunt.StatusCancelled:
		return verdict{unworded: true}, nil
	}
	return verdict{event: ev}, nil
}

// errNoSavedPlan is returned, wrapped, for a unit Terragrunt says planned
// whose plan it saved none of.
var errNoSavedPlan = errors.New("terragrunt reported it planned, and saved no plan")

func (l *life) plannedOf(r *round, res terragrunt.Result) (seam.UnitPlanned, error) {
	f, ok := r.facts[res.Unit]
	if !ok {
		return seam.UnitPlanned{}, fmt.Errorf("%s: %w", res.Unit, errNoSavedPlan)
	}
	l.changed = l.changed || f.HasChanges()
	ev := seam.UnitPlanned{Unit: res.Unit, Round: r.n, Changes: f.Changes, Outputs: f.Outputs, Duration: duration(res)}
	if w, ok := r.waits[res.Unit]; ok {
		ev.Wait = &w
		r.flags = append(r.flags, seam.Flag{Level: seam.FlagLevelNote, Kind: seam.FlagKindNextRound, Unit: res.Unit, Wait: &w})
	}
	if m, ok := r.mocked[res.Unit]; ok {
		ev.Mocks = &m
		r.flags = append(r.flags, seam.Flag{Level: seam.FlagLevelNote, Kind: seam.FlagKindMocked, Unit: res.Unit, Mocks: &m})
	}
	return ev, nil
}

func planFailedOf(r *round, res terragrunt.Result, o terragrunt.Outcome) seam.UnitFailed {
	failure := seam.Failure{Diagnostic: diagnosticOf(res, o)}
	r.flags = append(r.flags, seam.Flag{Level: seam.FlagLevelError, Kind: seam.FlagKindError, Unit: res.Unit, Diagnostic: failure.Diagnostic})
	return seam.UnitFailed{Unit: res.Unit, Phase: seam.PhasePlan, Round: r.n, Duration: duration(res), Failure: failure}
}

// skippedOf is a unit of round n that didn't run because the unit it
// waited on stopped (4.6.2).
func skippedOf(n int, res terragrunt.Result) seam.UnitSkipped {
	return seam.UnitSkipped{Unit: res.Unit, Round: n, Needs: res.Ancestor, Duration: duration(res)}
}

// summary is round r's summary (7.2): its plans' changes and flags, with
// the units that wait, those mocked and those that failed flagged, and the
// units left out. A round with nothing to apply has no expiry.
func (l *life) summary(r *round) seam.Summary {
	var planned []plan.Unit
	for _, u := range r.units {
		if f, ok := r.facts[u.Path]; ok {
			planned = append(planned, f)
		}
	}
	s := plan.Summarize(l.st.Verb, planned)
	s.Round, s.Rounds, s.PlannedAt, s.Needs = r.n, l.rounds, r.plannedAt, r.need
	if len(r.applies) > 0 && len(r.notPlanned) == 0 {
		s.ExpiresAt = r.expiresAt
	}
	s.Flags = append(s.Flags, r.flags...)
	seam.SortFlags(s.Flags)
	s.Excluded = slices.Clone(r.excluded)
	s.NotPlanned = slices.Clone(r.notPlanned)
	for _, u := range r.applies {
		s.Applies = append(s.Applies, u.Path)
	}
	return s
}

// excludedOf is a unit Terragrunt left out of the run, which the close
// names with its reason.
func excludedOf(res terragrunt.Result) seam.UnitExcluded {
	reason := string(res.Reason)
	if reason == "" {
		reason = string(res.Status)
	}
	return seam.UnitExcluded{Unit: res.Unit, Reason: reason}
}

// diagnosticOf is a failed unit's diagnostic: its own words, verbatim, or
// where it has none, what Terragrunt said of the run's failure.
func diagnosticOf(res terragrunt.Result, o terragrunt.Outcome) []string {
	if len(res.Diagnostic) > 0 || o.Said == "" {
		return slices.Clone(res.Diagnostic)
	}
	return strings.Split(o.Said, "\n")
}

func byUnit(results []terragrunt.Result) map[unit.Path]terragrunt.Result {
	m := make(map[unit.Path]terragrunt.Result, len(results))
	for _, r := range results {
		m[r.Unit] = r
	}
	return m
}

// duration is how long a unit's run took, as Terragrunt's report says.
func duration(r terragrunt.Result) time.Duration {
	if r.Started.IsZero() || r.Ended.Before(r.Started) {
		return 0
	}
	return min(r.Ended.Sub(r.Started), seam.MaxDuration)
}
