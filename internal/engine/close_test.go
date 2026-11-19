package engine_test

import (
	"cmp"
	"context"
	"errors"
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
// its units in the close, not reached as the run ended, in that round:
// rejected, expired or cancelled at its question, or its plan failing
// beyond its units. Every other unit is in the close once.
func TestARoundEndingBeforeItsApplyListsItsUnitsNotReached(t *testing.T) {
	planned := func(t *testing.T) terragrunttest.Run {
		t.Helper()
		return terragrunttest.Run{Plans: plans{etl: planJSON(t, []resourceChange{add("aws_glue_job.etl")})}, Results: succeeded(etl)}
	}
	tests := []struct {
		name   string
		round2 func(*testing.T) terragrunttest.Run
		end    func(*testing.T, *world)
		want   seam.State
	}{
		{"rejected at its question", planned, func(t *testing.T, w *world) {
			t.Helper()
			if _, err := w.run.Reject(t.Context(), w.state().Question, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
		}, seam.StateRejected},
		{"expired at its question", planned, func(*testing.T, *world) {}, seam.StateExpired},
		{"cancelled at its question", planned, cancelRun, seam.StateCancelled},
		{"its plan failing beyond its units", func(t *testing.T) terragrunttest.Run {
			t.Helper()
			r := planned(t)
			r.Err = errExit
			return r
		}, func(*testing.T, *world) {}, seam.StateFailed},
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
				want := seam.Result{Unit: etl, Outcome: seam.OutcomeNotReached, Round: 2, Unreached: tt.want}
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
		want := seam.Result{Unit: database, Outcome: seam.OutcomeNotReached, Round: 1, Unreached: seam.StateFailed}
		if r := resultFor(t, *st.Finished, database); !reflect.DeepEqual(r, want) {
			t.Errorf("api/database's result = %+v, want %+v", r, want)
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

// 4.6.6: the run's process stopping mid-apply writes what Terragrunt
// reported once it has exited, so what applied is kept, waiting a moment
// for the record where another process holds it, and closes the run:
// failed where it interrupted Terragrunt, its close saying it stopped while
// applying, but done where Terragrunt exited by itself as it stopped and
// the run came to its end. Run's error is the context's.
func TestAProcessStoppingMidApplyKeepsWhatApplied(t *testing.T) {
	tests := []struct {
		name         string
		asItExits    bool
		busy         bool
		want         seam.State
		stoppedWhile seam.State
	}{
		{"interrupting Terragrunt", false, false, seam.StateFailed, seam.StateApplying},
		{"as Terragrunt exits by itself", true, false, seam.StateDone, ""},
		{"the record busy as it stops", false, true, seam.StateFailed, seam.StateApplying},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
				w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})}, Results: succeeded(database)})
				ctx, stop := context.WithCancel(t.Context())
				defer stop()
				if tt.asItExits {
					w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})
					w.engine.Terragrunt = stoppingAsItExits{Fake: w.tg, stop: stop, command: "apply"}
				} else {
					w.tg.QueueApply(terragrunttest.Run{Hold: make(chan struct{}), Results: succeeded(database)})
				}
				done := w.startIn(ctx)
				settle(time.Second)
				w.approve()
				settle(time.Second)

				release := func() {}
				if tt.busy {
					release = w.holdRecord()
				}
				stop()
				settle(time.Second)
				release()
				err := <-done

				if !errors.Is(err, context.Canceled) {
					t.Errorf("Run() error = %v, want the context's", err)
				}
				st := w.state()
				if st.Finished == nil || st.Finished.End != tt.want || st.Finished.StoppedWhile != tt.stoppedWhile || len(events[seam.RoundFinished](w)) != 1 {
					t.Fatalf("the run is %s, closed %+v, want closed %s by its own process, stopped while %q, its round finished", st.State, st.Finished, tt.want, tt.stoppedWhile)
				}
				if r := resultFor(t, *st.Finished, database); r.Outcome != seam.OutcomeApplied || len(events[seam.UnitApplied](w)) != 1 {
					t.Errorf("api/database's result = %+v, want applied, as Terragrunt reported", r)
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
// run, but never the interrupt's as if the run's context had ended.
func TestAToolsGroupThatCantBeRecordedInterruptsTheRun(t *testing.T) {
	tests := []struct {
		name         string
		verb         config.Verb
		at           func(*world, context.CancelFunc) func()
		want         seam.State
		stoppedWhile seam.State
	}{
		{"an apply", config.VerbApply, nil, seam.StateFailed, ""},
		{"a plan", config.VerbPlan, nil, seam.StateFailed, ""},
		{"a cancel landing as it starts", config.VerbApply, func(w *world, _ context.CancelFunc) func() {
			return func() {
				if _, err := w.run.Cancel(w.t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
					w.t.Errorf("Cancel() error = %v", err) // on the engine's goroutine, where Fatal can't stop the test
				}
			}
		}, seam.StateCancelled, ""},
		{"the process stopping as it starts", config.VerbApply, func(_ *world, stop context.CancelFunc) func() {
			return stop
		}, seam.StateFailed, seam.StateApplying},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, tt.verb, []terragrunt.Unit{tgUnit(database)}, allowed)
				if err := os.Mkdir(filepath.Join(w.run.Dir(), "tools"), 0o700); err != nil {
					t.Fatal(err)
				}
				run := terragrunttest.Run{Started: runner.Started{Pid: os.Getpid()}, Hold: make(chan struct{}), Results: succeeded(database)}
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
				if stopped := tt.stoppedWhile != ""; errors.Is(err, context.Canceled) != stopped {
					t.Errorf("Run() error = %v, want the context's only where the process stopped", err)
				}
				st := w.state()
				if st.Finished == nil || st.Finished.End != tt.want || st.Finished.StoppedWhile != tt.stoppedWhile {
					t.Fatalf("the run is %s, closed %+v, want closed %s, stopped while %q", st.State, st.Finished, tt.want, tt.stoppedWhile)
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
