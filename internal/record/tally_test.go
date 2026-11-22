package record_test

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

var (
	vpc     = path("acme-prod/production/platform/vpc")
	cache   = path("acme-prod/production/api/cache")
	transit = path("acme-prod/production/network/transit")
)

// changes are n changes, each adding a resource.
func changes(n int) []seam.Change {
	out := make([]seam.Change, n)
	for i := range out {
		out[i] = seam.Change{Kind: seam.ChangeKindAdd, Address: "terraform_data.r" + string(rune('a'+i))}
	}
	return out
}

// plannedEvent is u's plan in round, of n changes.
func plannedEvent(u unit.Path, round, n int) seam.UnitPlanned {
	return seam.UnitPlanned{Unit: u, Round: round, Changes: changes(n)}
}

// 4.6.6, 4.8.11, 3.4.26: a run whose process died closes with what its
// events hold of its units, each once: what applied in any round, what
// failed and what didn't run, what's unchanged and what Terragrunt left
// out, each unit of a round whose apply began that nothing settled
// unknown, as it may have applied, and the rest not reached. Totals count
// a finished round as its finish does, and the round under way as its
// units' applies do. A plan whose offer wasn't taken has no results.
func TestADeadRunsCloseCarriesWhatItsEventsHold(t *testing.T) {
	failure := seam.Failure{Diagnostic: []string{"Error: creating RDS DB Instance"}}
	wait := &seam.Wait{Reason: seam.WaitReasonMockOutputs, From: []unit.Path{vpc}}
	tests := []struct {
		name    string
		ev      seam.RunStarted
		before  []seam.Event
		approve bool
		after   []seam.Event
		want    record.Settled
	}{
		{
			name: "mid-apply",
			ev:   apply(vpc, cache, transit, database, etl),
			before: []seam.Event{
				plannedEvent(vpc, 1, 1), seam.UnitPlanned{Unit: cache, Round: 1}, seam.UnitExcluded{Unit: transit, Reason: "exclude block"},
				plannedEvent(database, 1, 2), seam.UnitPlanned{Unit: etl, Round: 1, Changes: changes(1), Wait: wait},
				summary(1, 2, seam.NeedClick, vpc), asks(1, seam.NeedClick),
			},
			approve: true,
			after:   []seam.Event{seam.ApplyStarted{Round: 1}, seam.UnitApplied{Unit: vpc, Round: 1, Changes: changes(1), Duration: 3 * time.Second}},
			want: record.Settled{
				Results: []seam.Result{
					{Unit: vpc, Outcome: seam.OutcomeApplied, Round: 1, Duration: 3 * time.Second, Applied: 1, Planned: 1},
					{Unit: database, Outcome: seam.OutcomeUnknown, Round: 1, Planned: 2},
					{Unit: etl, Outcome: seam.OutcomeNotReached, Round: 2, Unreached: seam.StateFailed},
				},
				Totals:    seam.Totals{Add: 1},
				Unchanged: []unit.Path{cache},
				Excluded:  []seam.UnitExcluded{{Unit: transit, Reason: "exclude block"}},
			},
		},
		{
			name: "in round 2, round 1 finished",
			ev:   apply(vpc, etl),
			before: []seam.Event{
				plannedEvent(vpc, 1, 1), seam.UnitPlanned{Unit: etl, Round: 1, Changes: changes(1), Wait: wait},
				summary(1, 2, seam.NeedClick, vpc), asks(1, seam.NeedClick),
			},
			approve: true,
			after: []seam.Event{
				seam.ApplyStarted{Round: 1}, seam.UnitApplied{Unit: vpc, Round: 1, Changes: changes(1)},
				seam.RoundFinished{Round: 1, Applied: []unit.Path{vpc}, Totals: seam.Totals{Add: 1, Change: 1}, Waiting: []seam.UnitWait{{Unit: etl, Wait: *wait}}},
				plannedEvent(etl, 2, 3), summary(2, 2, seam.NeedNone, etl), seam.ApplyStarted{Round: 2},
			},
			want: record.Settled{
				Results: []seam.Result{
					{Unit: vpc, Outcome: seam.OutcomeApplied, Round: 1, Applied: 1, Planned: 1},
					{Unit: etl, Outcome: seam.OutcomeUnknown, Round: 2, Planned: 3},
				},
				Totals: seam.Totals{Add: 1, Change: 1},
			},
		},
		{
			name: "a failure and a skip",
			ev:   apply(database, api),
			before: []seam.Event{
				plannedEvent(database, 1, 2), plannedEvent(api, 1, 1), summary(1, 1, seam.NeedClick, database), asks(1, seam.NeedClick),
			},
			approve: true,
			after: []seam.Event{
				seam.ApplyStarted{Round: 1},
				seam.UnitFailed{Unit: database, Phase: seam.PhaseApply, Round: 1, Applied: 1, Planned: 2, Failure: failure},
				seam.UnitSkipped{Unit: api, Round: 1, Needs: database},
			},
			want: record.Settled{
				Results: []seam.Result{
					{Unit: database, Outcome: seam.OutcomeFailed, Round: 1, Applied: 1, Planned: 2, Failure: failure},
					{Unit: api, Outcome: seam.OutcomeSkipped, Round: 1, Needs: database},
				},
			},
		},
		{
			name:  "an apply with no plan phase",
			ev:    allowed(apply(vpc, database)),
			after: []seam.Event{seam.ApplyStarted{Round: 1}, seam.UnitApplied{Unit: vpc, Round: 1, Changes: changes(2)}},
			want: record.Settled{
				Results: []seam.Result{
					{Unit: vpc, Outcome: seam.OutcomeApplied, Round: 1, Applied: 2, Planned: 2},
					{Unit: database, Outcome: seam.OutcomeUnknown, Round: 1},
				},
				Totals: seam.Totals{Add: 2},
			},
		},
		{
			name: "an apply that settled as it finished, which the report failed",
			ev:   allowed(apply(vpc)),
			after: []seam.Event{
				seam.ApplyStarted{Round: 1}, seam.UnitApplied{Unit: vpc, Round: 1, Changes: changes(1)},
				seam.UnitFailed{Unit: vpc, Phase: seam.PhaseApply, Round: 1, Applied: 1, Planned: 1, Failure: failure},
			},
			want: record.Settled{
				Results: []seam.Result{{Unit: vpc, Outcome: seam.OutcomeFailed, Round: 1, Applied: 1, Planned: 1, Failure: failure}},
			},
		},
		{
			name:  "an apply with no plan phase that changed nothing",
			ev:    allowed(apply(vpc, database)),
			after: []seam.Event{seam.ApplyStarted{Round: 1}, seam.UnitApplied{Unit: vpc, Round: 1}, seam.UnitApplied{Unit: database, Round: 1, Changes: changes(2)}},
			want: record.Settled{
				Results:   []seam.Result{{Unit: database, Outcome: seam.OutcomeApplied, Round: 1, Applied: 2, Planned: 2}},
				Totals:    seam.Totals{Add: 2},
				Unchanged: []unit.Path{vpc},
			},
		},
		{
			name:   "planning",
			ev:     apply(vpc, database),
			before: []seam.Event{plannedEvent(vpc, 1, 2)},
			want: record.Settled{
				Results: []seam.Result{
					{Unit: vpc, Outcome: seam.OutcomeNotReached, Round: 1, Planned: 2, Unreached: seam.StateFailed},
					{Unit: database, Outcome: seam.OutcomeNotReached, Round: 1, Unreached: seam.StateFailed},
				},
			},
		},
		{
			name:   "a plan planning",
			ev:     plan(vpc, cache, transit),
			before: []seam.Event{plannedEvent(vpc, 1, 1), seam.UnitPlanned{Unit: cache, Round: 1}, seam.UnitExcluded{Unit: transit, Reason: "exclude block"}},
			want: record.Settled{
				Unchanged: []unit.Path{cache},
				Excluded:  []seam.UnitExcluded{{Unit: transit, Reason: "exclude block"}},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run, lease, err := openStore(t, newClock()).Start(t.Context(), tt.ev, record.Facts{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			appendAll(t, run, tt.before...)
			if tt.approve {
				approve(t, run, q1)
			}
			appendAll(t, run, tt.after...)
			if err := lease.Close(); err != nil {
				t.Fatal(err)
			}

			close := stateOf(t, run).Finished

			if close == nil || close.End != seam.StateFailed || close.StoppedWhile == "" {
				t.Fatalf("the dead run's close = %+v, want failed, saying what it was doing", close)
			}
			got := record.Settled{Results: close.Results, Totals: close.Totals, Unchanged: close.Unchanged, Excluded: close.Excluded}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("the dead run's close holds\n%+v\nwant\n%+v", got, tt.want)
			}
		})
	}
}

// 3.4.26, 4.6.4: a tally settles each unit once: those it holds nothing
// of read not reached, as the run ended, in the round they wait for, or in
// the run's round with their plan's count there and any account guard's
// mismatch; a run done settles none so. Unchanged keep the units' order.
func TestATallySettlesEachUnitOnce(t *testing.T) {
	mismatch := &seam.AccountMismatch{Expected: "111122223333", Found: "444455556666", Profile: "acme-prod-apply"}
	wait := &seam.Wait{Reason: seam.WaitReasonStale}
	tally := func() *record.Tally {
		tally := record.NewTally()
		for _, ev := range []seam.Event{
			plannedEvent(api, 1, 1), plannedEvent(database, 1, 2), seam.UnitPlanned{Unit: etl, Round: 1, Changes: changes(1), Wait: wait},
			seam.UnitPlanned{Unit: stream, Round: 1, Changes: changes(4), Mocks: &seam.Mocks{Folders: []string{"../shared"}}},
		} {
			tally.Take(ev)
		}
		tally.Unchanged(cache, 1)
		tally.Unchanged(vpc, 1)
		tally.Refuse(database, mismatch)
		tally.Add(seam.Result{Unit: api, Outcome: seam.OutcomeCancelled, Round: 1})
		return tally
	}
	units := []unit.Path{vpc, api, database, etl, stream, cache}
	mocked := seam.Result{Unit: stream, Outcome: seam.OutcomeNotReached, Round: 1, Planned: 4, Mocks: &seam.Mocks{Folders: []string{"../shared"}}}
	cancelled := seam.Result{Unit: api, Outcome: seam.OutcomeCancelled, Round: 1}
	tests := []struct {
		end  seam.State
		want []seam.Result
	}{
		{seam.StateDone, []seam.Result{mocked, cancelled}},
		{seam.StateFailed, []seam.Result{
			mocked, cancelled,
			{Unit: database, Outcome: seam.OutcomeNotReached, Round: 1, Planned: 2, Unreached: seam.StateFailed, Mismatch: mismatch},
			{Unit: etl, Outcome: seam.OutcomeNotReached, Round: 2, Unreached: seam.StateFailed},
		}},
	}
	for _, tt := range tests {
		t.Run(string(tt.end), func(t *testing.T) {
			got := tally().Settle(units, 1, tt.end)

			if !reflect.DeepEqual(got.Results, tt.want) || !reflect.DeepEqual(got.Unchanged, []unit.Path{vpc, cache}) {
				t.Errorf("Settle(%s) = %+v, unchanged %v; want %+v, unchanged %v", tt.end, got.Results, got.Unchanged, tt.want, []unit.Path{vpc, cache})
			}
		})
	}
}

// A unit planned again in a later round is judged by its latest plan: its
// changes there, or unchanged where it has none, an output it changes
// counting as one.
func TestATallyJudgesAUnitByItsLatestPlan(t *testing.T) {
	tally := record.NewTally()
	tally.Take(seam.UnitPlanned{Unit: api, Round: 1})
	tally.Take(seam.UnitPlanned{Unit: api, Round: 2, Outputs: []string{"endpoint"}})
	tally.Take(plannedEvent(database, 1, 1))
	tally.Take(seam.UnitPlanned{Unit: database, Round: 2})

	got := tally.Settle([]unit.Path{api, database}, 2, seam.StateFailed)

	want := []seam.Result{{Unit: api, Outcome: seam.OutcomeNotReached, Round: 2, Unreached: seam.StateFailed}}
	if !reflect.DeepEqual(got.Results, want) || !reflect.DeepEqual(got.Unchanged, []unit.Path{database}) {
		t.Errorf("Settle() = %+v, unchanged %v; want %+v, unchanged [%s]", got.Results, got.Unchanged, want, database)
	}
}

// 3.4.26: a tally keeps each unit's latest word in a round, as Terragrunt's
// report outranks what settled as the unit finished: a later event, an
// exclusion, a result no event says, OpenTofu's counts, or a stale plan or
// the round's finish sending it on, each in place of what it held, what an
// earlier apply added to the round's totals taken back. An apply of no
// changes is unchanged where the tally read no plan of its unit in its
// round, as with no plan phase, and applied beside its plan.
func TestATallyKeepsEachUnitsLatestWordInARound(t *testing.T) {
	applied := seam.UnitApplied{Unit: database, Round: 1, Changes: changes(1)}
	nothing := seam.UnitApplied{Unit: database, Round: 1}
	failure := seam.Failure{Diagnostic: []string{`Error running hook "notify": exit status 1`}}
	tests := []struct {
		name          string
		events        []seam.Event
		then          func(*record.Tally)
		wantResults   []seam.Result
		wantUnchanged []unit.Path
		wantTotals    seam.Totals
	}{
		{
			name:        "a failure after an apply",
			events:      []seam.Event{applied, seam.UnitFailed{Unit: database, Phase: seam.PhaseApply, Round: 1, Applied: 1, Planned: 1, Failure: failure}},
			wantResults: []seam.Result{{Unit: database, Outcome: seam.OutcomeFailed, Round: 1, Applied: 1, Planned: 1, Failure: failure}},
		},
		{
			name:        "an apply of other changes after an apply",
			events:      []seam.Event{applied, seam.UnitApplied{Unit: database, Round: 1, Changes: changes(2)}},
			wantResults: []seam.Result{{Unit: database, Outcome: seam.OutcomeApplied, Round: 1, Applied: 2, Planned: 2}},
			wantTotals:  seam.Totals{Add: 2},
		},
		{
			name:   "a result no event says after an apply",
			events: []seam.Event{applied},
			then: func(t *record.Tally) {
				t.Add(seam.Result{Unit: database, Outcome: seam.OutcomeUnknown, Round: 1, Applied: 1, Planned: 1})
			},
			wantResults: []seam.Result{{Unit: database, Outcome: seam.OutcomeUnknown, Round: 1, Applied: 1, Planned: 1}},
		},
		{
			name:   "a round's finish sending it on after an apply",
			events: []seam.Event{applied, seam.RoundFinished{Round: 1, Waiting: []seam.UnitWait{{Unit: database, Reason: seam.WaitReasonStale}}}},
		},
		{
			name:   "an exclusion after an apply",
			events: []seam.Event{applied, seam.UnitExcluded{Unit: database, Reason: "exclude block"}},
		},
		{
			name:   "a stale plan sending it on after an apply",
			events: []seam.Event{applied},
			then: func(t *record.Tally) {
				t.Forget(database, 1)
				t.Wait(database, 2)
			},
		},
		{
			name:          "an apply of no changes, with no plan in its round",
			events:        []seam.Event{nothing},
			wantUnchanged: []unit.Path{database},
		},
		{
			name:        "an apply of no changes, beside its plan",
			events:      []seam.Event{plannedEvent(database, 1, 1), nothing},
			wantResults: []seam.Result{{Unit: database, Outcome: seam.OutcomeApplied, Round: 1}},
		},
		{
			name:        "OpenTofu's counts of an import after an apply of no changes",
			events:      []seam.Event{nothing},
			then:        func(t *record.Tally) { t.Applied(nothing) },
			wantResults: []seam.Result{{Unit: database, Outcome: seam.OutcomeApplied, Round: 1}},
		},
		{
			name:          "OpenTofu's counts of nothing after an apply beside its plan",
			events:        []seam.Event{plannedEvent(database, 1, 1), nothing},
			then:          func(t *record.Tally) { t.Unchanged(database, 1) },
			wantUnchanged: []unit.Path{database},
		},
		{
			name:   "an exclusion after a plan of no changes",
			events: []seam.Event{seam.UnitPlanned{Unit: database, Round: 1}, seam.UnitExcluded{Unit: database, Reason: "error ignored"}},
		},
		{
			name:        "an apply beside its plan",
			events:      []seam.Event{plannedEvent(database, 1, 1), applied},
			wantResults: []seam.Result{{Unit: database, Outcome: seam.OutcomeApplied, Round: 1, Applied: 1, Planned: 1}},
			wantTotals:  seam.Totals{Add: 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tally := record.NewTally()
			for _, ev := range tt.events {
				tally.Take(ev)
			}
			if tt.then != nil {
				tt.then(tally)
			}

			got := tally.Settle([]unit.Path{database}, 1, seam.StateDone)

			sameResults := slices.EqualFunc(got.Results, tt.wantResults, func(a, b seam.Result) bool { return reflect.DeepEqual(a, b) })
			if !sameResults || !slices.Equal(got.Unchanged, tt.wantUnchanged) || got.Totals != tt.wantTotals {
				t.Errorf("Settle() = %+v, unchanged %v, totals %+v; want %+v, unchanged %v, totals %+v",
					got.Results, got.Unchanged, got.Totals, tt.wantResults, tt.wantUnchanged, tt.wantTotals)
			}
		})
	}
}
