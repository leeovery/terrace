package engine_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
	"github.com/leeovery/terrace/internal/unit"
)

// 4.S17, 4.6.1–4.6.4: api/database fails in round 1 and api/service needs
// it: api/service doesn't run, api/cache, which doesn't need it, applies,
// round 2 isn't reached, and the close says so, the diagnostic verbatim
// and what of api/database's plan applied, as OpenTofu's own lines say.
func TestAFailedRoundSaysWhatAppliedFailedAndWasntReached(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream), tgUnit(database), tgUnit(service, database), tgUnit(cache)}, signInSetUp)
		dbChanges := []resourceChange{add("aws_db_parameter_group.main"), replace("aws_db_instance.main"), modify("aws_security_group.db")}
		w.tg.QueuePlan(terragrunttest.Run{
			Events: []terragrunt.Event{mockRead(etl, stream)},
			Plans: plans{
				stream: planJSON(t, []resourceChange{add("aws_kinesis_stream.events")}), etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")}),
				database: planJSON(t, dbChanges), service: planJSON(t, []resourceChange{modify("aws_ecs_service.api")}),
				cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")}),
			},
			Results: succeeded(stream, etl, database, service, cache),
		})
		diag := []string{"Error: creating RDS DB Instance: InvalidParameterCombination"}
		w.tg.QueueApply(terragrunttest.Run{
			Events: []terragrunt.Event{
				tofuSaid(database, "apply", "aws_db_parameter_group.main: Creation complete after 2s [id=acme-prod]"),
				tofuErr(database, "apply", diag[0]),
			},
			Results: []terragrunt.Result{
				{Unit: stream, Status: terragrunt.StatusSucceeded},
				{Unit: database, Status: terragrunt.StatusFailed},
				{Unit: service, Status: terragrunt.StatusEarlyExit, Reason: terragrunt.ReasonAncestorError, Ancestor: database},
				{Unit: cache, Status: terragrunt.StatusSucceeded},
			},
		})
		done := w.start()
		settle(time.Second)
		w.approve()
		if _, err := w.run.SignIn(t.Context(), "acme-prod-delete"); err != nil {
			t.Fatal(err)
		}
		close := w.finish(done)

		db := resultFor(t, close, database)
		notApplied := []seam.Change{{Kind: seam.ChangeKindReplace, Address: "aws_db_instance.main"}, {Kind: seam.ChangeKindChange, Address: "aws_security_group.db"}}
		if db.Outcome != seam.OutcomeFailed || db.Applied != 1 || db.Planned != 3 || !slices.Equal(db.Diagnostic, diag) ||
			!reflect.DeepEqual(changeKeys(db.NotApplied), changeKeys(notApplied)) || !slices.Equal(db.Standing, []string{"aws_db_instance.main", "aws_security_group.db"}) {
			t.Errorf("api/database's result = %+v, want failed, 1 of 3 applied, the replacement and change not, both standing, the diagnostic verbatim", db)
		}
		if r := resultFor(t, close, service); r.Outcome != seam.OutcomeSkipped || r.Needs != database {
			t.Errorf("api/service's result = %+v, want skipped, needing api/database", r)
		}
		for _, u := range []unit.Path{stream, cache} {
			if r := resultFor(t, close, u); r.Outcome != seam.OutcomeApplied {
				t.Errorf("%s's result = %+v, want applied", u, r)
			}
		}
		if r := resultFor(t, close, etl); r.Outcome != seam.OutcomeNotReached || r.Unreached != seam.StateFailed || r.Round != 2 {
			t.Errorf("data/etl's result = %+v, want not reached in round 2, as the run failed", r)
		}
		if close.End != seam.StateFailed || len(w.tg.Planned()) != 1 || events[seam.RoundFinished](w)[0].Waiting != nil {
			t.Errorf("the close = %s after %d plans, want failed with round 2 never planned", close.End, len(w.tg.Planned()))
		}
		want := []seam.Step{
			{Kind: seam.StepKindLog, Command: "terrace show " + string(w.run.Code()) + " --log"},
			{Kind: seam.StepKindAgain, Command: "terrace apply acme-prod/production"},
		}
		if !reflect.DeepEqual(close.Next, want) {
			t.Errorf("next = %+v, want %+v", close.Next, want)
		}
	})
}

// 4.8.2: a cancel that lands once Terragrunt is done, before the round
// finishes, still closes the run cancelled, with no further round planned.
func TestACancelLandingAsTheApplyEndsClosesCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream)})
		w.engine.Terragrunt = cancelling{Fake: w.tg, run: w.run, phase: seam.PhaseApply}
		w.tg.QueuePlan(terragrunttest.Run{
			Events:  []terragrunt.Event{mockRead(etl, stream)},
			Plans:   plans{stream: planJSON(t, []resourceChange{add("aws_kinesis_stream.events")}), etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})},
			Results: succeeded(stream, etl),
		})
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(stream)})
		done := w.start()
		settle(time.Second)
		w.approve()
		close := w.finish(done)

		if close.End != seam.StateCancelled || len(w.tg.Planned()) != 1 {
			t.Errorf("the close = %s after %d plans, want cancelled with no second plan", close.End, len(w.tg.Planned()))
		}
		if r := resultFor(t, close, stream); r.Outcome != seam.OutcomeApplied {
			t.Errorf("data/stream's result = %+v, want applied", r)
		}
	})
}

// 4.8.2: a cancel that lands once Terragrunt's plan is done closes the run
// cancelled, even where nothing was left to apply.
func TestACancelLandingAsThePlanEndsClosesCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
		w.engine.Terragrunt = cancelling{Fake: w.tg, run: w.run, phase: seam.PhasePlan}
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: unchangedPlan(t)}, Results: succeeded(database)})

		close := w.finish(w.start())

		if close.End != seam.StateCancelled {
			t.Errorf("the close = %s, want cancelled", close.End)
		}
	})
}

// A round where Terragrunt reports a unit not run fails, though Terragrunt
// gave no error.
func TestARoundWithAUnitNotRunFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, allowed)
		w.engine.Terragrunt = notRun{w.tg}
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})

		close := w.finish(w.start())

		if r := resultFor(t, close, database); r.Outcome != seam.OutcomeNotReached || close.End != seam.StateFailed {
			t.Errorf("the close = %s with api/database %+v, want failed with it not reached", close.End, r)
		}
	})
}

// cancelling is Terragrunt whose plan or apply, as phase says, returns once
// a person's cancel has landed on run.
type cancelling struct {
	*terragrunttest.Fake
	run   *record.Run
	phase seam.Phase
}

func (c cancelling) Plan(ctx context.Context, in terragrunt.PlanInput) (terragrunt.Outcome, error) {
	o, err := c.Fake.Plan(ctx, in)
	return o, c.cancel(ctx, seam.PhasePlan, err)
}

func (c cancelling) Apply(ctx context.Context, in terragrunt.ApplyInput) (terragrunt.Outcome, error) {
	o, err := c.Fake.Apply(ctx, in)
	return o, c.cancel(ctx, seam.PhaseApply, err)
}

func (c cancelling) cancel(ctx context.Context, phase seam.Phase, err error) error {
	if phase != c.phase {
		return err
	}
	if _, cancelErr := c.run.Cancel(ctx, seam.ByYou, seam.ViaTerminal); cancelErr != nil {
		return cancelErr
	}
	return err
}

// notRun is Terragrunt whose apply reports every unit not run, and no
// error.
type notRun struct{ *terragrunttest.Fake }

func (n notRun) Apply(ctx context.Context, in terragrunt.ApplyInput) (terragrunt.Outcome, error) {
	o, _ := n.Fake.Apply(ctx, in)
	for i := range o.Results {
		o.Results[i].Status = terragrunt.StatusNotRun
	}
	return o, nil
}

// changeKeys are each change's kind and address, which a failure's
// changes are told apart by.
func changeKeys(changes []seam.Change) []string {
	var out []string
	for _, c := range changes {
		out = append(out, string(c.Kind)+" "+c.Address)
	}
	return out
}

// 4.6.1: a unit that failed with no words of its own takes what Terragrunt
// said of the run's failure as its diagnostic, and where neither said a
// word, has none.
func TestAFailedUnitWithNoWordsOfItsOwnTakesTheRunsWords(t *testing.T) {
	const words = "Unit database failed to read its dependency's outputs"
	tests := []struct {
		name   string
		events []terragrunt.Event
		want   []string
	}{
		{"the run's words", []terragrunt.Event{{Kind: terragrunt.EventLog, Level: terragrunt.LevelError, Text: words}}, []string{words}},
		{"no words", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, allowed)
				w.tg.QueueApply(terragrunttest.Run{
					Events:  tt.events,
					Results: []terragrunt.Result{{Unit: database, Status: terragrunt.StatusFailed}},
					Err:     errExit,
				})

				close := w.finish(w.start())

				if r := resultFor(t, close, database); !slices.Equal(r.Diagnostic, tt.want) {
					t.Errorf("api/database's diagnostic = %q, want %q", r.Diagnostic, tt.want)
				}
			})
		})
	}
}

// 4.8.4, 4.8.10, decision 56: a unit a cancel stopped, cancelled or
// unknown, says what of its plan applied, as a failed unit does. One
// cancelled before it started applied none of it: every change didn't
// apply, and what it changes stands as it was. One unknown may have
// applied what no line says, its log whole or read short: it counts what
// OpenTofu's own lines say applied, and never claims a change didn't, or
// a resource stands. A log read short is Run's error beside the close, and
// the cancel's interrupt never is.
func TestACancelledOrUnknownUnitSaysWhatOfItsPlanApplied(t *testing.T) {
	short := fmt.Errorf("read the log: %w", runner.ErrFollowFailed)
	created := tofuSaid(database, "apply", "aws_db_parameter_group.main: Creation complete after 2s [id=acme-prod]")
	tests := []struct {
		name   string
		events []terragrunt.Event
		err    error
		// applied is how many of api/database's changes applied.
		applied int
	}{
		{"its log whole", []terragrunt.Event{created}, nil, 1},
		{"its log read short", nil, short, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(vpc)})
				w.tg.QueuePlan(terragrunttest.Run{
					Plans: plans{
						database: planJSON(t, []resourceChange{add("aws_db_parameter_group.main"), modify("aws_db_instance.main")}),
						vpc:      planJSON(t, []resourceChange{modify("aws_vpc.main")}),
					},
					Results: succeeded(database, vpc),
				})
				w.tg.QueueApply(terragrunttest.Run{
					Events: tt.events,
					Hold:   make(chan struct{}),
					Results: []terragrunt.Result{
						{Unit: database, Status: terragrunt.StatusUnknown},
						{Unit: vpc, Status: terragrunt.StatusCancelled},
					},
					Err: tt.err,
				})
				done := w.start()
				settle(time.Second)
				w.approve()
				settle(time.Second)

				cancelRun(t, w)
				err := <-done

				if errors.Is(err, runner.ErrFollowFailed) != (tt.err != nil) || errors.Is(err, context.Canceled) {
					t.Errorf("Run() error = %v, want the log read short only where it was, never the context's", err)
				}
				st := w.state()
				if st.Finished == nil || st.Finished.End != seam.StateCancelled {
					t.Fatalf("the run is %s, closed %+v, want closed cancelled", st.State, st.Finished)
				}
				want := map[unit.Path]struct {
					outcome              seam.Outcome
					applied, planned     int
					notApplied, standing []string
				}{
					database: {seam.OutcomeUnknown, tt.applied, 2, nil, nil},
					vpc:      {seam.OutcomeCancelled, 0, 1, []string{"change aws_vpc.main"}, []string{"aws_vpc.main"}},
				}
				for u, wanted := range want {
					r := resultFor(t, *st.Finished, u)
					if r.Outcome != wanted.outcome || r.Applied != wanted.applied || r.Planned != wanted.planned ||
						!slices.Equal(changeKeys(r.NotApplied), wanted.notApplied) || !slices.Equal(r.Standing, wanted.standing) {
						t.Errorf("%s's result = %+v, want %s, %d of %d applied, not applied %v, standing %v",
							u, r, wanted.outcome, wanted.applied, wanted.planned, wanted.notApplied, wanted.standing)
					}
				}
			})
		})
	}
}

// 4.8.11: a unit of a Terragrunt killed at the end of terrace's grace reads
// unknown, saying the run was killed; one unknown with nothing more known
// says nothing more, as does a unit of the killed run that isn't unknown.
func TestAnUnknownUnitSaysWhyWhereTerraceKnows(t *testing.T) {
	tests := []struct {
		name   string
		killed bool
		want   seam.UnknownWhy
	}{
		{"killed", true, seam.UnknownWhyKilled},
		{"interrupted", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(vpc)})
				w.tg.QueuePlan(terragrunttest.Run{
					Plans: plans{
						database: planJSON(t, []resourceChange{modify("aws_db_instance.main")}),
						vpc:      planJSON(t, []resourceChange{modify("aws_vpc.main")}),
					},
					Results: succeeded(database, vpc),
				})
				w.tg.QueueApply(terragrunttest.Run{
					Hold:    make(chan struct{}),
					Results: []terragrunt.Result{{Unit: database, Status: terragrunt.StatusUnknown}, {Unit: vpc, Status: terragrunt.StatusCancelled}},
					Killed:  tt.killed,
				})
				done := w.start()
				settle(time.Second)
				w.approve()
				settle(time.Second)

				cancelRun(t, w)

				close := w.finish(done)
				if r := resultFor(t, close, database); r.Outcome != seam.OutcomeUnknown || r.Why != tt.want {
					t.Errorf("api/database's result = %+v, want unknown, why %q", r, tt.want)
				}
				if r := resultFor(t, close, vpc); r.Why != "" {
					t.Errorf("platform/vpc's result = %+v, want no why: it's cancelled", r)
				}
			})
		})
	}
}

// 4.6.4, decision 56: a failed unit says what of its plan applied, as
// OpenTofu's own lines say: with its log whole, what didn't apply and what
// stands as it was; with its log read short, the lines that would say so
// may be the ones missing, so it counts what applied and claims nothing
// didn't, or stands.
func TestAFailedUnitOfALogReadShortClaimsNothingStands(t *testing.T) {
	tests := []struct {
		name string
		err  error
		// notApplied and standing are what api/database's failure claims.
		notApplied, standing []string
	}{
		{"its log whole", errExit, []string{"change aws_db_instance.main"}, []string{"aws_db_instance.main"}},
		{"its log read short", errors.Join(errExit, fmt.Errorf("read the log: %w", runner.ErrFollowFailed)), nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
				w.tg.QueuePlan(terragrunttest.Run{
					Plans:   plans{database: planJSON(t, []resourceChange{add("aws_db_parameter_group.main"), modify("aws_db_instance.main")})},
					Results: succeeded(database),
				})
				w.tg.QueueApply(terragrunttest.Run{
					Events:  []terragrunt.Event{tofuSaid(database, "apply", "aws_db_parameter_group.main: Creation complete after 2s [id=acme-prod]")},
					Results: []terragrunt.Result{{Unit: database, Status: terragrunt.StatusFailed}},
					Err:     tt.err,
				})
				done := w.start()
				settle(time.Second)
				w.approve()
				err := <-done

				if short := errors.Is(tt.err, runner.ErrFollowFailed); errors.Is(err, terragrunt.ErrLogReadShort) != short {
					t.Errorf("Run() error = %v, want the log read short only where it was", err)
				}
				st := w.state()
				if st.Finished == nil || st.Finished.End != seam.StateFailed {
					t.Fatalf("the run is %s, closed %+v, want closed failed", st.State, st.Finished)
				}
				r := resultFor(t, *st.Finished, database)
				if r.Outcome != seam.OutcomeFailed || r.Applied != 1 || r.Planned != 2 ||
					!slices.Equal(changeKeys(r.NotApplied), tt.notApplied) || !slices.Equal(r.Standing, tt.standing) {
					t.Errorf("api/database's result = %+v, want failed, 1 of 2 applied, not applied %v, standing %v", r, tt.notApplied, tt.standing)
				}
				if f := events[seam.UnitFailed](w); len(f) != 1 || !slices.Equal(changeKeys(f[0].NotApplied), tt.notApplied) || !slices.Equal(f[0].Standing, tt.standing) {
					t.Errorf("the units failed = %+v, want api/database's, claiming as its result does", f)
				}
			})
		})
	}
}

// 4.S14, 4.8.2, 4.8.4, decision 52: a cancel while the run applies ends
// the apply's context, so Terragrunt alone is interrupted; the run waits
// for its report, then closes cancelled with what applied, what was
// cancelled before it started, and what wasn't reached, as of the apply
// Terragrunt didn't run it in or a round never planned.
func TestACancelWhileApplyingInterruptsTerragruntAndSaysWhatApplied(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream), tgUnit(database), tgUnit(cache), tgUnit(vpc)})
		w.tg.QueuePlan(terragrunttest.Run{
			Events: []terragrunt.Event{mockRead(etl, stream)},
			Plans: plans{
				stream: planJSON(t, []resourceChange{add("aws_kinesis_stream.events")}), etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")}),
				database: planJSON(t, []resourceChange{modify("aws_db_instance.main")}), cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")}),
				vpc: planJSON(t, []resourceChange{modify("aws_vpc.main")}),
			},
			Results: succeeded(stream, etl, database, cache, vpc),
		})
		hold := make(chan struct{})
		w.tg.QueueApply(terragrunttest.Run{
			Hold: hold,
			Results: []terragrunt.Result{
				{Unit: stream, Status: terragrunt.StatusSucceeded},
				{Unit: database, Status: terragrunt.StatusUnknown},
				{Unit: cache, Status: terragrunt.StatusCancelled},
				{Unit: vpc, Status: terragrunt.StatusNotRun},
			},
		})
		done := w.start()
		settle(time.Second)
		w.approve()
		settle(time.Second)
		if got := w.state().State; got != seam.StateApplying {
			t.Fatalf("the run is %s, want applying", got)
		}

		cancelRun(t, w)
		close := w.finish(done)

		want := map[unit.Path]seam.Outcome{stream: seam.OutcomeApplied, database: seam.OutcomeUnknown, cache: seam.OutcomeCancelled, etl: seam.OutcomeNotReached}
		for u, outcome := range want {
			if r := resultFor(t, close, u); r.Outcome != outcome {
				t.Errorf("%s's result = %+v, want %s", u, r, outcome)
			}
		}
		wantUnreached := map[unit.Path]int{etl: 2, vpc: 1}
		for u, round := range wantUnreached {
			if r := resultFor(t, close, u); r.Outcome != seam.OutcomeNotReached || r.Unreached != seam.StateCancelled || r.Round != round {
				t.Errorf("%s's result = %+v, want not reached in round %d, as the run was cancelled", u, r, round)
			}
		}
		if close.End != seam.StateCancelled || len(w.tg.Planned()) != 1 {
			t.Errorf("the close = %s after %d plans, want cancelled, round 2 never planned", close.End, len(w.tg.Planned()))
		}
	})
}
