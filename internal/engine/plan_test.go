package engine_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/engine"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
	"github.com/leeovery/terrace/internal/unit"
)

// 4.3.9, 4.7.8: a plan with no changes asks nothing, and closes planned with
// no changes, every unit unchanged and no next step.
func TestAPlanWithNoChangesClosesWithNoQuestionAndNoNext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbPlan, []terragrunt.Unit{tgUnit(database), tgUnit(cache)})
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: unchangedPlan(t), cache: unchangedPlan(t)}, Results: succeeded(database, cache)})

		close := w.finish(w.start())

		if close.End != seam.StateDone || close.Next != nil || !slices.Equal(close.Unchanged, []unit.Path{database, cache}) {
			t.Errorf("the close = %s, next %+v, unchanged %v, want done with no next, both unchanged", close.End, close.Next, close.Unchanged)
		}
		if len(events[seam.ApprovalWaiting](w)) != 0 || w.roundsLeft() {
			t.Errorf("the plan with no changes asked, or kept its plan files")
		}
		if s := w.state().Summary; !s.ExpiresAt.IsZero() {
			t.Errorf("the summary of nothing to apply expires at %v, want never", s.ExpiresAt)
		}
	})
}

// 4.7.1, 4.7.3, 4.7.5, 4.7.8: a plan with changes offers to apply its own
// saved plans, at the apply's level, whoever started it; taken, the offer
// applies exactly those plans, with no second plan.
func TestAPlansOfferTakenAppliesItsOwnPlans(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbPlan, []terragrunt.Unit{tgUnit(database)})
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})}, Results: succeeded(database)})
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})
		done := w.start()
		settle(time.Second)
		if st := w.state(); st.State != seam.StatePlanned || st.Needs != seam.NeedClick {
			t.Fatalf("the plan with changes is %s needing %s, want its offer standing at the apply's click", st.State, st.Needs)
		}

		w.approve()
		close := w.finish(done)

		planned, applied := w.tg.Planned(), w.tg.Applied()
		if len(planned) != 1 || len(applied) != 1 || applied[0].Plans != terragrunt.PlanDir(planned[0].Dir) || applied[0].Verb != config.VerbApply {
			t.Fatalf("planned %d times, applied %+v, want the plan's own files applied", len(planned), applied)
		}
		if applied[0].Profile != applyProfile {
			t.Errorf("the offer applied with profile %q, want the apply's %q", applied[0].Profile, applyProfile)
		}
		want := []seam.Step{{Kind: seam.StepKindShow, Command: "terrace show " + string(w.run.Code())}}
		if close.End != seam.StateDone || !reflect.DeepEqual(close.Next, want) {
			t.Errorf("the close = %s, next %+v, want done, its summary next", close.End, close.Next)
		}
	})
}

// 4.S11, 4.S12, 4.7.3, 4.7.4: a plan's offer asks at the apply's level: in
// a tier that allows apply, nothing beyond taking it, and the plan's own
// files apply with no further question; where a person approves, the
// click, and the sign-in too for a plan that replaces a resource.
func TestAPlansOfferAsksAtTheApplysLevel(t *testing.T) {
	tests := []struct {
		name   string
		level  config.Level
		change resourceChange
		want   seam.Need
	}{
		{"a tier that allows apply", config.LevelAllow, modify("aws_db_instance.main"), seam.NeedNone},
		{"a tier where a person approves", config.LevelHuman, modify("aws_db_instance.main"), seam.NeedClick},
		{"a replacement where a person approves", config.LevelHuman, replace("aws_db_instance.main"), seam.NeedClickAndSignin},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbPlan, []terragrunt.Unit{tgUnit(database)}, signInSetUp, func(ev *seam.RunStarted, spec *engine.Spec) {
					ev.Levels.Apply, spec.Apply.Level = tt.level, tt.level
				})
				w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{tt.change})}, Results: succeeded(database)})
				w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})
				done := w.start()
				settle(time.Second)
				if st := w.state(); st.State != seam.StatePlanned || st.Needs != tt.want {
					t.Fatalf("the offer is %s needing %s, want planned needing %s", st.State, st.Needs, tt.want)
				}

				w.approve()
				if tt.want == seam.NeedClickAndSignin {
					if _, err := w.run.SignIn(t.Context(), "acme-prod-delete"); err != nil {
						t.Fatal(err)
					}
				}
				close := w.finish(done)

				if len(w.tg.Planned()) != 1 || len(w.tg.Applied()) != 1 || len(events[seam.ApprovalWaiting](w)) != 1 || close.End != seam.StateDone {
					t.Errorf("planned %d times, applied %d, asked %d, closing %s, want the offer's plan applied with no second question",
						len(w.tg.Planned()), len(w.tg.Applied()), len(events[seam.ApprovalWaiting](w)), close.End)
				}
			})
		})
	}
}

// 4.S13, 4.7.6: an offer left standing is withdrawn once its plan expires,
// and next is to plan again.
func TestAPlansOfferIsWithdrawnWhenItsPlanExpires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbPlan, []terragrunt.Unit{tgUnit(database)}, withFlags(seam.Flags{WithDeps: true}))
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})}, Results: succeeded(database)})

		close := w.finish(w.start())

		want := []seam.Step{{Kind: seam.StepKindPlan, Command: "terrace plan acme-prod/production --with-deps"}}
		if close.End != seam.StateExpired || !reflect.DeepEqual(close.Next, want) || w.roundsLeft() {
			t.Errorf("the close = %s, next %+v, plan files kept: %t, want expired, the plan again, files gone", close.End, close.Next, w.roundsLeft())
		}
	})
}

// Decision 52: a cancel while Terragrunt plans interrupts it, through the
// plan's context, and the run closes cancelled.
func TestACancelDuringAPlanInterruptsItAndClosesCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
		hold := make(chan struct{})
		w.tg.QueuePlan(terragrunttest.Run{Hold: hold, Results: []terragrunt.Result{{Unit: database, Status: terragrunt.StatusCancelled}}})
		done := w.start()
		settle(time.Second)
		if got := w.state().State; got != seam.StatePlanning {
			t.Fatalf("the run is %s, want planning", got)
		}

		cancelRun(t, w)
		close := w.finish(done)

		if close.End != seam.StateCancelled || len(events[seam.Summary](w)) != 0 {
			t.Errorf("the close = %s after a summary: %t, want cancelled, with no summary", close.End, len(events[seam.Summary](w)) != 0)
		}
	})
}

// A plan that fails beyond what its units report fails the run, asking
// nothing, and is Run's error.
func TestAPlanFailingBeyondItsUnitsFailsTheRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
		w.tg.QueuePlan(terragrunttest.Run{
			Plans:   plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})},
			Results: succeeded(database),
			Err:     errExit,
		})

		err := <-w.start()

		if _, ok := errors.AsType[*terragrunt.Error](err); !ok {
			t.Errorf("Run() error = %v, want Terragrunt's", err)
		}
		if st := w.state(); st.State != seam.StateFailed || len(events[seam.ApprovalWaiting](w)) != 0 {
			t.Errorf("the run is %s, asked: %t, want failed, asking nothing", st.State, len(events[seam.ApprovalWaiting](w)) != 0)
		}
	})
}

// 4.6.1, 7.3.5: a unit whose plan fails shows OpenTofu's diagnostic
// verbatim, flagged as an error in the summary, and the run closes failed,
// asking nothing and applying nothing.
func TestAFailedPlanClosesTheRunFailedWithItsDiagnostic(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(service, database), tgUnit(cache)})
		diag := []string{"╷", "│ Error: Unsupported argument", "╵"}
		var said []terragrunt.Event
		for _, line := range diag {
			said = append(said, tofuErr(database, "plan", line))
		}
		w.tg.QueuePlan(terragrunttest.Run{
			Events: said,
			Plans:  plans{cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")})},
			Results: []terragrunt.Result{
				{Unit: database, Status: terragrunt.StatusFailed},
				{Unit: service, Status: terragrunt.StatusEarlyExit, Reason: terragrunt.ReasonAncestorError, Ancestor: database},
				{Unit: cache, Status: terragrunt.StatusSucceeded},
			},
		})

		close := w.finish(w.start())

		failed := events[seam.UnitFailed](w)
		if len(failed) != 1 || failed[0].Phase != seam.PhasePlan || !slices.Equal(failed[0].Diagnostic, diag) {
			t.Errorf("the failures = %+v, want api/database's plan with its diagnostic verbatim", failed)
		}
		summary := w.state().Summary
		if !hasFlag(summary.Flags, seam.Flag{Level: seam.FlagLevelError, Kind: seam.FlagKindError, Unit: database, Diagnostic: diag}) {
			t.Errorf("the summary's flags = %+v, want api/database's error", summary.Flags)
		}
		if !summary.ExpiresAt.IsZero() {
			t.Errorf("the failed plan's summary expires at %v, want never: api/cache's change never applies", summary.ExpiresAt)
		}
		if r := resultFor(t, close, service); r.Outcome != seam.OutcomeSkipped || r.Needs != database {
			t.Errorf("api/service's result = %+v, want skipped, needing api/database", r)
		}
		if close.End != seam.StateFailed || len(events[seam.ApprovalWaiting](w)) != 0 || len(w.tg.Applied()) != 0 {
			t.Errorf("the close = %s, asked or applied after a failed plan, want failed with neither", close.End)
		}
	})
}

// 4.6.4: a failed plan's summary accounts for every unit of its round,
// each once, in units, unchanged, excluded or not_planned: a unit that
// failed to plan has no plan, its error flag saying why, and one
// Terragrunt skipped needs the unit whose failure stopped it. A plan of an
// apply or a destroy says so as a plan does.
func TestAFailedPlansSummaryAccountsForEveryUnit(t *testing.T) {
	for _, verb := range []config.Verb{config.VerbPlan, config.VerbApply, config.VerbDestroy} {
		t.Run(string(verb), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, verb, []terragrunt.Unit{tgUnit(database), tgUnit(service, database), tgUnit(cache), tgUnit(stream), tgUnit(vpc)})
				w.tg.Exclude("plan", vpc)
				w.tg.QueuePlan(terragrunttest.Run{
					Events: []terragrunt.Event{tofuErr(database, "plan", "│ Error: Unsupported argument")},
					Plans:  plans{cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")}), stream: unchangedPlan(t)},
					Results: []terragrunt.Result{
						{Unit: database, Status: terragrunt.StatusFailed},
						{Unit: service, Status: terragrunt.StatusEarlyExit, Reason: terragrunt.ReasonAncestorError, Ancestor: database},
						{Unit: cache, Status: terragrunt.StatusSucceeded},
						{Unit: stream, Status: terragrunt.StatusSucceeded},
					},
				})

				if close := w.finish(w.start()); close.End != seam.StateFailed {
					t.Fatalf("the run closed %s, want failed", close.End)
				}

				summary := w.state().Summary
				want := []seam.UnitNotPlanned{{Unit: database}, {Unit: service, Needs: database}}
				if !reflect.DeepEqual(summary.NotPlanned, want) {
					t.Errorf("the summary's not_planned = %+v, want %+v", summary.NotPlanned, want)
				}
				var got []unit.Path
				for _, u := range summary.Units {
					got = append(got, u.Unit)
				}
				got = append(got, summary.Unchanged...)
				for _, ex := range summary.Excluded {
					got = append(got, ex.Unit)
				}
				for _, np := range summary.NotPlanned {
					got = append(got, np.Unit)
				}
				if want := []unit.Path{cache, stream, vpc, database, service}; !slices.Equal(got, want) {
					t.Errorf("the summary holds %v, want each of the round's units once: %v", got, want)
				}
			})
		})
	}
}

// 4.5.6, 4.8.4: a plan's offer taken applies as an apply does: where its
// next round plans units that still wait, with nothing applied since, it
// fails rather than closing done, and a cancelled or failed one runs again
// as an apply of what's left.
func TestATakenOfferEndsAsAnApply(t *testing.T) {
	tests := []struct {
		name string
		end  func(*testing.T, *world)
		want seam.State
	}{
		{"its next round still waiting", func(*testing.T, *world) {}, seam.StateFailed},
		{"cancelled mid-apply", cancelRun, seam.StateCancelled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbPlan, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream)})
				w.tg.QueuePlan(terragrunttest.Run{
					Events:  []terragrunt.Event{mockRead(etl, stream)},
					Plans:   plans{stream: planJSON(t, []resourceChange{add("aws_kinesis_stream.events")}), etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})},
					Results: succeeded(stream, etl),
				})
				hold := make(chan struct{})
				w.tg.QueueApply(terragrunttest.Run{Hold: hold, Results: succeeded(stream)})
				w.tg.QueuePlan(terragrunttest.Run{
					Events:  []terragrunt.Event{mockRead(etl, stream)},
					Plans:   plans{etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})},
					Results: succeeded(etl),
				})
				done := w.start()
				settle(time.Second)
				w.approve()
				settle(time.Second)

				tt.end(t, w)
				close(hold)
				finished := w.finish(done)

				again := seam.Step{Kind: seam.StepKindAgain, Command: "terrace apply acme-prod/production"}
				if finished.End != tt.want || !slices.Contains(finished.Next, again) {
					t.Errorf("the close = %s, next %+v, want %s, the apply again", finished.End, finished.Next, tt.want)
				}
			})
		})
	}
}

// 4.2.5, 4.8.4: a plan's offer is taken once its click lands, as the
// record says, though it still waits for the delete sign-in: one that
// never comes leaves an apply, which ends as one, expired or cancelled,
// its close holding each unit, not reached, and running it again as an
// apply.
func TestAnOfferClickedAwaitingTheDeleteSignInIsAnApply(t *testing.T) {
	tests := []struct {
		name string
		end  func(*testing.T, *world)
		want seam.State
		next []seam.StepKind
	}{
		{"expiring", func(*testing.T, *world) { settle(2 * time.Hour) }, seam.StateExpired, []seam.StepKind{seam.StepKindAgain}},
		{"cancelled", cancelRun, seam.StateCancelled, []seam.StepKind{seam.StepKindShow, seam.StepKindAgain}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbPlan, []terragrunt.Unit{tgUnit(database)}, signInSetUp)
				w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{destroy("aws_db_instance.main")})}, Results: succeeded(database)})
				done := w.start()
				settle(time.Second)
				w.approve()
				settle(time.Second)
				if st := w.state(); st.State != seam.StateSigningIn || !st.OfferTaken {
					t.Fatalf("the run is %s, offer taken %t, want signing in, taken", st.State, st.OfferTaken)
				}

				tt.end(t, w)
				finished := w.finish(done)

				var kinds []seam.StepKind
				for _, step := range finished.Next {
					kinds = append(kinds, step.Kind)
				}
				again := seam.Step{Kind: seam.StepKindAgain, Command: "terrace apply acme-prod/production"}
				if finished.End != tt.want || !slices.Equal(kinds, tt.next) || !slices.Contains(finished.Next, again) {
					t.Errorf("the close = %s, next %+v, want %s, next %v, the apply again", finished.End, finished.Next, tt.want, tt.next)
				}
				want := seam.Result{Unit: database, Outcome: seam.OutcomeNotReached, Round: 1, Planned: 1, Unreached: tt.want}
				if r := resultFor(t, finished, database); !reflect.DeepEqual(r, want) {
					t.Errorf("api/database's result = %+v, want %+v", r, want)
				}
			})
		})
	}
}

// 4.2.5, 4.8.4, 4.9.1: a plan's offer whose click lands, a cancel landing
// before the engine sees either, is an apply as the record holds it: the
// close the cancel gives has each unit, not reached, and runs it again as
// an apply, whether the click took the run on to apply or to the delete
// sign-in. The steps the engine stores are those show gives of the run.
func TestAnOfferClickedThenCancelledAtOnceIsAnApply(t *testing.T) {
	tests := []struct {
		name   string
		change resourceChange
	}{
		{"a click", add("aws_db_instance.main")},
		{"a click awaiting the delete sign-in", destroy("aws_db_instance.main")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbPlan, []terragrunt.Unit{tgUnit(database)}, signInSetUp)
				w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{tt.change})}, Results: succeeded(database)})
				done := w.start()
				settle(time.Second)

				w.approve()
				cancelRun(t, w)
				finished := w.finish(done)

				again := seam.Step{Kind: seam.StepKindAgain, Command: "terrace apply acme-prod/production"}
				if finished.End != seam.StateCancelled || !slices.Contains(finished.Next, again) {
					t.Errorf("the close = %s, next %+v, want cancelled, the apply again", finished.End, finished.Next)
				}
				want := seam.Result{Unit: database, Outcome: seam.OutcomeNotReached, Round: 1, Planned: 1, Unreached: seam.StateCancelled}
				if r := resultFor(t, finished, database); !reflect.DeepEqual(r, want) {
					t.Errorf("api/database's result = %+v, want %+v", r, want)
				}
				st := w.state()
				for _, step := range finished.Next {
					if shown := seam.StepCommand(step.Kind, st.Rerun(), st.Target.String()); step.Command != shown {
						t.Errorf("the stored %s step = %q, want %q, as show gives it", step.Kind, step.Command, shown)
					}
				}
			})
		})
	}
}

// 4.5.6, 4.8.4: a plan's offer taken stays an apply through a later
// round's question: approved there, a failure runs again as an apply, and
// a round planning units that still wait, with nothing applied since,
// fails; left there, its expiry runs again as an apply too. Every unit is
// in its close.
func TestATakenOfferStaysAnApplyPastALaterQuestion(t *testing.T) {
	roundTwo := func(t *testing.T) terragrunttest.Run {
		t.Helper()
		return terragrunttest.Run{
			Events:  []terragrunt.Event{mockRead(cache, etl)},
			Plans:   plans{etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")}), cache: planJSON(t, []resourceChange{add("aws_elasticache_cluster.main")})},
			Results: succeeded(etl, cache),
		}
	}
	tests := []struct {
		name  string
		then  func(*testing.T, *world)
		click bool
		want  seam.State
		next  []seam.StepKind
	}{
		{"failing after its click", func(t *testing.T, w *world) {
			t.Helper()
			w.tg.QueuePlan(roundTwo(t))
			w.tg.QueueApply(terragrunttest.Run{Results: []terragrunt.Result{{Unit: etl, Status: terragrunt.StatusFailed}}})
		}, true, seam.StateFailed, []seam.StepKind{seam.StepKindLog, seam.StepKindAgain}},
		{"stalling after its click", func(t *testing.T, w *world) {
			t.Helper()
			w.tg.QueuePlan(roundTwo(t))
			w.tg.QueueApply(terragrunttest.Run{Results: succeeded(etl)})
			w.tg.QueuePlan(terragrunttest.Run{
				Events:  []terragrunt.Event{mockRead(cache, etl)},
				Plans:   plans{cache: planJSON(t, []resourceChange{add("aws_elasticache_cluster.main")})},
				Results: succeeded(cache),
			})
		}, true, seam.StateFailed, []seam.StepKind{seam.StepKindLog, seam.StepKindAgain}},
		{"expiring at its question", func(t *testing.T, w *world) {
			t.Helper()
			w.tg.QueuePlan(roundTwo(t))
		}, false, seam.StateExpired, []seam.StepKind{seam.StepKindAgain}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbPlan, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream), tgUnit(cache, etl)}, func(_ *seam.RunStarted, spec *engine.Spec) {
					spec.Policy.Expiry = time.Minute
				})
				w.tg.QueuePlan(terragrunttest.Run{
					Events: []terragrunt.Event{mockRead(etl, stream), mockRead(cache, etl)},
					Plans: plans{
						stream: planJSON(t, []resourceChange{add("aws_kinesis_stream.events")}),
						etl:    planJSON(t, []resourceChange{add("aws_glue_job.etl")}),
						cache:  planJSON(t, []resourceChange{add("aws_elasticache_cluster.main")}),
					},
					Results: succeeded(stream, etl, cache),
				})
				w.tg.QueueApply(terragrunttest.Run{Results: succeeded(stream)})
				tt.then(t, w)
				done := w.start()
				settle(time.Second)
				w.approve()
				settle(time.Second)
				if st := w.state(); st.State != seam.StateWaiting || st.Round != 2 {
					t.Fatalf("the run is %s in round %d, want round 2 asking", st.State, st.Round)
				}

				if tt.click {
					w.approve()
				}
				finished := w.finish(done)

				var want []seam.Step
				for _, k := range tt.next {
					want = append(want, seam.Step{Kind: k, Command: "terrace show " + string(w.run.Code()) + " --log"})
					if k == seam.StepKindAgain {
						want[len(want)-1].Command = "terrace apply acme-prod/production"
					}
				}
				if finished.End != tt.want || !reflect.DeepEqual(finished.Next, want) {
					t.Errorf("the close = %s, next %+v, want %s, next %+v", finished.End, finished.Next, tt.want, want)
				}
				eachUnitOnce(t, finished, stream, etl, cache)
			})
		})
	}
}

// 4.3.9, 4.9.1, 3.4.10: a plan that applies nothing closes done, with no
// results, as it applied nothing, and its summary next: one whose units
// wait or are mocked, none applying, and one with changes whose offer the
// apply's tiers refuse. Its unchanged units are named; only a plan with no
// changes has no next.
func TestAPlanThatAppliesNothingClosesDoneWithItsSummaryNext(t *testing.T) {
	tests := []struct {
		name string
		opts []option
		plan func(*testing.T) terragrunttest.Run
	}{
		{"its units waiting", nil, func(t *testing.T) terragrunttest.Run {
			t.Helper()
			return terragrunttest.Run{
				Events:  []terragrunt.Event{mockRead(etl, stream)},
				Plans:   plans{stream: unchangedPlan(t), etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})},
				Results: succeeded(stream, etl),
			}
		}},
		{"its units mocked", nil, func(t *testing.T) terragrunttest.Run {
			t.Helper()
			return terragrunttest.Run{
				Events:  []terragrunt.Event{mockRead(etl, outside)},
				Plans:   plans{stream: unchangedPlan(t), etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})},
				Results: succeeded(stream, etl),
			}
		}},
		{"its offer refused", []option{func(_ *seam.RunStarted, spec *engine.Spec) { spec.Apply = config.Policy{} }}, func(t *testing.T) terragrunttest.Run {
			t.Helper()
			return terragrunttest.Run{
				Plans:   plans{etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")}), stream: unchangedPlan(t)},
				Results: succeeded(stream, etl),
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbPlan, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream)}, tt.opts...)
				w.tg.QueuePlan(tt.plan(t))

				close := w.finish(w.start())

				want := []seam.Step{{Kind: seam.StepKindShow, Command: "terrace show " + string(w.run.Code())}}
				if close.End != seam.StateDone || !reflect.DeepEqual(close.Next, want) || len(w.tg.Planned()) != 1 {
					t.Errorf("the close = %s, next %+v, after %d plans, want done after one, its summary next", close.End, close.Next, len(w.tg.Planned()))
				}
				if close.Results != nil || !slices.Equal(close.Unchanged, []unit.Path{stream}) {
					t.Errorf("the close's results = %+v, unchanged %v, want no results, data/stream unchanged", close.Results, close.Unchanged)
				}
				if units := w.state().Summary.Units; len(units) != 1 || units[0].Unit != etl {
					t.Errorf("the summary's units = %+v, want data/etl's changes", units)
				}
			})
		})
	}
}
