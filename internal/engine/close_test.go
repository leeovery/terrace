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

// stoppingAsItExits is Terragrunt whose apply exits by itself just as the
// run's process begins to stop.
type stoppingAsItExits struct {
	*terragrunttest.Fake
	stop context.CancelFunc
}

func (s stoppingAsItExits) Apply(ctx context.Context, in terragrunt.ApplyInput) (terragrunt.Outcome, error) {
	o, err := s.Fake.Apply(ctx, in)
	s.stop()
	return o, err
}

// 4.6.6: the run's process stopping mid-apply, whether it interrupts
// Terragrunt or Terragrunt exits by itself as it stops, writes what
// Terragrunt reported once it has exited and closes the run failed, so what
// applied is kept, waiting a moment for the record where another process
// holds it; Run's error is the context's.
func TestAProcessStoppingMidApplyKeepsWhatApplied(t *testing.T) {
	tests := []struct {
		name      string
		asItExits bool
		busy      bool
	}{
		{"interrupting Terragrunt", false, false},
		{"as Terragrunt exits by itself", true, false},
		{"the record busy as it stops", false, true},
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
					w.engine.Terragrunt = stoppingAsItExits{Fake: w.tg, stop: stop}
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
				if st.Finished == nil || st.Finished.End != seam.StateFailed || st.Finished.StoppedWhile != "" || len(events[seam.RoundFinished](w)) != 1 {
					t.Fatalf("the run is %s, closed %+v, want closed failed by its own process, its round finished", st.State, st.Finished)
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

// A process group the run can't record interrupts Terragrunt, as its tools
// would go unseen were the run's process to stop: the run closes failed
// with what Terragrunt reported, and Run gives the record's error.
func TestAToolsGroupThatCantBeRecordedInterruptsTheRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, allowed)
		if err := os.Mkdir(filepath.Join(w.run.Dir(), "tools"), 0o700); err != nil {
			t.Fatal(err)
		}
		w.tg.QueueApply(terragrunttest.Run{
			Started: runner.Started{Pid: os.Getpid()},
			Hold:    make(chan struct{}),
			Results: []terragrunt.Result{{Unit: database, Status: terragrunt.StatusUnknown}},
		})

		var err error
		select {
		case err = <-w.start():
		case <-time.After(time.Hour):
			t.Fatal("Terragrunt ran on with its group unrecorded, want it interrupted")
		}

		if _, ok := errors.AsType[*record.StateError](err); !ok {
			t.Errorf("Run() error = %v, want the record's", err)
		}
		st := w.state()
		if st.Finished == nil || st.Finished.End != seam.StateFailed {
			t.Fatalf("the run is %s, want closed failed", st.State)
		}
		if r := resultFor(t, *st.Finished, database); r.Outcome != seam.OutcomeUnknown {
			t.Errorf("api/database's result = %+v, want unknown, as Terragrunt reported", r)
		}
	})
}
