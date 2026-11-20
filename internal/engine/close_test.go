package engine_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/engine"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
	"github.com/leeovery/terrace/internal/unit"
)

// eachUnitOnce fails t unless each of units is in close once: its result,
// unchanged, or left out.
func eachUnitOnce(t *testing.T, close seam.RunFinished, units ...unit.Path) {
	t.Helper()
	var got []unit.Path
	for _, r := range close.Results {
		got = append(got, r.Unit)
	}
	got = append(got, close.Unchanged...)
	for _, ex := range close.Excluded {
		got = append(got, ex.Unit)
	}
	byPath := func(a, b unit.Path) int { return cmp.Compare(a.String(), b.String()) }
	slices.SortFunc(got, byPath)
	want := slices.SortedFunc(slices.Values(units), byPath)
	if !slices.Equal(got, want) {
		t.Errorf("the close holds %v, want each of %v once", got, want)
	}
}

// 4.6.4, 4.8.4: a round that ends before its apply begins lists each of
// its units in the close, not reached as the run ended, in that round,
// counting the changes its plan in that round holds, never an earlier
// round's, so none where that plan was never read: rejected, expired or
// cancelled at its question, or its plan failing beyond its units. Every
// other unit is in the close once.
func TestARoundEndingBeforeItsApplyListsItsUnitsNotReached(t *testing.T) {
	planned := func(t *testing.T) terragrunttest.Run {
		t.Helper()
		return terragrunttest.Run{Plans: plans{etl: planJSON(t, []resourceChange{add("aws_glue_job.etl"), add("aws_glue_trigger.etl")})}, Results: succeeded(etl)}
	}
	tests := []struct {
		name   string
		round2 func(*testing.T) terragrunttest.Run
		end    func(*testing.T, *world)
		want   seam.State
		// planned is the count data/etl's result carries: its round 2
		// plan's two changes, where that plan was read.
		planned int
	}{
		{"rejected at its question", planned, func(t *testing.T, w *world) {
			t.Helper()
			if _, err := w.run.Reject(t.Context(), w.state().Question, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
		}, seam.StateRejected, 2},
		{"expired at its question", planned, func(*testing.T, *world) {}, seam.StateExpired, 2},
		{"cancelled at its question", planned, cancelRun, seam.StateCancelled, 2},
		{"its plan failing beyond its units", func(t *testing.T) terragrunttest.Run {
			t.Helper()
			r := planned(t)
			r.Err = errExit
			return r
		}, func(*testing.T, *world) {}, seam.StateFailed, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream), tgUnit(cache), tgUnit(vpc)})
				w.tg.Exclude("plan", vpc)
				w.tg.QueuePlan(terragrunttest.Run{
					Events:  []terragrunt.Event{mockRead(etl, stream)},
					Plans:   plans{stream: planJSON(t, []resourceChange{add("aws_kinesis_stream.events")}), etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")}), cache: unchangedPlan(t)},
					Results: succeeded(stream, etl, cache),
				})
				w.tg.QueueApply(terragrunttest.Run{Results: succeeded(stream)})
				w.tg.QueuePlan(tt.round2(t))
				done := w.start()
				settle(time.Second)
				w.approve()
				settle(time.Second)

				tt.end(t, w)
				err := <-done

				if (err != nil) != (tt.want == seam.StateFailed) {
					t.Errorf("Run() error = %v, want one only for the failed plan", err)
				}
				st := w.state()
				if st.Finished == nil || st.Finished.End != tt.want {
					t.Fatalf("the run is %s, closed %+v, want closed %s", st.State, st.Finished, tt.want)
				}
				want := seam.Result{Unit: etl, Outcome: seam.OutcomeNotReached, Round: 2, Planned: tt.planned, Unreached: tt.want}
				if r := resultFor(t, *st.Finished, etl); !reflect.DeepEqual(r, want) {
					t.Errorf("data/etl's result = %+v, want %+v", r, want)
				}
				eachUnitOnce(t, *st.Finished, stream, etl, cache, vpc)
			})
		})
	}
}

// 4.6.4: an apply Terragrunt refuses before it runs, its reviewed plan gone,
// holds back each of the round's units, not reached as the run failed.
func TestAnApplyRefusedBeforeItRunsHoldsItsUnitsBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w, done := waitingWorld(t)
		if err := os.Remove(terragrunt.SavedPlanOf(terragrunt.PlanDir(w.tg.Planned()[0].Dir), database).File); err != nil {
			t.Fatal(err)
		}
		w.approve()

		err := <-done

		if _, ok := errors.AsType[*terragrunt.UnreviewedError](err); !ok {
			t.Errorf("Run() error = %v, want Terragrunt's refusal", err)
		}
		st := w.state()
		if st.Finished == nil || st.Finished.End != seam.StateFailed || len(w.tg.Applied()) != 0 {
			t.Fatalf("the run is %s after %d applies, want closed failed with none", st.State, len(w.tg.Applied()))
		}
		want := seam.Result{Unit: database, Outcome: seam.OutcomeNotReached, Round: 1, Planned: 1, Unreached: seam.StateFailed}
		if r := resultFor(t, *st.Finished, database); !reflect.DeepEqual(r, want) {
			t.Errorf("api/database's result = %+v, want %+v", r, want)
		}
	})
}

// 4.6.4: a unit Terragrunt says planned, though it saved no plan, fails the
// run before the round's later plans are written; a unit whose plan was
// read reads not reached all the same, counting its plan's changes.
func TestAPlanSavedForNoneLeavesThePlansReadCounted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache)})
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")})}, Results: succeeded(database, cache)})

		err := <-w.start()

		if err == nil || len(events[seam.UnitPlanned](w)) != 0 {
			t.Errorf("Run() error = %v after %d plans written, want an error, none written", err, len(events[seam.UnitPlanned](w)))
		}
		st := w.state()
		if st.Finished == nil || st.Finished.End != seam.StateFailed {
			t.Fatalf("the run is %s, closed %+v, want closed failed", st.State, st.Finished)
		}
		want := seam.Result{Unit: cache, Outcome: seam.OutcomeNotReached, Round: 1, Planned: 1, Unreached: seam.StateFailed}
		if r := resultFor(t, *st.Finished, cache); !reflect.DeepEqual(r, want) {
			t.Errorf("api/cache's result = %+v, want %+v", r, want)
		}
	})
}

// unreporting is Terragrunt whose apply's report says nothing of unit.
type unreporting struct {
	*terragrunttest.Fake
	unit unit.Path
}

func (u unreporting) Apply(ctx context.Context, in terragrunt.ApplyInput) (terragrunt.Outcome, error) {
	o, err := u.Fake.Apply(ctx, in)
	o.Results = slices.DeleteFunc(o.Results, func(r terragrunt.Result) bool { return r.Unit == u.unit })
	return o, err
}

// 4.6.4: a unit an apply's report says nothing of reads unknown, by its own
// path, and fails the run, which closes.
func TestAUnitTheApplysReportLeavesOutReadsUnknown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache)}, allowed)
		w.engine.Terragrunt = unreporting{Fake: w.tg, unit: cache}
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database, cache)})

		close := w.finish(w.start())

		if r := resultFor(t, close, cache); r.Outcome != seam.OutcomeUnknown || close.End != seam.StateFailed {
			t.Errorf("the close = %s with api/cache %+v, want failed with it unknown", close.End, r)
		}
	})
}

// 4.6.4: a unit Terragrunt's exclude block leaves out, of the apply once
// approved as of the plan, is in the close with Terragrunt's reason, and
// the run ends as it otherwise would: done, where the rest applied.
func TestAUnitLeftOutIsInTheCloseWithItsReason(t *testing.T) {
	for _, command := range []string{"apply", "plan"} {
		t.Run("left out of the "+command, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache)})
				w.tg.Exclude(command, cache)
				w.tg.QueuePlan(terragrunttest.Run{
					Plans:   plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")}), cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")})},
					Results: succeeded(database, cache),
				})
				w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})
				done := w.start()
				settle(time.Second)
				w.approve()

				close := w.finish(done)

				want := []seam.UnitExcluded{{Unit: cache, Reason: string(terragrunt.ReasonExcludeBlock)}}
				if close.End != seam.StateDone || !reflect.DeepEqual(close.Excluded, want) || len(events[seam.UnitExcluded](w)) != 1 {
					t.Errorf("the close = %s, left out %+v, told %d times, want done, %+v, told once", close.End, close.Excluded, len(events[seam.UnitExcluded](w)), want)
				}
				if r := resultFor(t, close, database); r.Outcome != seam.OutcomeApplied || len(close.Results) != 1 {
					t.Errorf("the close's results = %+v, want api/database applied alone", close.Results)
				}
			})
		})
	}
}

// 4.6.4: a plan applies nothing, so a unit whose plan Terragrunt can't say
// ended reads not reached as the run ended, never unknown.
func TestAUnitWhosePlanCantSayHowItEndedIsNotReached(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(cache), tgUnit(stream)})
		w.tg.QueuePlan(terragrunttest.Run{
			Plans:   plans{cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")})},
			Results: succeeded(cache),
			Left:    true,
		})

		close := w.finish(w.start())

		want := seam.Result{Unit: stream, Outcome: seam.OutcomeNotReached, Round: 1, Unreached: seam.StateFailed}
		if r := resultFor(t, close, stream); !reflect.DeepEqual(r, want) || close.End != seam.StateFailed {
			t.Errorf("the close = %s with data/stream %+v, want failed with %+v", close.End, r, want)
		}
	})
}

// cancellingLogins lands a person's cancel on the world's run as the cloud
// is asked whose credentials the apply holds, then answers.
type cancellingLogins struct {
	*world
}

func (c cancellingLogins) Identity(ctx context.Context, creds cloud.Credentials) (cloud.Identity, error) {
	if _, err := c.run.Cancel(ctx, seam.ByYou, seam.ViaTerminal); err != nil {
		return cloud.Identity{}, err
	}
	return c.cloud.Identity(ctx, creds)
}

// 4.8: a cancel outranks every end, errors included: one landing while the
// guard checks, which then refuses, closes the run cancelled, nothing
// applied, the unit held back with the guard's mismatch, which Run still
// gives.
func TestACancelOutranksTheGuardsRefusal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, allowed, guarded)
		w.reachOther()
		w.engine.Logins = cancellingLogins{w}

		err := <-w.start()

		if _, ok := errors.AsType[*cloud.AccountMismatchError](err); !ok {
			t.Errorf("Run() error = %v, want the guard's mismatch", err)
		}
		st := w.state()
		if st.Finished == nil || st.Finished.End != seam.StateCancelled || len(w.tg.Applied()) != 0 {
			t.Fatalf("the run is %s after %d applies, want closed cancelled with none", st.State, len(w.tg.Applied()))
		}
		want := seam.Result{
			Unit: database, Outcome: seam.OutcomeNotReached, Round: 1, Unreached: seam.StateCancelled,
			Mismatch: &seam.AccountMismatch{Expected: prodAccount, Found: otherAccount, Profile: applyProfile},
		}
		if r := resultFor(t, *st.Finished, database); !reflect.DeepEqual(r, want) {
			t.Errorf("api/database's result = %+v, want %+v", r, want)
		}
	})
}

// stoppingAsItExits is Terragrunt whose command exits by itself just as
// the run's process begins to stop.
type stoppingAsItExits struct {
	*terragrunttest.Fake
	stop    context.CancelFunc
	command string
}

func (s stoppingAsItExits) Plan(ctx context.Context, in terragrunt.PlanInput) (terragrunt.Outcome, error) {
	o, err := s.Fake.Plan(ctx, in)
	if s.command == "plan" {
		s.stop()
	}
	return o, err
}

func (s stoppingAsItExits) Apply(ctx context.Context, in terragrunt.ApplyInput) (terragrunt.Outcome, error) {
	o, err := s.Fake.Apply(ctx, in)
	if s.command == "apply" {
		s.stop()
	}
	return o, err
}

// busyAsItReturns is Terragrunt whose apply, as it returns, sees another
// process take the run's record, and hands held what lets it go.
type busyAsItReturns struct {
	engine.Terragrunt
	w    *world
	held chan<- func()
}

func (b busyAsItReturns) Apply(ctx context.Context, in terragrunt.ApplyInput) (terragrunt.Outcome, error) {
	o, err := b.Terragrunt.Apply(ctx, in)
	b.held <- b.w.holdRecord()
	return o, err
}

// interruptSaid is what OpenTofu writes as an interrupt reaches it.
const interruptSaid = "Interrupt received."

// saysAsItsInterrupted are the lines OpenTofu writes of api/database as an
// interrupt reaches it.
func saysAsItsInterrupted() []terragrunt.Event {
	return []terragrunt.Event{tofuSaid(database, "apply", interruptSaid)}
}

// wrote reports whether the run's record holds line of the tools' output.
func wrote(w *world, line string) bool {
	return slices.ContainsFunc(events[seam.UnitOutput](w), func(o seam.UnitOutput) bool { return o.Line == line })
}

// 4.6.6: a process stopping mid-apply whose units Terragrunt reports
// nothing to write of, as one it interrupted before any said how it went,
// still writes the round's finish and the run's close once another process
// lets the record go: the run fails, stopped while applying, each unit
// unknown, as it may have applied.
func TestAProcessStoppingWithNothingOfItsUnitsToWriteStillFinishesItsRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})}, Results: succeeded(database)})
		w.tg.QueueApply(terragrunttest.Run{Hold: make(chan struct{})})
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		done := w.startIn(ctx)
		settle(time.Second)
		w.approve()
		settle(time.Second)

		release := w.holdRecord()
		stop()
		settle(time.Second)
		release()
		err := <-done

		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run() error = %v, want the context's", err)
		}
		st := w.state()
		if st.Finished == nil || st.Finished.End != seam.StateFailed || st.Finished.StoppedWhile != seam.StateApplying || len(events[seam.RoundFinished](w)) != 1 {
			t.Fatalf("the run is %s, closed %+v, want closed failed, stopped while applying, its round finished", st.State, st.Finished)
		}
		if r := resultFor(t, *st.Finished, database); r.Outcome != seam.OutcomeUnknown {
			t.Errorf("api/database's result = %+v, want unknown", r)
		}
	})
}

// busy is when another process holds the run's record as the run's process
// stops: never, from the stop, or as Terragrunt's apply returns.
type busy int

const (
	neverBusy busy = iota
	busyFromTheStop
	busyAsTerragruntReturns
)

// 4.6.6: the run's process stopping once an apply's Terragrunt has been
// started writes what Terragrunt reported once it has exited, so every
// unit that applied is kept, waiting a moment for the record where another
// process holds it, and closes the run. Its grace runs from the stop or
// Terragrunt's exit, whichever is later, so a Terragrunt winding down
// takes none of it. Where the stop interrupted Terragrunt, the run fails,
// its close saying it stopped while applying, and Run gives the context's
// error. Where Terragrunt reached its end by itself, as the stop landed or
// just before, the run comes to its end, done, and the stop cut nothing
// short. What OpenTofu writes as Terragrunt passes the interrupt on is kept
// too, even where it comes past the 5s a line's write waits on the record,
// which is free by then.
func TestAProcessStoppingMidApplyKeepsWhatApplied(t *testing.T) {
	tests := []struct {
		name      string
		asItExits bool
		// windDown is how long an interrupted Terragrunt takes to exit.
		windDown     time.Duration
		busy         busy
		want         seam.State
		stoppedWhile seam.State
	}{
		{"interrupting Terragrunt", false, 0, neverBusy, seam.StateFailed, seam.StateApplying},
		{"the record busy as it interrupts Terragrunt", false, 0, busyFromTheStop, seam.StateFailed, seam.StateApplying},
		{"interrupting Terragrunt, which takes 15s to exit, the record busy as it does", false, 15 * time.Second, busyAsTerragruntReturns, seam.StateFailed, seam.StateApplying},
		{"as Terragrunt exits by itself", true, 0, neverBusy, seam.StateDone, ""},
		{"just after Terragrunt exits by itself, the record busy", true, 0, busyAsTerragruntReturns, seam.StateDone, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache)})
				w.tg.QueuePlan(terragrunttest.Run{
					Plans:   plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")}), cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")})},
					Results: succeeded(database, cache),
				})
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				if tt.asItExits {
					w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database, cache)})
					w.engine.Terragrunt = stoppingAsItExits{Fake: w.tg, stop: stop, command: "apply"}
				} else {
					w.tg.QueueApply(terragrunttest.Run{
						Hold: make(chan struct{}), WindDown: tt.windDown, Interrupted: saysAsItsInterrupted(), Results: succeeded(database, cache),
					})
				}
				held := make(chan func(), 1)
				if tt.busy == busyAsTerragruntReturns {
					w.engine.Terragrunt = busyAsItReturns{Terragrunt: w.engine.Terragrunt, w: w, held: held}
				}
				done := w.startIn(ctx)
				settle(time.Second)
				w.approve()
				settle(time.Second)

				release := func() {}
				if tt.busy == busyFromTheStop {
					release = w.holdRecord()
				}
				stop()
				if tt.busy == busyAsTerragruntReturns {
					release = <-held
				}
				settle(time.Second)
				release()
				err := <-done

				if errors.Is(err, context.Canceled) != (tt.stoppedWhile != "") {
					t.Errorf("Run() error = %v, want the context's only where the stop cut the run short", err)
				}
				st := w.state()
				if st.Finished == nil || st.Finished.End != tt.want || st.Finished.StoppedWhile != tt.stoppedWhile || len(events[seam.RoundFinished](w)) != 1 {
					t.Fatalf("the run is %s, closed %+v, want closed %s by its own process, stopped while %q, its round finished", st.State, st.Finished, tt.want, tt.stoppedWhile)
				}
				for _, u := range []unit.Path{database, cache} {
					if r := resultFor(t, *st.Finished, u); r.Outcome != seam.OutcomeApplied {
						t.Errorf("%s's result = %+v, want applied, as Terragrunt reported", u, r)
					}
				}
				if n := len(events[seam.UnitApplied](w)); n != 2 {
					t.Errorf("%d units' applies written, want both", n)
				}
				said := wrote(w, interruptSaid)
				if !tt.asItExits && !said {
					t.Errorf("what OpenTofu wrote as it was interrupted is lost, want it kept")
				}
			})
		})
	}
}

// stoppingLogins stops the run's process as the cloud is asked whose
// credentials a profile holds for the nth time, which ends that call with
// answer, or with the context where answer is nil, as the cloud's client
// ends it.
type stoppingLogins struct {
	*world
	stop   context.CancelFunc
	n      int
	asked  *int
	answer error
}

func (s stoppingLogins) Identity(ctx context.Context, creds cloud.Credentials) (cloud.Identity, error) {
	if *s.asked++; *s.asked == s.n {
		s.stop()
		if s.answer != nil {
			return cloud.Identity{}, s.answer
		}
		return cloud.Identity{}, ctx.Err()
	}
	return s.cloud.Identity(ctx, creds)
}

// errOutOfReach is the cloud's answer where it can't be reached.
var errOutOfReach = errors.New("the cloud is out of reach")

// 4.6.6: a process stopping in a later round, once an earlier round has
// applied, closes the run itself, so what applied is kept: failed, its
// close saying what the run was doing as the stop cut it short, whether
// planning, asking, or checking the apply profile's login or the account
// guard once approved, though the cloud answered the guard as the stop
// landed. Run gives the context's error. What OpenTofu writes as the stop
// interrupts its plan is kept, though another process holds the record a
// moment as it does.
func TestAProcessStoppingInALaterRoundClosesTheRunSayingWhatItWasDoing(t *testing.T) {
	tests := []struct {
		name string
		opts []option
		// held is whether round 2's plan holds; logins, the time the stop
		// lands as the cloud is asked, 0 for none: each round asks it of
		// the apply profile's login, then for the account guard. answer is
		// what that call then gives, the context's end where nil.
		held   bool
		logins int
		answer error
		// approve is whether round 2's question is approved.
		approve      bool
		stoppedWhile seam.State
	}{
		{name: "planning", held: true, stoppedWhile: seam.StatePlanning},
		{name: "asking", stoppedWhile: seam.StateWaiting},
		{name: "checking the apply profile's login", logins: 2, approve: true, stoppedWhile: seam.StateApplying},
		{name: "checking the account guard", opts: []option{guarded}, logins: 4, approve: true, stoppedWhile: seam.StateApplying},
		{
			name: "checking the account guard, the cloud answering as the stop lands", opts: []option{guarded}, logins: 4, answer: errOutOfReach,
			approve: true, stoppedWhile: seam.StateApplying,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(stream), tgUnit(etl, stream)}, tt.opts...)
				w.tg.QueuePlan(terragrunttest.Run{
					Events:  []terragrunt.Event{mockRead(etl, stream)},
					Plans:   plans{stream: planJSON(t, []resourceChange{add("aws_kinesis_stream.events")}), etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})},
					Results: succeeded(stream, etl),
				})
				w.tg.QueueApply(terragrunttest.Run{Results: succeeded(stream)})
				round2 := terragrunttest.Run{Plans: plans{etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})}, Results: succeeded(etl)}
				if tt.held {
					round2.Hold, round2.Interrupted = make(chan struct{}), []terragrunt.Event{tofuSaid(etl, "plan", interruptSaid)}
				}
				w.tg.QueuePlan(round2)
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				if tt.logins > 0 {
					w.engine.Logins = stoppingLogins{world: w, stop: stop, n: tt.logins, asked: new(int), answer: tt.answer}
				}
				done := w.startIn(ctx)
				settle(time.Second)
				w.approve()
				settle(time.Second)

				if tt.approve {
					w.approve()
				}
				release := func() {}
				if tt.held {
					release = w.holdRecord()
				}
				if tt.logins == 0 {
					stop()
				}
				settle(time.Second)
				release()
				err := <-done

				if !errors.Is(err, context.Canceled) {
					t.Errorf("Run() error = %v, want the context's", err)
				}
				st := w.state()
				if st.Finished == nil || st.Finished.End != seam.StateFailed || st.Finished.StoppedWhile != tt.stoppedWhile || st.Finished.Round != 2 {
					t.Fatalf("the run is %s, closed %+v, want closed failed in round 2, stopped while %s", st.State, st.Finished, tt.stoppedWhile)
				}
				if r := resultFor(t, *st.Finished, stream); r.Outcome != seam.OutcomeApplied {
					t.Errorf("data/stream's result = %+v, want applied", r)
				}
				said := wrote(w, interruptSaid)
				if tt.held && !said {
					t.Errorf("what OpenTofu wrote as its plan was interrupted is lost, want it kept")
				}
			})
		})
	}
}

// A process stopping before the run has handed any apply to Terragrunt
// leaves the run to the record, which closes it once the process has gone
// (4.6.6), whatever reports the stop: here the account guard, its cloud
// call ended with the context.
func TestAProcessStoppingAsTheGuardChecksLeavesTheRunToTheRecord(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, allowed, guarded)
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		w.engine.Logins = stoppingLogins{world: w, stop: stop, n: 1, asked: new(int)}

		err := <-w.startIn(ctx)

		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run() error = %v, want the context's", err)
		}
		if st := w.state(); st.Finished != nil || len(w.tg.Applied()) != 0 {
			t.Errorf("the run is %s, closed %+v, after %d applies, want it left unclosed, nothing applied", st.State, st.Finished, len(w.tg.Applied()))
		}
	})
}

// 4.5.3, 4.6.6: a process stopping as an apply ends with a unit sent on to
// the next round, its saved plan stale, begins no next round: the round's
// finish waits for none, so the record stays in the round the close says,
// and the run fails, stopped while applying, whether the stop interrupted
// Terragrunt or Terragrunt exited by itself as it landed. The unit waiting
// reads not reached in the round it waited for, which the run's rounds
// count, with no plan's count, its stale plan none to give; what applied is
// kept, and Run gives the context's error.
func TestAProcessStoppingWithAUnitWaitingBeginsNoNextRound(t *testing.T) {
	for _, asItExits := range []bool{false, true} {
		name := "interrupting Terragrunt"
		if asItExits {
			name = "as Terragrunt exits by itself"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache)})
				w.tg.QueuePlan(terragrunttest.Run{
					Plans:   plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")}), cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")})},
					Results: succeeded(database, cache),
				})
				apply := terragrunttest.Run{
					Events:  []terragrunt.Event{tofuErr(cache, "apply", "Error: Saved plan is stale")},
					Results: []terragrunt.Result{{Unit: database, Status: terragrunt.StatusSucceeded}, {Unit: cache, Status: terragrunt.StatusFailed}},
				}
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				if asItExits {
					w.engine.Terragrunt = stoppingAsItExits{Fake: w.tg, stop: stop, command: "apply"}
				} else {
					apply.Hold = make(chan struct{})
				}
				w.tg.QueueApply(apply)
				done := w.startIn(ctx)
				settle(time.Second)
				w.approve()
				settle(time.Second)

				stop()
				err := <-done

				if !errors.Is(err, context.Canceled) {
					t.Errorf("Run() error = %v, want the context's", err)
				}
				st := w.state()
				if st.Finished == nil || st.Finished.End != seam.StateFailed || st.Finished.StoppedWhile != seam.StateApplying {
					t.Fatalf("the run is %s, closed %+v, want closed failed, stopped while applying", st.State, st.Finished)
				}
				if st.Round != 1 || st.Finished.Round != 1 || st.Finished.Rounds != 2 || len(w.tg.Planned()) != 1 {
					t.Errorf("the record is in round %d, closed in round %d of %d, after %d plans, want round 1 of 2 both, planned once", st.Round, st.Finished.Round, st.Finished.Rounds, len(w.tg.Planned()))
				}
				if finished := events[seam.RoundFinished](w); len(finished) != 1 || len(finished[0].Waiting) != 0 {
					t.Errorf("the rounds finished = %+v, want round 1's alone, waiting for none", finished)
				}
				want := seam.Result{Unit: cache, Outcome: seam.OutcomeNotReached, Round: 2, Unreached: seam.StateFailed}
				if r := resultFor(t, *st.Finished, cache); !reflect.DeepEqual(r, want) {
					t.Errorf("api/cache's result = %+v, want %+v", r, want)
				}
				if r := resultFor(t, *st.Finished, database); r.Outcome != seam.OutcomeApplied {
					t.Errorf("api/database's result = %+v, want applied", r)
				}
			})
		})
	}
}

// cancellingAsItStops is Terragrunt whose apply, interrupted as the run's
// process stops, sees a person's cancel land before it returns.
type cancellingAsItStops struct {
	*terragrunttest.Fake
	w *world
}

func (c cancellingAsItStops) Apply(ctx context.Context, in terragrunt.ApplyInput) (terragrunt.Outcome, error) {
	o, err := c.Fake.Apply(ctx, in)
	if _, cerr := c.w.run.Cancel(context.WithoutCancel(ctx), seam.ByYou, seam.ViaTerminal); cerr != nil {
		c.w.t.Errorf("Cancel() error = %v", cerr) // on the engine's goroutine, where Fatal can't stop the test
	}
	return o, err
}

// 4.8, 4.6.6: a cancel outranks the run's process stopping: a cancel and a
// stop both landing mid-apply, in either order, close the run cancelled,
// with no word of what it was doing, which only a failed close says. What
// applied is kept, and what the cancel stopped reads cancelled.
func TestACancelAndAStopMidApplyCloseTheRunCancelled(t *testing.T) {
	tests := []struct {
		name       string
		stopsFirst bool
	}{
		{"the cancel first", false},
		{"the stop first", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache)})
				w.tg.QueuePlan(terragrunttest.Run{
					Plans:   plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")}), cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")})},
					Results: succeeded(database, cache),
				})
				w.tg.QueueApply(terragrunttest.Run{
					Hold:    make(chan struct{}),
					Results: []terragrunt.Result{{Unit: database, Status: terragrunt.StatusSucceeded}, {Unit: cache, Status: terragrunt.StatusCancelled}},
				})
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				if tt.stopsFirst {
					w.engine.Terragrunt = cancellingAsItStops{Fake: w.tg, w: w}
				}
				done := w.startIn(ctx)
				settle(time.Second)
				w.approve()
				settle(time.Second)

				if !tt.stopsFirst {
					cancelRun(t, w)
				}
				stop()
				err := <-done

				if tt.stopsFirst && !errors.Is(err, context.Canceled) {
					t.Errorf("Run() error = %v, want the context's, as the stop interrupted Terragrunt", err)
				}
				st := w.state()
				if st.Finished == nil || st.Finished.End != seam.StateCancelled || st.Finished.StoppedWhile != "" {
					t.Fatalf("the run is %s, closed %+v, want closed cancelled, saying nothing of what it was doing", st.State, st.Finished)
				}
				if r := resultFor(t, *st.Finished, database); r.Outcome != seam.OutcomeApplied {
					t.Errorf("api/database's result = %+v, want applied", r)
				}
				if r := resultFor(t, *st.Finished, cache); r.Outcome != seam.OutcomeCancelled {
					t.Errorf("api/cache's result = %+v, want cancelled", r)
				}
			})
		})
	}
}

// holdRecord takes the run's record's lock, as another terrace process does
// while it writes, until release.
func (w *world) holdRecord() (release func()) {
	w.t.Helper()
	f, err := os.OpenFile(filepath.Join(w.run.Dir(), "events.jsonl"), os.O_RDWR, 0)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		w.t.Fatal(err)
	}
	return func() { _ = f.Close() } // closing the file lets the lock go
}

// 4.6.6: a process stopping mid-apply has one grace to write what
// Terragrunt reported and the run's close, however many writes that takes:
// with the record busy past it, Run returns once it runs out, the run left
// for the record to close.
func TestAProcessStoppingMidApplyWritesWithinOneGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache)})
		w.tg.QueuePlan(terragrunttest.Run{
			Plans:   plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")}), cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")})},
			Results: succeeded(database, cache),
		})
		w.tg.QueueApply(terragrunttest.Run{Hold: make(chan struct{}), Results: succeeded(database, cache)})
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		done := w.startIn(ctx)
		settle(time.Second)
		w.approve()
		settle(time.Second)
		release := w.holdRecord()
		defer release()

		stop()
		began := time.Now()
		err := <-done

		if waited := time.Since(began); waited > 5*time.Second {
			t.Errorf("Run() returned %v after the stop began, want within its grace of 5s", waited)
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run() error = %v, want the context's among them", err)
		}
	})
}

// 4.6.6, decision 58: a process stopping mid-apply waits on a record
// another process holds from before the stop, and never lets go, only so
// long. A line OpenTofu writes as it's interrupted is given up on 5s after
// the stop, the run's log keeping it, so it holds back neither
// Terragrunt's exit nor Run, which returns 5s after that. However late
// Terragrunt exits, Run returns at most the runner's grace and 10s after
// the stop.
func TestAProcessStoppingMidApplyWaitsOnAHeldRecordOnlySoLong(t *testing.T) {
	tests := []struct {
		name string
		// says is whether OpenTofu writes a line as it's interrupted;
		// windDown, how long Terragrunt then takes to exit.
		says     bool
		windDown time.Duration
		// within is how long after the stop Run returns at the latest.
		within time.Duration
	}{
		{"a line written as Terragrunt is interrupted", true, 0, 10 * time.Second},
		{"Terragrunt exiting past the runner's grace", false, runner.Grace + 7*time.Second, runner.Grace + 10*time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache)})
				w.tg.QueuePlan(terragrunttest.Run{
					Plans:   plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")}), cache: planJSON(t, []resourceChange{modify("aws_elasticache_cluster.main")})},
					Results: succeeded(database, cache),
				})
				apply := terragrunttest.Run{Hold: make(chan struct{}), WindDown: tt.windDown, Results: succeeded(database, cache)}
				if tt.says {
					apply.Interrupted = saysAsItsInterrupted()
				}
				w.tg.QueueApply(apply)
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				done := w.startIn(ctx)
				settle(time.Second)
				w.approve()
				settle(time.Second)
				release := w.holdRecord()

				stop()
				select {
				case err := <-done:
					if !errors.Is(err, context.Canceled) {
						t.Errorf("Run() error = %v, want the context's among them", err)
					}
				case <-time.After(tt.within + time.Nanosecond):
					release()
					err := <-done
					t.Errorf("Run() still running %v after the stop, the record held, want it returned; it returned %v once the record was let go", tt.within, err)
				}
				release()
			})
		})
	}
}

// exitingAsItStops is Terragrunt that reaches its end by itself as the
// run's process stops, another process taking the run's record then, which
// it hands held what lets go, and hands over its last line after.
type exitingAsItStops struct {
	*terragrunttest.Fake
	w    *world
	stop context.CancelFunc
	held chan<- func()
}

func (e exitingAsItStops) Apply(ctx context.Context, in terragrunt.ApplyInput) (terragrunt.Outcome, error) {
	o, err := e.Fake.Apply(ctx, in)
	e.held <- e.w.holdRecord()
	e.stop()
	in.Events(tofuSaid(database, "apply", "Apply complete! Resources: 0 added, 1 changed, 0 destroyed."))
	return o, err
}

// Decision 58: Terragrunt reaching its end by itself as the run's process
// stops, its last line handed over while another process holds the record
// past the 5s a line's write waits on it, has that line given up on, the
// run's log keeping it, which is no error of Run's: the run comes to its
// end, done, the stop cutting nothing short, and Run gives no error.
func TestALineGivenUpOnAsTheProcessStopsIsNoErrorOfRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})}, Results: succeeded(database)})
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		held := make(chan func(), 1)
		w.engine.Terragrunt = exitingAsItStops{Fake: w.tg, w: w, stop: stop, held: held}
		done := w.startIn(ctx)
		settle(time.Second)
		w.approve()

		release := <-held
		settle(6 * time.Second)
		release()
		err := <-done

		if err != nil {
			t.Errorf("Run() error = %v, want none, the stop cutting nothing short", err)
		}
		if st := w.state(); st.Finished == nil || st.Finished.End != seam.StateDone || st.Finished.StoppedWhile != "" {
			t.Errorf("the run is %s, closed %+v, want closed done, saying nothing of a stop", st.State, st.Finished)
		}
	})
}

// heldAsItSays is Terragrunt whose line said finds another process holding
// the run's record as it's handed over, which lets it go once the run has
// written it, or given it up.
type heldAsItSays struct {
	*terragrunttest.Fake
	w    *world
	said string
}

func (h heldAsItSays) Apply(ctx context.Context, in terragrunt.ApplyInput) (terragrunt.Outcome, error) {
	see := in.Events
	in.Events = func(e terragrunt.Event) {
		if e.Text == h.said {
			release := h.w.holdRecord()
			defer release()
		}
		see(e)
	}
	return h.Fake.Apply(ctx, in)
}

// Decision 58: once a stopping run's process no longer waits on the record
// for Terragrunt's lines, a line given up on as another process held it a
// moment is that line alone: a later line, the record free, is kept.
func TestALineGivenUpOnDropsNoLaterLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const (
			first  = "aws_db_instance.main: Still modifying... [id=db-1, 10s elapsed]"
			second = "aws_db_instance.main: Modifications complete after 12s [id=db-1]"
		)
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})}, Results: succeeded(database)})
		w.tg.QueueApply(terragrunttest.Run{
			Hold: make(chan struct{}), WindDown: 6 * time.Second,
			Interrupted: []terragrunt.Event{tofuSaid(database, "apply", first), tofuSaid(database, "apply", second)},
			Results:     succeeded(database),
		})
		w.engine.Terragrunt = heldAsItSays{Fake: w.tg, w: w, said: first}
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		done := w.startIn(ctx)
		settle(time.Second)
		w.approve()
		settle(time.Second)

		stop()
		err := <-done

		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run() error = %v, want the context's", err)
		}
		if wrote(w, first) || !wrote(w, second) {
			t.Errorf("the record holds the line given up on: %t, the later line: %t; want the later line alone", wrote(w, first), wrote(w, second))
		}
	})
}

// A process stopping as its plan ends goes no further: no summary, no
// question, nothing applied, and the run left for the record to close.
func TestAProcessStoppingAsItsPlanEndsGoesNoFurther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})}, Results: succeeded(database)})
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		w.engine.Terragrunt = stoppingAsItExits{Fake: w.tg, stop: stop, command: "plan"}

		err := <-w.startIn(ctx)

		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run() error = %v, want the context's", err)
		}
		st := w.state()
		if st.Finished != nil || len(events[seam.Summary](w)) != 0 || len(events[seam.ApprovalWaiting](w)) != 0 || len(w.tg.Applied()) != 0 {
			t.Errorf("the run is %s, closed %+v, after %d summaries, %d questions and %d applies, want it left with none",
				st.State, st.Finished, len(events[seam.Summary](w)), len(events[seam.ApprovalWaiting](w)), len(w.tg.Applied()))
		}
	})
}

// atStart is Terragrunt that does something as its command starts, once
// the run has seen it start.
type atStart struct {
	*terragrunttest.Fake
	do func()
}

func (a atStart) Apply(ctx context.Context, in terragrunt.ApplyInput) (terragrunt.Outcome, error) {
	seen := in.OnStart
	in.OnStart = func(p runner.Started) {
		seen(p)
		a.do()
	}
	return a.Fake.Apply(ctx, in)
}

// A process group the run can't record interrupts Terragrunt, as its tools
// would go unseen were the run's process to stop: the run closes with what
// Terragrunt reported, never a success, though every unit reports it
// planned or applied, and Run gives the record's error, whatever ends the
// run, and the log Terragrunt's output was read short from, but never the
// interrupt's as if the run's context had ended. The run's process
// stopping once the run has interrupted Terragrunt cuts nothing short: the
// run failed already.
func TestAToolsGroupThatCantBeRecordedInterruptsTheRun(t *testing.T) {
	tests := []struct {
		name string
		verb config.Verb
		at   func(*world, context.CancelFunc) func()
		want seam.State
	}{
		{"an apply", config.VerbApply, nil, seam.StateFailed},
		{"a plan", config.VerbPlan, nil, seam.StateFailed},
		{"a cancel landing as it starts", config.VerbApply, func(w *world, _ context.CancelFunc) func() {
			return func() {
				if _, err := w.run.Cancel(w.t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
					w.t.Errorf("Cancel() error = %v", err) // on the engine's goroutine, where Fatal can't stop the test
				}
			}
		}, seam.StateCancelled},
		{"the process stopping once the run has interrupted it", config.VerbApply, func(_ *world, stop context.CancelFunc) func() {
			return stop
		}, seam.StateFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, tt.verb, []terragrunt.Unit{tgUnit(database)}, allowed)
				if err := os.Mkdir(filepath.Join(w.run.Dir(), "tools"), 0o700); err != nil {
					t.Fatal(err)
				}
				run := terragrunttest.Run{
					Started: runner.Started{Pid: os.Getpid()}, Hold: make(chan struct{}), Results: succeeded(database),
					Err: fmt.Errorf("read the log: %w", runner.ErrFollowFailed),
				}
				w.tg.QueueApply(run)
				run.Plans = plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})}
				w.tg.QueuePlan(run)
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				if tt.at != nil {
					w.engine.Terragrunt = atStart{Fake: w.tg, do: tt.at(w, stop)}
				}

				var err error
				select {
				case err = <-w.startIn(ctx):
				case <-time.After(time.Hour):
					t.Fatal("Terragrunt ran on with its group unrecorded, want it interrupted")
				}

				if _, ok := errors.AsType[*record.StateError](err); !ok {
					t.Errorf("Run() error = %v, want the record's", err)
				}
				if errors.Is(err, context.Canceled) || !errors.Is(err, runner.ErrFollowFailed) {
					t.Errorf("Run() error = %v, want the log read short, never the context's", err)
				}
				st := w.state()
				if st.Finished == nil || st.Finished.End != tt.want || st.Finished.StoppedWhile != "" {
					t.Fatalf("the run is %s, closed %+v, want closed %s, saying nothing of a stop", st.State, st.Finished, tt.want)
				}
			})
		})
	}
}

// silent is Terragrunt whose apply reports no unit, and no error.
type silent struct {
	*terragrunttest.Fake
}

func (s silent) Apply(ctx context.Context, in terragrunt.ApplyInput) (terragrunt.Outcome, error) {
	o, _ := s.Fake.Apply(ctx, in) // the error is the missing report's, which silent hides
	o.Results = nil
	return o, nil
}

// An apply whose report says nothing of any unit, and gives no error, is
// never a success: the round fails, its units held back.
func TestAnApplyReportingNothingFailsTheRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, allowed)
		w.engine.Terragrunt = silent{w.tg}
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})

		close := w.finish(w.start())

		want := seam.Result{Unit: database, Outcome: seam.OutcomeNotReached, Round: 1, Unreached: seam.StateFailed}
		if r := resultFor(t, close, database); close.End != seam.StateFailed || !reflect.DeepEqual(r, want) {
			t.Errorf("the close = %s with api/database %+v, want failed with %+v", close.End, r, want)
		}
	})
}
