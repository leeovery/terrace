package engine_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
	"github.com/leeovery/terrace/internal/unit"
)

// A unit's apply settles as OpenTofu says it's done, while Terragrunt runs
// on: the record holds it before the round finishes, and the round's
// progress counts it done, the unit still applying running, and the one not
// yet started queued. Terragrunt's report, agreeing, writes it no second
// time.
func TestAnAppliedUnitSettlesWhileTheRoundRunsOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache), tgUnit(vpc)}, allowed)
		hold := make(chan struct{})
		w.tg.QueueApply(terragrunttest.Run{
			Events: []terragrunt.Event{
				tofuSaid(database, "apply", "aws_db_instance.main: Modifications complete after 40s [id=acme-prod]"),
				tofuSaid(database, "apply", "Apply complete! Resources: 0 added, 1 changed, 0 destroyed."),
				tofuSaid(cache, "apply", "aws_elasticache_cluster.main: Modifying... [id=acme-prod]"),
			},
			Hold:    hold,
			Results: succeeded(database, cache, vpc),
		})
		done := w.start()
		settle(time.Second)

		applied := events[seam.UnitApplied](w)
		want := []seam.Change{{Kind: seam.ChangeKindChange, Address: "aws_db_instance.main"}}
		if len(applied) != 1 || applied[0].Unit != database || !reflect.DeepEqual(applied[0].Changes, want) {
			t.Fatalf("the units applied while Terragrunt runs = %+v, want api/database's one change", applied)
		}
		if n := len(events[seam.RoundFinished](w)); n != 0 {
			t.Fatalf("the round finished %d times while Terragrunt runs, want none", n)
		}
		progress := events[seam.Progress](w)
		if last := progress[len(progress)-1]; last.Done != 1 || last.Running != 1 || last.Queued != 1 || last.Total != 3 || last.NoChanges != 0 {
			t.Errorf("the progress while Terragrunt runs = %+v, want 1 of 3 done, 1 running, 1 queued", last)
		}

		close(hold)
		w.finish(done)

		var told int
		for _, a := range events[seam.UnitApplied](w) {
			if a.Unit == database {
				told++
			}
		}
		if told != 1 {
			t.Errorf("api/database's apply written %d times, want once", told)
		}
	})
}

// 4.3.5 to 4.3.8: a unit's plan of no changes settles as OpenTofu says so,
// where nothing can yet make it wait for the next round: it read no mock
// outputs, and each unit it depends on among the round's has settled with
// no changes. A destroy's units never wait. A plan saved holds changes its
// JSON says, which Terragrunt writes after OpenTofu's last line, so its unit
// settles at the round's end, as does one that may wait. Either way it's
// written once.
func TestAPlanOfNoChangesSettlesAsItFinishesWhereItCantWait(t *testing.T) {
	const later = "aws_kinesis_stream.main: Refreshing state... [id=acme-prod]"
	tests := []struct {
		name     string
		verb     config.Verb
		said     []terragrunt.Event
		changed  []unit.Path
		subject  unit.Path
		wantLive bool
	}{
		{"of a unit depending on none", config.VerbApply, []terragrunt.Event{noChanges(vpc)}, nil, vpc, true},
		{"whose dependency settled with no changes", config.VerbApply, []terragrunt.Event{noChanges(vpc), noChanges(database)}, nil, database, true},
		{"whose dependency's plan holds changes", config.VerbApply, []terragrunt.Event{planSaved(vpc), noChanges(database)}, []unit.Path{vpc}, database, false},
		{"that read mock outputs", config.VerbApply, []terragrunt.Event{mockRead(database, vpc), noChanges(vpc), noChanges(database)}, nil, database, false},
		{"of a destroy, whose dependency's plan holds changes", config.VerbDestroy, []terragrunt.Event{noChanges(database), planSaved(vpc)}, []unit.Path{vpc}, database, true},
		{"saved, holding changes", config.VerbApply, []terragrunt.Event{planSaved(vpc)}, []unit.Path{vpc}, vpc, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, tt.verb, []terragrunt.Unit{tgUnit(vpc), tgUnit(database, vpc), tgUnit(stream)})
				saved := plans{vpc: unchangedPlan(t), database: unchangedPlan(t), stream: unchangedPlan(t)}
				for _, u := range tt.changed {
					saved[u] = planJSON(t, []resourceChange{destroy("terraform_data.main")})
				}
				w.tg.QueuePlan(terragrunttest.Run{
					Events:  append(tt.said, tofuSaid(stream, "plan", later)),
					Plans:   saved,
					Results: succeeded(vpc, database, stream),
				})
				done := w.start()
				settle(time.Second)
				live, told := settledBefore(w, tt.subject, later)
				endRun(t, w, done)

				if live != tt.wantLive {
					t.Errorf("%s settled before the round's later line: %t, want %t", tt.subject, live, tt.wantLive)
				}
				if told != 1 {
					t.Errorf("%s's plan written %d times, want once", tt.subject, told)
				}
			})
		})
	}
}

// Terragrunt's report has the last word on an apply OpenTofu said was done.
// One it failed, as for an after hook, is written failed after it, and one
// it excluded written left out, held once. One whose error the errors block
// ignored keeps what OpenTofu said, which the estate's config lets stand,
// as does one it has no word of its own of: unknown, not run, where its
// report has no row of it, or cancelled, where a signal ended Terragrunt,
// the run failing for its error alone.
func TestTheReportHasTheLastWordOnAnApplySettledAsItFinished(t *testing.T) {
	hookFailed := terragrunt.Event{Kind: terragrunt.EventLog, Unit: database, Level: terragrunt.LevelError, Text: `Error running hook "notify": exit status 1`}
	signalled := &runner.ExitError{Code: -1, Err: errors.New("signal: interrupt")}
	tests := []struct {
		name   string
		report []terragrunt.Result
		err    error
		// wantErr is the error Run gives, Terragrunt's own.
		wantErr     error
		wantWritten []seam.Type
		// wantOutcome is the close's outcome of api/database: none where
		// it's left out.
		wantOutcome seam.Outcome
		wantEnd     seam.State
	}{
		{"failed", []terragrunt.Result{{Unit: database, Status: terragrunt.StatusFailed}}, errExit, nil,
			[]seam.Type{seam.TypeUnitApplied, seam.TypeUnitFailed}, seam.OutcomeFailed, seam.StateFailed},
		{"excluded", []terragrunt.Result{{Unit: database, Status: terragrunt.StatusExcluded}}, nil, nil,
			[]seam.Type{seam.TypeUnitApplied, seam.TypeUnitExcluded}, "", seam.StateDone},
		{"its error ignored", []terragrunt.Result{{Unit: database, Status: terragrunt.StatusErrorIgnored, Reason: terragrunt.ReasonErrorIgnored}}, nil, nil,
			[]seam.Type{seam.TypeUnitApplied}, seam.OutcomeApplied, seam.StateDone},
		{"unknown", []terragrunt.Result{{Unit: database, Status: terragrunt.StatusUnknown}}, nil, nil,
			[]seam.Type{seam.TypeUnitApplied}, seam.OutcomeApplied, seam.StateDone},
		{"not run, with no row", nil, nil, terragrunt.ErrUnreported,
			[]seam.Type{seam.TypeUnitApplied}, seam.OutcomeApplied, seam.StateFailed},
		{"cancelled, by a signal", []terragrunt.Result{{Unit: database, Status: terragrunt.StatusCancelled}}, signalled, signalled,
			[]seam.Type{seam.TypeUnitApplied}, seam.OutcomeApplied, seam.StateFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, allowed)
				w.tg.QueueApply(terragrunttest.Run{
					Events: []terragrunt.Event{
						tofuSaid(database, "apply", "aws_db_instance.main: Modifications complete after 40s [id=acme-prod]"),
						tofuSaid(database, "apply", "Apply complete! Resources: 0 added, 1 changed, 0 destroyed."),
						hookFailed,
					},
					Results: tt.report,
					Err:     tt.err,
				})

				closed := w.finishGiving(w.start(), tt.wantErr)

				if got := unitTypes(w, database); !slices.Equal(got, tt.wantWritten) {
					t.Errorf("api/database's events = %v, want %v", got, tt.wantWritten)
				}
				held := len(closed.Results) + len(closed.Excluded) + len(closed.Unchanged)
				if outcome := outcomeOf(closed, database); outcome != tt.wantOutcome || held != 1 || closed.End != tt.wantEnd {
					t.Errorf("the close, %s, holds %+v, left out %+v; want api/database once, %q, closing %s",
						closed.End, closed.Results, closed.Excluded, tt.wantOutcome, tt.wantEnd)
				}
				if r := closed.Results; tt.wantOutcome != "" && (len(r) != 1 || r[0].Applied != 1) {
					t.Errorf("the close holds %+v, want api/database's change applied", r)
				}
			})
		})
	}
}

// outcomeOf is u's outcome in the close: none where it holds no result.
func outcomeOf(closed seam.RunFinished, u unit.Path) seam.Outcome {
	for _, r := range closed.Results {
		if r.Unit == u {
			return r.Outcome
		}
	}
	return ""
}

// 4.1.6: a round ends counting each of its units by its last word: each
// with a word of the round done, a stale one sent on included, and one the
// report has no word of, nor settled as it finished, still queued, in a
// plan or an apply alike.
func TestARoundEndsCountingEachUnitByItsLastWord(t *testing.T) {
	appliedThenFailed := []terragrunt.Event{
		tofuSaid(database, "apply", "aws_db_instance.main: Modifications complete after 40s [id=acme-prod]"),
		tofuSaid(database, "apply", "Apply complete! Resources: 0 added, 1 changed, 0 destroyed."),
		tofuSaid(cache, "apply", "aws_elasticache_cluster.main: Modifications complete after 4s [id=acme-prod]"),
		tofuSaid(cache, "apply", "Apply complete! Resources: 0 added, 1 changed, 0 destroyed."),
		tofuErr(stream, "apply", "Error: Saved plan is stale"),
	}
	mixed := []terragrunt.Result{
		{Unit: database, Status: terragrunt.StatusFailed},
		{Unit: cache, Status: terragrunt.StatusUnknown},
		{Unit: stream, Status: terragrunt.StatusFailed},
	}
	tests := []struct {
		name    string
		units   []unit.Path
		wantErr error
		want    seam.Progress
	}{
		{"an apply's every word", []unit.Path{database, cache, stream}, nil, seam.Progress{Phase: seam.PhaseApply, Round: 1, Done: 3, Total: 3}},
		{"an apply with a unit its report has no row of", []unit.Path{database, cache, stream, vpc}, terragrunt.ErrUnreported,
			seam.Progress{Phase: seam.PhaseApply, Round: 1, Done: 3, Total: 4, Queued: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				units := make([]terragrunt.Unit, len(tt.units))
				saved := plans{}
				for i, u := range tt.units {
					units[i], saved[u] = tgUnit(u), planJSON(t, []resourceChange{modify("terraform_data.main")})
				}
				w := newWorld(t, config.VerbApply, units)
				w.tg.QueuePlan(terragrunttest.Run{Plans: saved, Results: succeeded(tt.units...)})
				w.tg.QueueApply(terragrunttest.Run{Events: appliedThenFailed, Results: mixed, Err: errExit})
				done := w.start()
				settle(time.Second)
				w.approve()

				w.finishGiving(done, tt.wantErr)

				if progress := events[seam.Progress](w); progress[len(progress)-1] != tt.want {
					t.Errorf("the progress the round ends with = %+v, want %+v", progress[len(progress)-1], tt.want)
				}
			})
		})
	}
	t.Run("a plan with a unit its report can't say how it ended", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache)})
			w.tg.QueuePlan(terragrunttest.Run{
				Events:  []terragrunt.Event{noChanges(database)},
				Plans:   plans{database: unchangedPlan(t)},
				Results: []terragrunt.Result{{Unit: database, Status: terragrunt.StatusSucceeded}, {Unit: cache, Status: terragrunt.StatusUnknown}},
			})

			w.finish(w.start())

			want := seam.Progress{Phase: seam.PhasePlan, Round: 1, Done: 1, Total: 2, Queued: 1, NoChanges: 1}
			if progress := events[seam.Progress](w); progress[len(progress)-1] != want {
				t.Errorf("the progress the round ends with = %+v, want %+v", progress[len(progress)-1], want)
			}
		})
	})
}

// Where Terragrunt's report agrees with an apply OpenTofu said was done,
// nothing is written again, and the close holds the report's word, its
// time Terragrunt's.
func TestAnAgreeingReportGivesTheCloseItsTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, allowed)
		began := time.Now()
		w.tg.QueueApply(terragrunttest.Run{
			Events: []terragrunt.Event{
				tofuSaid(database, "apply", "aws_db_instance.main: Modifications complete after 40s [id=acme-prod]"),
				tofuSaid(database, "apply", "Apply complete! Resources: 0 added, 1 changed, 0 destroyed."),
			},
			Results: []terragrunt.Result{
				{Unit: database, Status: terragrunt.StatusSucceeded, Started: began, Ended: began.Add(40 * time.Second)},
			},
		})

		closed := w.finish(w.start())

		if got := unitTypes(w, database); !slices.Equal(got, []seam.Type{seam.TypeUnitApplied}) {
			t.Errorf("api/database's events = %v, want its apply once", got)
		}
		if len(closed.Results) != 1 || closed.Results[0].Duration != 40*time.Second {
			t.Errorf("the close holds %+v, want api/database's apply of Terragrunt's 40s", closed.Results)
		}
	})
}

// 3.4.26, 4.5.3: a stale plan outranks an apply that settled as it
// finished: the unit is sent on to the next round, and in a round that
// fails reads not reached there, held once.
func TestAStalePlanOutranksAnApplySettledAsItFinished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache)})
		w.tg.QueuePlan(terragrunttest.Run{
			Plans:   plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")}), cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")})},
			Results: succeeded(database, cache),
		})
		w.tg.QueueApply(terragrunttest.Run{
			Events: []terragrunt.Event{
				tofuSaid(cache, "apply", "Apply complete! Resources: 0 added, 1 changed, 0 destroyed."),
				tofuErr(cache, "apply", "Error: Saved plan is stale"),
			},
			Results: []terragrunt.Result{{Unit: database, Status: terragrunt.StatusFailed}, {Unit: cache, Status: terragrunt.StatusFailed}},
		})
		done := w.start()
		settle(time.Second)
		w.approve()

		closed := w.finish(done)

		var held []seam.Result
		for _, r := range closed.Results {
			if r.Unit == cache {
				held = append(held, r)
			}
		}
		want := []seam.Result{{Unit: cache, Outcome: seam.OutcomeNotReached, Round: 2, Unreached: seam.StateFailed}}
		if !slices.EqualFunc(held, want, func(a, b seam.Result) bool { return reflect.DeepEqual(a, b) }) || slices.Contains(closed.Unchanged, cache) {
			t.Errorf("the close holds api/cache as %+v, want %+v alone", held, want)
		}
	})
}

// Terragrunt's report has the last word on a plan of no changes OpenTofu
// said so of. One whose error the errors block ignored is written left out
// after it; one it has no word of its own of, not run, cancelled or
// unknown, keeps its plan, unchanged, and fails nothing.
func TestTheReportHasTheLastWordOnAPlanSettledAsItFinished(t *testing.T) {
	tests := []struct {
		name          string
		report        terragrunt.Result
		wantWritten   []seam.Type
		wantExcluded  bool
		wantUnchanged bool
	}{
		{"its error ignored", terragrunt.Result{Unit: cache, Status: terragrunt.StatusErrorIgnored, Reason: terragrunt.ReasonErrorIgnored},
			[]seam.Type{seam.TypeUnitPlanned, seam.TypeUnitExcluded}, true, false},
		{"not run", terragrunt.Result{Unit: cache, Status: terragrunt.StatusNotRun}, []seam.Type{seam.TypeUnitPlanned}, false, true},
		{"cancelled", terragrunt.Result{Unit: cache, Status: terragrunt.StatusCancelled}, []seam.Type{seam.TypeUnitPlanned}, false, true},
		{"unknown", terragrunt.Result{Unit: cache, Status: terragrunt.StatusUnknown}, []seam.Type{seam.TypeUnitPlanned}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache)})
				w.tg.QueuePlan(terragrunttest.Run{
					Events:  []terragrunt.Event{noChanges(cache), noChanges(database)},
					Plans:   plans{database: unchangedPlan(t)},
					Results: []terragrunt.Result{{Unit: database, Status: terragrunt.StatusSucceeded}, tt.report},
				})

				closed := w.finish(w.start())

				if got := unitTypes(w, cache); !slices.Equal(got, tt.wantWritten) {
					t.Errorf("api/cache's events = %v, want %v", got, tt.wantWritten)
				}
				excluded := slices.ContainsFunc(closed.Excluded, func(ex seam.UnitExcluded) bool { return ex.Unit == cache })
				unchanged := slices.Contains(closed.Unchanged, cache)
				if excluded != tt.wantExcluded || unchanged != tt.wantUnchanged {
					t.Errorf("api/cache left out %t, unchanged %t; want %t, %t", excluded, unchanged, tt.wantExcluded, tt.wantUnchanged)
				}
				if notPlanned := w.state().Summary.NotPlanned; len(notPlanned) != 0 || closed.End != seam.StateDone {
					t.Errorf("the summary has no plan of %+v, the run closing %s, want every unit planned, done", notPlanned, closed.End)
				}
			})
		})
	}
}

// noChanges is OpenTofu's line for u that its plan changes nothing.
func noChanges(u unit.Path) terragrunt.Event {
	return tofuSaid(u, "plan", "No changes. Your infrastructure matches the configuration.")
}

// planSaved is OpenTofu's line for u that it saved a plan of changes.
func planSaved(u unit.Path) terragrunt.Event { return tofuSaid(u, "plan", "Saved the plan to:") }

// settledBefore reports whether u's plan or apply was written before the
// line later of the tools' own output, and how many times it was written.
func settledBefore(w *world, u unit.Path, later string) (bool, int) {
	w.t.Helper()
	settled, line, told := -1, -1, 0
	for i, e := range w.entries() {
		switch ev := e.Event.(type) {
		case seam.UnitPlanned:
			if ev.Unit == u {
				settled, told = max(settled, i), told+1
			}
		case seam.UnitApplied:
			if ev.Unit == u {
				settled, told = max(settled, i), told+1
			}
		case seam.UnitOutput:
			if ev.Line == later && line < 0 {
				line = i
			}
		}
	}
	return settled >= 0 && settled < line, told
}

// unitTypes are the types of u's plan, apply, failure, skip and exclusion
// events, in order.
func unitTypes(w *world, u unit.Path) []seam.Type {
	w.t.Helper()
	var out []seam.Type
	for _, e := range w.entries() {
		var of unit.Path
		switch ev := e.Event.(type) {
		case seam.UnitPlanned:
			of = ev.Unit
		case seam.UnitApplied:
			of = ev.Unit
		case seam.UnitFailed:
			of = ev.Unit
		case seam.UnitSkipped:
			of = ev.Unit
		case seam.UnitExcluded:
			of = ev.Unit
		}
		if of == u {
			out = append(out, e.Event.Type())
		}
	}
	return out
}

// endRun cancels the run where it hasn't closed, and waits for it to close.
func endRun(t *testing.T, w *world, done <-chan error) {
	t.Helper()
	if w.state().Finished == nil {
		cancelRun(t, w)
	}
	w.finish(done)
}
