package engine_test

import (
	"os"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
	"github.com/leeovery/terrace/internal/unit"
)

// 4.S6, 4.3.5, 4.5.4, 4.5.5, 4.5.7: data/etl, planned against data/stream's
// mock outputs, waits for round 2; round 1 applies data/stream, which its
// summary says it applies, alone; data/etl is planned again in round 2's
// own folder, and the run asks again with a summary of round 2 alone.
func TestAUnitPlannedAgainstMocksWaitsForTheNextRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream)})
		w.tg.QueuePlan(terragrunttest.Run{
			Events:  []terragrunt.Event{mockRead(etl, stream)},
			Plans:   plans{stream: planJSON(t, []resourceChange{add("aws_kinesis_stream.events")}, "stream_arn"), etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})},
			Results: succeeded(stream, etl),
		})
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(stream)})
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})}, Results: succeeded(etl)})
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(etl)})
		done := w.start()
		settle(time.Second)
		first := w.state().Summary
		w.approve()
		settle(time.Second)
		second := w.state()
		w.approve()
		close := w.finish(done)

		waits := seam.Wait{Reason: seam.WaitReasonMockOutputs, From: []unit.Path{stream}}
		if first.Rounds != 2 || !hasFlag(first.Flags, seam.Flag{Level: seam.FlagLevelNote, Kind: seam.FlagKindNextRound, Unit: etl, Wait: &waits}) {
			t.Errorf("round 1's summary is of %d rounds, flags %+v, want 2, data/etl waiting on data/stream's mocks", first.Rounds, first.Flags)
		}
		if !slices.Equal(first.Applies, []unit.Path{stream}) || !slices.Equal(second.Summary.Applies, []unit.Path{etl}) {
			t.Errorf("the rounds' summaries apply %v, then %v, want data/stream, then data/etl", first.Applies, second.Summary.Applies)
		}
		applied, planned := w.tg.Applied(), w.tg.Planned()
		if len(applied) != 2 || !slices.Equal(unitsOf(applied[0].Units), []unit.Path{stream}) || !slices.Equal(unitsOf(applied[1].Units), []unit.Path{etl}) {
			t.Fatalf("applied %v, want data/stream, then data/etl", applied)
		}
		if len(planned) != 2 || !slices.Equal(unitsOf(planned[1].Units), []unit.Path{etl}) || planned[1].Dir == planned[0].Dir {
			t.Errorf("planned %d times, the second %v in %s, want data/etl alone again, in a folder of its own", len(planned), unitsOf(planned[1].Units), planned[1].Dir)
		}
		if s := second.Summary; s.Round != 2 || len(s.Units) != 1 || s.Units[0].Unit != etl || second.Question != (seam.Question{Round: 2, Seq: 2}) {
			t.Errorf("round 2 asks %+v with a summary of %v, want its own question with data/etl alone", second.Question, s.Units)
		}
		finishes := events[seam.RoundFinished](w)
		if len(finishes) != 2 || !reflect.DeepEqual(finishes[0].Waiting, []seam.UnitWait{{Unit: etl, Wait: waits}}) {
			t.Errorf("the rounds finished as %+v, want round 1 sending data/etl on", finishes)
		}
		if close.End != seam.StateDone || close.Round != 2 || close.Rounds != 2 {
			t.Errorf("the close = %s in round %d of %d, want done in round 2 of 2", close.End, close.Round, close.Rounds)
		}
	})
}

// 4.S7, 4.3.6, 4.3.7: api/service depends on api/database, whose plan
// changes its endpoint output, so api/service waits for the next round,
// whichever outputs it reads.
func TestADependentOfAnOutputChangeWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(service, database)})
		w.tg.QueuePlan(terragrunttest.Run{
			Plans:   plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")}, "endpoint"), service: planJSON(t, []resourceChange{modify("aws_ecs_service.api")})},
			Results: succeeded(database, service),
		})
		done := w.start()
		settle(time.Second)

		planned := events[seam.UnitPlanned](w)
		want := &seam.Wait{Reason: seam.WaitReasonOutputChange, From: []unit.Path{database}}
		if len(planned) != 2 || planned[0].Wait != nil || !reflect.DeepEqual(planned[1].Wait, want) {
			t.Errorf("the plans wait as %+v, want api/service alone, on api/database's output change", planned)
		}
		cancelRun(t, w)
		w.finish(done)
	})
}

// 4.3.8: a unit whose dependency waits waits too, and the rounds count
// the layers of the units that wait (4.5.7).
func TestADependentOfAWaitingUnitWaitsAndTheRoundsCountItsLayers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream), tgUnit(cache, etl)})
		w.tg.QueuePlan(terragrunttest.Run{
			Events:  []terragrunt.Event{mockRead(etl, stream)},
			Plans:   plans{stream: planJSON(t, []resourceChange{add("aws_kinesis_stream.events")}), etl: unchangedPlan(t), cache: unchangedPlan(t)},
			Results: succeeded(stream, etl, cache),
		})
		done := w.start()
		settle(time.Second)

		st := w.state()
		want := &seam.Wait{Reason: seam.WaitReasonDependency, From: []unit.Path{etl}}
		if got := events[seam.UnitPlanned](w)[2].Wait; !reflect.DeepEqual(got, want) {
			t.Errorf("api/cache waits as %+v, want on data/etl, which waits", got)
		}
		if st.Summary.Rounds != 3 {
			t.Errorf("the summary is of %d rounds, want 3: two layers wait", st.Summary.Rounds)
		}
		cancelRun(t, w)
		if close := w.finish(done); close.Unchanged != nil {
			t.Errorf("the close's unchanged = %v, want none: the units with no changes wait", close.Unchanged)
		}
	})
}

// 4.S10, 4.5.2, 4.5.3: OpenTofu refuses api/cache's saved plan as stale, so
// it's planned again in the next round and asked again, as is api/service,
// which Terragrunt stopped for it; neither failed.
func TestAStalePlanIsPlannedAgainInTheNextRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(cache), tgUnit(service, cache)})
		both := plans{cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")}), service: planJSON(t, []resourceChange{modify("aws_ecs_service.api")})}
		w.tg.QueuePlan(terragrunttest.Run{Plans: both, Results: succeeded(cache, service)})
		w.tg.QueueApply(terragrunttest.Run{
			Events: []terragrunt.Event{tofuErr(cache, "apply", "Error: Saved plan is stale")},
			Results: []terragrunt.Result{
				{Unit: cache, Status: terragrunt.StatusFailed},
				{Unit: service, Status: terragrunt.StatusEarlyExit, Reason: terragrunt.ReasonAncestorError, Ancestor: cache},
			},
		})
		w.tg.QueuePlan(terragrunttest.Run{Plans: both, Results: succeeded(cache, service)})
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(cache, service)})
		done := w.start()
		settle(time.Second)
		w.approve()
		settle(time.Second)
		asked := w.state().Question
		w.approve()
		close := w.finish(done)

		want := []seam.UnitWait{
			{Unit: cache, Reason: seam.WaitReasonStale},
			{Unit: service, Reason: seam.WaitReasonDependency, From: []unit.Path{cache}},
		}
		if got := events[seam.RoundFinished](w)[0].Waiting; !reflect.DeepEqual(got, want) {
			t.Errorf("round 1 sent on %+v, want %+v", got, want)
		}
		if len(events[seam.UnitFailed](w)) != 0 || len(events[seam.UnitSkipped](w)) != 0 {
			t.Error("a stale plan read as a failure, want it planned again")
		}
		if asked.Round != 2 || len(w.tg.Planned()) != 2 || close.End != seam.StateDone {
			t.Errorf("round 2 asked %+v after %d plans, closing %s, want it asked again and done", asked, len(w.tg.Planned()), close.End)
		}
	})
}

// 4.5.7: a unit OpenTofu refused as stale, in a round that fails, reads not
// reached in the next round, which the run's rounds count, with no plan's
// count, as that round never planned it.
func TestAStaleUnitInAFailedRoundReadsARoundTheRunCounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache)})
		w.tg.QueuePlan(terragrunttest.Run{
			Plans:   plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")}), cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")})},
			Results: succeeded(database, cache),
		})
		w.tg.QueueApply(terragrunttest.Run{
			Events:  []terragrunt.Event{tofuErr(cache, "apply", "Error: Saved plan is stale")},
			Results: []terragrunt.Result{{Unit: database, Status: terragrunt.StatusFailed}, {Unit: cache, Status: terragrunt.StatusFailed}},
		})
		done := w.start()
		settle(time.Second)
		w.approve()

		close := w.finish(done)

		want := seam.Result{Unit: cache, Outcome: seam.OutcomeNotReached, Round: 2, Unreached: seam.StateFailed}
		if r := resultFor(t, close, cache); !reflect.DeepEqual(r, want) || close.Round != 1 || close.Rounds != 2 {
			t.Errorf("the close of round %d of %d holds api/cache %+v, want round 1 of 2 holding %+v", close.Round, close.Rounds, r, want)
		}
	})
}

// A round that would plan again with nothing applied since ends the run:
// data/etl read data/stream's mocks, and data/stream has nothing to apply,
// so no round can clear them. data/etl reads not reached in the round it
// waited for, with no plan's count: its plan against mocks is none to
// give.
func TestARoundWithNothingAppliedEndsTheRunRatherThanLooping(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream)})
		w.tg.QueuePlan(terragrunttest.Run{
			Events:  []terragrunt.Event{mockRead(etl, stream)},
			Plans:   plans{stream: unchangedPlan(t), etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})},
			Results: succeeded(stream, etl),
		})
		close := w.finish(w.start())

		if close.End != seam.StateFailed || len(w.tg.Planned()) != 1 || len(w.tg.Applied()) != 0 {
			t.Errorf("the close = %s after %d plans and %d applies, want failed after one plan", close.End, len(w.tg.Planned()), len(w.tg.Applied()))
		}
		want := seam.Result{Unit: etl, Outcome: seam.OutcomeNotReached, Round: 2, Unreached: seam.StateFailed}
		if r := resultFor(t, close, etl); !reflect.DeepEqual(r, want) {
			t.Errorf("data/etl's result = %+v, want %+v", r, want)
		}
		if len(events[seam.ApprovalWaiting](w)) != 0 {
			t.Error("the run asked to apply nothing, want no question")
		}
	})
}

// A round whose apply applied nothing ends the run rather than planning its
// waiting units again: data/stream's exclude block leaves it out of the
// apply, so data/etl would meet the same mocks.
func TestARoundWhoseApplyAppliedNothingEndsTheRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream)})
		w.tg.Exclude("apply", stream)
		w.tg.QueuePlan(terragrunttest.Run{
			Events:  []terragrunt.Event{mockRead(etl, stream)},
			Plans:   plans{stream: planJSON(t, []resourceChange{add("aws_kinesis_stream.events")}), etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})},
			Results: succeeded(stream, etl),
		})
		w.tg.QueueApply(terragrunttest.Run{})
		done := w.start()
		settle(time.Second)
		w.approve()
		close := w.finish(done)

		if close.End != seam.StateFailed || len(w.tg.Planned()) != 1 {
			t.Errorf("the close = %s after %d plans, want failed after one", close.End, len(w.tg.Planned()))
		}
		if r := resultFor(t, close, etl); r.Outcome != seam.OutcomeNotReached || r.Unreached != seam.StateFailed {
			t.Errorf("data/etl's result = %+v, want not reached, as the run failed", r)
		}
	})
}

// A unit planned against mock outputs from outside the run, of a unit it
// doesn't take or a folder outside the root, never applies and never
// waits: it's reported with what it needs, and the rest applies.
func TestAUnitMockedFromOutsideTheRunNeverAppliesNorWaits(t *testing.T) {
	tests := []struct {
		name  string
		read  terragrunt.Event
		mocks seam.Mocks
	}{
		{"a unit the run doesn't take", mockRead(etl, outside), seam.Mocks{Units: []unit.Path{outside}}},
		{
			"a folder outside the root",
			terragrunt.Event{Kind: terragrunt.EventMockOutputs, Unit: etl, MockOutside: "/home/acme/shared/vpc"},
			seam.Mocks{Folders: []string{"/home/acme/shared/vpc"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(etl, outside), tgUnit(cache)})
				w.tg.QueuePlan(terragrunttest.Run{
					Events:  []terragrunt.Event{tt.read},
					Plans:   plans{etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")}), cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")})},
					Results: succeeded(etl, cache),
				})
				w.tg.QueueApply(terragrunttest.Run{Results: succeeded(cache)})
				done := w.start()
				settle(time.Second)
				flags := w.state().Summary.Flags
				w.approve()
				close := w.finish(done)

				if !hasFlag(flags, seam.Flag{Level: seam.FlagLevelNote, Kind: seam.FlagKindMocked, Unit: etl, Mocks: &tt.mocks}) {
					t.Errorf("the summary's flags = %+v, want data/etl flagged mocked by %+v", flags, tt.mocks)
				}
				if applied := w.tg.Applied(); len(applied) != 1 || !slices.Equal(unitsOf(applied[0].Units), []unit.Path{cache}) {
					t.Errorf("applied %v, want api/cache alone", applied)
				}
				if r := resultFor(t, close, etl); r.Outcome != seam.OutcomeNotReached || !reflect.DeepEqual(r.Mocks, &tt.mocks) {
					t.Errorf("data/etl's result = %+v, want not reached for its mocks", r)
				}
				if close.End != seam.StateDone || len(w.tg.Planned()) != 1 || events[seam.RoundFinished](w)[0].Waiting != nil {
					t.Errorf("the close = %s after %d plans, want done after one, with nothing waiting", close.End, len(w.tg.Planned()))
				}
			})
		})
	}
}

// A unit planned against mock outputs of a unit of the run that Terragrunt
// left out, by its exclude block or its errors block, is mocked, as no
// round can make them real, and never waits for it: the run closes done
// after one plan, the rest applied.
func TestAUnitReadingMocksOfAUnitLeftOutIsMocked(t *testing.T) {
	for _, status := range []terragrunt.Status{terragrunt.StatusExcluded, terragrunt.StatusErrorIgnored} {
		t.Run(string(status), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream), tgUnit(cache)})
				w.tg.QueuePlan(terragrunttest.Run{
					Events:  []terragrunt.Event{mockRead(etl, stream)},
					Plans:   plans{etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")}), cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")})},
					Results: []terragrunt.Result{{Unit: stream, Status: status}, {Unit: etl, Status: terragrunt.StatusSucceeded}, {Unit: cache, Status: terragrunt.StatusSucceeded}},
				})
				w.tg.QueueApply(terragrunttest.Run{Results: succeeded(cache)})
				done := w.start()
				settle(time.Second)
				w.approve()

				close := w.finish(done)

				mocks := seam.Mocks{Units: []unit.Path{stream}}
				if r := resultFor(t, close, etl); r.Outcome != seam.OutcomeNotReached || !reflect.DeepEqual(r.Mocks, &mocks) {
					t.Errorf("data/etl's result = %+v, want not reached for its mocks %+v", r, mocks)
				}
				if close.End != seam.StateDone || len(w.tg.Planned()) != 1 || events[seam.RoundFinished](w)[0].Waiting != nil {
					t.Errorf("the close = %s after %d plans, want done after one, with nothing waiting", close.End, len(w.tg.Planned()))
				}
				eachUnitOnce(t, close, stream, etl, cache)
			})
		})
	}
}

// A unit planned in round 2 against mock outputs of a unit Terragrunt left
// out of round 1 is mocked, as no round can make them real, rather than
// waiting for a round 3 that would plan it again: the run closes done.
// Terragrunt leaves a unit out of the run by its exclude block, from the
// round's plan or its apply, or by its errors block, ignoring its apply's
// error, which leaves the unit's own result unknown.
func TestAUnitReadingMocksOfAUnitLeftOutOfAnEarlierRoundIsMocked(t *testing.T) {
	tests := []struct {
		name string
		// leaveOut leaves data/stream out of w's round 1, its plan or its
		// apply, which applies api/cache.
		leaveOut func(*testing.T, *world)
		// stream is data/stream's outcome, "" where it's left out alone.
		stream seam.Outcome
	}{
		{"by its exclude block, from the plan", func(t *testing.T, w *world) {
			t.Helper()
			w.tg.Exclude("plan", stream)
			w.tg.QueuePlan(terragrunttest.Run{
				Plans:   plans{cache: planJSON(t, []resourceChange{add("aws_elasticache_cluster.main")}, "endpoint"), etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})},
				Results: succeeded(cache, etl),
			})
			w.tg.QueueApply(terragrunttest.Run{Results: succeeded(cache)})
		}, ""},
		{"by its exclude block, from the apply", func(t *testing.T, w *world) {
			t.Helper()
			w.tg.Exclude("apply", stream)
			w.tg.QueuePlan(streamCacheAndETL(t))
			w.tg.QueueApply(terragrunttest.Run{Results: succeeded(cache)})
		}, ""},
		{"by its errors block, ignoring its apply's error", func(t *testing.T, w *world) {
			t.Helper()
			w.tg.QueuePlan(streamCacheAndETL(t))
			w.tg.QueueApply(terragrunttest.Run{Results: []terragrunt.Result{{Unit: stream, Status: terragrunt.StatusErrorIgnored}, {Unit: cache, Status: terragrunt.StatusSucceeded}}})
		}, seam.OutcomeUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(stream), tgUnit(cache), tgUnit(etl, stream, cache)})
				tt.leaveOut(t, w)
				w.tg.QueuePlan(terragrunttest.Run{
					Events:  []terragrunt.Event{mockRead(etl, stream)},
					Plans:   plans{etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})},
					Results: succeeded(etl),
				})
				done := w.start()
				settle(time.Second)
				w.approve()

				close := w.finish(done)

				mocks := seam.Mocks{Units: []unit.Path{stream}}
				if r := resultFor(t, close, etl); r.Outcome != seam.OutcomeNotReached || r.Round != 2 || !reflect.DeepEqual(r.Mocks, &mocks) {
					t.Errorf("data/etl's result = %+v, want not reached in round 2 for its mocks %+v", r, mocks)
				}
				if close.End != seam.StateDone || len(w.tg.Planned()) != 2 {
					t.Errorf("the close = %s after %d plans, want done after two", close.End, len(w.tg.Planned()))
				}
				if tt.stream != "" {
					if r := resultFor(t, close, stream); r.Outcome != tt.stream {
						t.Errorf("data/stream's result = %+v, want %s", r, tt.stream)
					}
				}
				eachUnitOnce(t, close, stream, cache, etl)
			})
		})
	}
}

// streamCacheAndETL is a round 1 plan in which data/stream, api/cache and
// data/etl each add a resource, and api/cache changes an output, which
// data/etl, depending on it, waits for.
func streamCacheAndETL(t *testing.T) terragrunttest.Run {
	t.Helper()
	return terragrunttest.Run{
		Plans: plans{
			stream: planJSON(t, []resourceChange{add("aws_kinesis_stream.events")}),
			cache:  planJSON(t, []resourceChange{add("aws_elasticache_cluster.main")}, "endpoint"),
			etl:    planJSON(t, []resourceChange{add("aws_glue_job.etl")}),
		},
		Results: succeeded(stream, cache, etl),
	}
}

// A unit planned against mock outputs of a unit of the run that's mocked
// itself is mocked too, naming that unit, and never waits for it: the run
// closes done after one plan, neither applied, nor waiting, nor failed,
// each counting the change its plan holds.
func TestAUnitReadingAMockedUnitsMocksIsMockedToo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(etl, stream), tgUnit(stream, outside)})
		w.tg.QueuePlan(terragrunttest.Run{
			Events:  []terragrunt.Event{mockRead(etl, stream), mockRead(stream, outside)},
			Plans:   plans{stream: planJSON(t, []resourceChange{add("aws_kinesis_stream.events")}), etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})},
			Results: succeeded(etl, stream),
		})

		close := w.finish(w.start())

		want := map[unit.Path]seam.Mocks{etl: {Units: []unit.Path{stream}}, stream: {Units: []unit.Path{outside}}}
		for u, mocks := range want {
			if r := resultFor(t, close, u); r.Outcome != seam.OutcomeNotReached || r.Unreached != "" || r.Planned != 1 || !reflect.DeepEqual(r.Mocks, &mocks) {
				t.Errorf("%s's result = %+v, want not reached for its mocks %+v, its plan's change counted", u, r, mocks)
			}
		}
		if close.End != seam.StateDone || len(w.tg.Planned()) != 1 || len(w.tg.Applied()) != 0 {
			t.Errorf("the close = %s after %d plans and %d applies, want done after one plan, nothing applied", close.End, len(w.tg.Planned()), len(w.tg.Applied()))
		}
	})
}

// 5.1: a round's approval is the level of the units it applies alone: a
// replacement in a unit that waits for the next round raises nothing.
func TestARoundsLevelIsThatOfTheUnitsItApplies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream)})
		w.tg.QueuePlan(terragrunttest.Run{
			Events:  []terragrunt.Event{mockRead(etl, stream)},
			Plans:   plans{stream: planJSON(t, []resourceChange{add("aws_kinesis_stream.events")}), etl: planJSON(t, []resourceChange{replace("aws_glue_job.etl")})},
			Results: succeeded(stream, etl),
		})
		done := w.start()
		settle(time.Second)

		if st := w.state(); st.State != seam.StateWaiting || st.Needs != seam.NeedClick {
			t.Errorf("the round is %s needing %s, want it waiting for the click alone", st.State, st.Needs)
		}
		cancelRun(t, w)
		w.finish(done)
	})
}

// A round deletes the saved plans of its units that don't apply in it as
// soon as it knows them, unchanged, waiting or mocked, and keeps those it
// applies.
func TestARoundKeepsTheSavedPlansOfTheUnitsItAppliesAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream), tgUnit(cache), tgUnit(vpc, outside)})
		w.tg.QueuePlan(terragrunttest.Run{
			Events: []terragrunt.Event{mockRead(etl, stream), mockRead(vpc, outside)},
			Plans: plans{
				stream: planJSON(t, []resourceChange{add("aws_kinesis_stream.events")}), etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")}),
				cache: unchangedPlan(t), vpc: planJSON(t, []resourceChange{modify("aws_vpc.main")}),
			},
			Results: succeeded(stream, etl, cache, vpc),
		})
		done := w.start()
		settle(time.Second)

		dir := terragrunt.PlanDir(w.tg.Planned()[0].Dir)
		for u, kept := range map[unit.Path]bool{stream: true, etl: false, cache: false, vpc: false} {
			if _, err := os.Stat(terragrunt.SavedPlanOf(dir, u).File); (err == nil) != kept {
				t.Errorf("%s's saved plan at the question: %v, want kept: %t", u, err, kept)
			}
		}
		cancelRun(t, w)
		w.finish(done)
	})
}

// hasFlag reports whether flags hold want.
func hasFlag(flags []seam.Flag, want seam.Flag) bool {
	return slices.ContainsFunc(flags, func(f seam.Flag) bool { return reflect.DeepEqual(f, want) })
}

// cancelRun cancels the world's run, from the person's terminal.
func cancelRun(t *testing.T, w *world) {
	t.Helper()
	if _, err := w.run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
}
