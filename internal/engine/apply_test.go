package engine_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/engine"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
	"github.com/leeovery/terrace/internal/unit"
)

// 4.3.1, 4.4.1, 4.5.1: an apply in a tier that asks plans every unit with
// its plan saved, writes each unit's plan and the summary, asks, and once
// approved applies exactly the plans its summary came from, then closes
// done, its plan files gone.
func TestAnAskedApplyPlansAsksAndAppliesItsSavedPlans(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache)})
		w.tg.QueuePlan(terragrunttest.Run{
			Plans:   plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")}), cache: unchangedPlan(t)},
			Results: succeeded(database, cache),
		})
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})
		done := w.start()
		settle(time.Second)

		if st := w.state(); st.State != seam.StateWaiting || st.Needs != seam.NeedClick {
			t.Fatalf("the run once planned is %s needing %s, want waiting for the click", st.State, st.Needs)
		}
		if got := w.state().Summary.Applies; !slices.Equal(got, []unit.Path{database}) {
			t.Errorf("the summary applies %v, want database alone, the unit that changes", got)
		}
		if got := w.tg.Applied(); len(got) != 0 {
			t.Fatalf("applied %d times before the click, want none", len(got))
		}
		w.approve()
		close := w.finish(done)

		want := []seam.Type{
			seam.TypeRunStarted, seam.TypeUnitPlanned, seam.TypeUnitPlanned, seam.TypeSummary, seam.TypeApprovalWaiting,
			seam.TypeAnswered, seam.TypeApplyStarted, seam.TypeUnitApplied, seam.TypeRoundFinished, seam.TypeRunFinished,
		}
		if got := w.types(); !slices.Equal(got, want) {
			t.Errorf("the run's steps = %v, want %v", got, want)
		}
		planned, applied := w.tg.Planned(), w.tg.Applied()
		if len(planned) != 1 || len(applied) != 1 {
			t.Fatalf("planned %d times and applied %d, want once each", len(planned), len(applied))
		}
		if p := planned[0]; !slices.Equal(p.Args, w.spec.Policy.PlanArgs) || p.Profile != "acme-prod-read" || p.Destroy {
			t.Errorf("planned with %q as %q, destroy %t, want the tier's plan arguments and plan profile", p.Args, p.Profile, p.Destroy)
		}
		if applied[0].Plans != terragrunt.PlanDir(planned[0].Dir) || !slices.Equal(unitsOf(applied[0].Units), []unit.Path{database}) {
			t.Errorf("applied %v from %s, want database alone from the plan's folder %s", unitsOf(applied[0].Units), applied[0].Plans, terragrunt.PlanDir(planned[0].Dir))
		}
		if close.End != seam.StateDone || !slices.Equal(close.Unchanged, []unit.Path{cache}) || close.Totals != (seam.Totals{Change: 1}) {
			t.Errorf("the close = %s, unchanged %v, totals %+v, want done, cache unchanged, one change", close.End, close.Unchanged, close.Totals)
		}
		if w.roundsLeft() {
			t.Error("the run kept its plan files once applied, want them deleted")
		}
		if st := w.state(); close.Duration != st.EndedAt.Sub(st.StartedAt) {
			t.Errorf("the close's duration = %v, want the run's %v", close.Duration, st.EndedAt.Sub(st.StartedAt))
		}
	})
}

// Decision 58, 10.2.4: each Terragrunt run writes its output to the run's
// raw log, opened for it alone and closed once it's done, so the log keeps
// every phase's lines as written.
func TestEachTerragruntRunWritesToTheRunsLogOpenedForItAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
		planLine, applyLine := "Plan: 0 to add, 1 to change, 0 to destroy.", "Apply complete! Resources: 0 added, 1 changed, 0 destroyed."
		w.tg.QueuePlan(terragrunttest.Run{
			Events:  []terragrunt.Event{tofuSaid(database, "plan", planLine)},
			Plans:   plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})},
			Results: succeeded(database),
		})
		w.tg.QueueApply(terragrunttest.Run{Events: []terragrunt.Event{tofuSaid(database, "apply", applyLine)}, Results: succeeded(database)})
		done := w.start()
		settle(time.Second)
		w.approve()
		w.finish(done)

		planLog, applyLog := w.tg.Planned()[0].LogFile, w.tg.Applied()[0].LogFile
		if planLog == applyLog {
			t.Error("the plan and the apply shared one open log, want one each")
		}
		for name, log := range map[string]*os.File{"plan": planLog, "apply": applyLog} {
			if _, err := log.Write(nil); !errors.Is(err, os.ErrClosed) {
				t.Errorf("the %s's log once it's done: %v, want it closed", name, err)
			}
		}
		if log := readLog(t, w); !strings.Contains(log, planLine) || strings.Index(log, applyLine) < strings.Index(log, planLine) {
			t.Errorf("the raw log = %q, want the plan's line, then the apply's", log)
		}
	})
}

// Decision 58: a run whose log couldn't be read whole as Terragrunt wrote
// it never ended cleanly: its units unreported read unknown, the round
// fails, and Run gives Terragrunt's error, the state folder's to mend.
func TestAnApplyWhoseLogWasReadShortFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache)}, allowed)
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database), Err: fmt.Errorf("read the log: %w", runner.ErrFollowFailed)})

		err := <-w.start()

		if !errors.Is(err, terragrunt.ErrLogReadShort) {
			t.Errorf("Run() error = %v, want the log read short", err)
		}
		st := w.state()
		if st.Finished == nil || st.Finished.End != seam.StateFailed {
			t.Fatalf("the run is %s, want closed failed", st.State)
		}
		if r := resultFor(t, *st.Finished, cache); r.Outcome != seam.OutcomeUnknown {
			t.Errorf("api/cache's result = %+v, want unknown", r)
		}
	})
}

// Decision 58: a plan whose log couldn't be read whole fails the run, its
// plans unread: no summary, no question, nothing applied, and Run gives
// Terragrunt's error. One a cancel interrupted closes cancelled, and one
// the run's process stopping interrupted is left for the record to close,
// and Run still gives the log read short.
func TestAPlanWhoseLogWasReadShortGoesNoFurther(t *testing.T) {
	tests := []struct {
		name string
		// end ends the plan, held where it's set, as a cancel or the run's
		// process stopping does.
		end func(*testing.T, *world, context.CancelFunc)
		// want is how the run closes, "" for no close.
		want seam.State
		// short is what says Run's error is the log read short.
		short error
	}{
		{"ending by itself", nil, seam.StateFailed, terragrunt.ErrLogReadShort},
		{"cancelled", func(t *testing.T, w *world, _ context.CancelFunc) {
			t.Helper()
			cancelRun(t, w)
		}, seam.StateCancelled, runner.ErrFollowFailed},
		{"its process stopping", func(_ *testing.T, _ *world, stop context.CancelFunc) { stop() }, "", runner.ErrFollowFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
				plan := terragrunttest.Run{
					Plans:   plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})},
					Results: succeeded(database),
					Err:     fmt.Errorf("read the log: %w", runner.ErrFollowFailed),
				}
				if tt.end != nil {
					plan.Hold = make(chan struct{})
				}
				w.tg.QueuePlan(plan)
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				done := w.startIn(ctx)
				settle(time.Second)
				if tt.end != nil {
					tt.end(t, w, stop)
				}
				err := <-done

				if !errors.Is(err, tt.short) {
					t.Errorf("Run() error = %v, want the log read short", err)
				}
				st := w.state()
				closed := st.Finished != nil && st.Finished.End == tt.want || st.Finished == nil && tt.want == ""
				if !closed || len(events[seam.Summary](w)) != 0 || len(w.tg.Applied()) != 0 {
					t.Errorf("the run is %s, closed %+v, after %d summaries and %d applies, want closed %q with none", st.State, st.Finished, len(events[seam.Summary](w)), len(w.tg.Applied()), tt.want)
				}
			})
		})
	}
}

// closingLog is Terragrunt that closes the log it's handed as its apply
// ends, so the run's own close of it fails.
type closingLog struct {
	*terragrunttest.Fake
}

func (c closingLog) Apply(ctx context.Context, in terragrunt.ApplyInput) (terragrunt.Outcome, error) {
	o, err := c.Fake.Apply(ctx, in)
	return o, errors.Join(err, in.LogFile.Close())
}

// A log that can't be closed once its Terragrunt run is done changes
// nothing the run did, which closes as it would: Run gives its error.
func TestALogThatCantBeClosedIsRunsError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, allowed)
		w.engine.Terragrunt = closingLog{w.tg}
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})

		err := <-w.start()

		if !errors.Is(err, os.ErrClosed) {
			t.Errorf("Run() error = %v, want the log's close", err)
		}
		if st := w.state(); st.Finished == nil || st.Finished.End != seam.StateDone {
			t.Errorf("the run is %s, closed %+v, want closed done", st.State, st.Finished)
		}
	})
}

// A log the run can't open for its Terragrunt run starts nothing: the run
// fails, as the state folder's to mend, which Run says, its units not
// reached, as of a plan or an apply.
func TestALogThatCantBeOpenedStartsNothing(t *testing.T) {
	tests := []struct {
		name string
		opts []option
	}{
		{"for a plan", nil},
		{"for an apply with no plan", []option{allowed}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, tt.opts...)
				w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})}, Results: succeeded(database)})
				w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})
				if err := os.Mkdir(filepath.Join(w.run.Dir(), "log"), 0o700); err != nil {
					t.Fatal(err)
				}

				err := <-w.start()

				if _, ok := errors.AsType[*record.StateError](err); !ok {
					t.Errorf("Run() error = %v, want the state folder's", err)
				}
				st := w.state()
				if st.Finished == nil || st.Finished.End != seam.StateFailed || len(w.tg.Calls()) != 0 {
					t.Fatalf("the run is %s, closed %+v, after calls %v, want closed failed with none", st.State, st.Finished, w.tg.Calls())
				}
				want := seam.Result{Unit: database, Outcome: seam.OutcomeNotReached, Round: 1, Unreached: seam.StateFailed}
				if r := resultFor(t, *st.Finished, database); !reflect.DeepEqual(r, want) {
					t.Errorf("api/database's result = %+v, want %+v", r, want)
				}
			})
		})
	}
}

// Run refuses a spec that doesn't fit its run's record, running nothing:
// the record would refuse its events.
func TestRunRefusesASpecThatDoesntFitTheRecord(t *testing.T) {
	tests := []struct {
		name  string
		verb  config.Verb
		shape func(*engine.Spec)
	}{
		{"other units", config.VerbApply, func(s *engine.Spec) { s.Units = []terragrunt.Unit{tgUnit(cache)} }},
		{"another level", config.VerbApply, func(s *engine.Spec) { s.Policy.Level = config.LevelAllow }},
		{"plans that never last", config.VerbApply, func(s *engine.Spec) { s.Policy.Expiry = 0 }},
		{"another level for a plan's offer", config.VerbPlan, func(s *engine.Spec) { s.Apply.Level = config.LevelAllow }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, tt.verb, []terragrunt.Unit{tgUnit(database)})
				tt.shape(&w.spec)

				err := <-w.start()

				if err == nil || len(w.tg.Calls()) != 0 || w.state().State != seam.StatePlanning {
					t.Errorf("Run() error = %v after calls %v, the run %s, want refused, running nothing, the run untouched", err, w.tg.Calls(), w.state().State)
				}
			})
		})
	}
}

func unitsOf(units []terragrunt.Unit) []unit.Path {
	out := make([]unit.Path, len(units))
	for i, u := range units {
		out[i] = u.Path
	}
	return out
}
