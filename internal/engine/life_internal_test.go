package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// offered is a plan of api/database whose offer stands, and the life of
// it as its engine last read it.
func offered(t *testing.T) (*record.Run, *life) {
	t.Helper()
	run := startedOf(t, config.VerbPlan)
	_, st, err := run.Append(t.Context(), seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if st.State != seam.StatePlanned {
		t.Fatalf("the plan is %s, want its offer standing", st.State)
	}
	spec := Spec{Units: []terragrunt.Unit{{Path: st.Units[0].Path}}}
	return run, &life{run: run, st: st, spec: spec, round: 1, rounds: 1, unchanged: map[unit.Path]bool{}}
}

// 4.8.4, 4.9.1: a close the record refuses for a run its engine last read
// with its offer standing, the offer since taken and the run cancelled,
// closes as the record holds the run: an apply, each unit in its close,
// not reached, and running it again as an apply.
func TestARefusedCloseTakesTheOfferTheRecordHolds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run, l := offered(t)
		if _, err := run.Approve(t.Context(), l.st.Question, seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		if _, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}

		if err := l.recordClose(t.Context(), seam.StateDone); err != nil {
			t.Fatal(err)
		}

		st, err := run.State(t.Context())
		if err != nil || st.Finished == nil || st.Finished.End != seam.StateCancelled {
			t.Fatalf("the run's close = %+v, %v, want cancelled", st.Finished, err)
		}
		database := st.Units[0].Path
		want := []seam.Result{{Unit: database, Outcome: seam.OutcomeNotReached, Round: 1, Unreached: seam.StateCancelled}}
		if !reflect.DeepEqual(st.Finished.Results, want) {
			t.Errorf("the close's results = %+v, want %+v", st.Finished.Results, want)
		}
		again := seam.Step{Kind: seam.StepKindAgain, Command: "terrace apply " + database.String()}
		if !slices.Contains(st.Finished.Next, again) {
			t.Errorf("the close's next steps = %+v, want %+v", st.Finished.Next, again)
		}
	})
}

// The run the engine last read is one read whole: a record that can't be
// read in full, which gives no error to the run's own process, leaves it
// as it was, so a plan whose offer stands still reads as a plan, and its
// steps as one's.
func TestTheRunTheEngineReadIsOneReadWhole(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run, l := offered(t)
		want := []seam.Step{{Kind: seam.StepKindPlan, Command: "terrace plan " + l.st.Target.String()}}
		events := filepath.Join(run.Dir(), "events.jsonl")
		if err := os.Chmod(events, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(events, 0o600) })

		st, err := l.state(t.Context())

		if err != nil || st.Unreadable == nil {
			t.Fatalf("state() of a record closed to its user = %+v, %v; want it unreadable, with no error", st, err)
		}
		if l.st.Verb != config.VerbPlan || l.isApply() {
			t.Errorf("the run the engine last read is a %q, applying %t; want the plan, as last read whole", l.st.Verb, l.isApply())
		}
		if got := l.next(seam.StateExpired); !slices.Equal(got, want) {
			t.Errorf("next(expired) = %+v, want %+v", got, want)
		}
	})
}

// An event took only where the record gives its entry, as note takes it:
// then any error beside it is the run's to give, and the event stands.
// Where it gives none, the events it recorded first whose aftermath
// failed, as an expiry's, are the run's to give, and the refusal or
// failure beside them is what the event met, once each: the state
// folder's failing, where the record held the whole as one, stays on
// each. A failed aftermath with nothing beside it makes no event taken.
func TestAnEventTookOnlyWhereTheRecordGivesItsEntry(t *testing.T) {
	note := seam.Entry{Event: seam.NoteAttached{Text: "checked"}}
	refused := &record.RefusedError{Event: seam.TypeRunFinished, Run: record.RunState{State: seam.StateExpired}}
	expiry := &record.RecordedError{Entry: seam.Entry{Event: seam.Answered{Answer: seam.AnswerExpired}}, Err: errors.New("no space left on device")}
	lost := errors.New("write events.jsonl: input/output error")
	closed := &record.StateError{Err: fmt.Errorf("close events.jsonl: %w", syscall.EIO)}
	tests := []struct {
		name    string
		entry   seam.Entry
		err     error
		want    error
		trouble error
		state   bool
	}{
		{"recorded, its aftermath failing", note, &record.RecordedError{Entry: note, Err: lost}, nil, lost, false},
		{"recorded, its journal failing to close", note, closed, nil, closed, true},
		{"refused", seam.Entry{}, errors.Join(refused), refused, nil, false},
		{"refused beside an expiry's failed aftermath", seam.Entry{}, errors.Join(refused, errors.Join(expiry)), refused, expiry, false},
		{"refused beside an expiry's failed aftermath, the state folder failing", seam.Entry{},
			&record.StateError{Err: errors.Join(errors.Join(refused, errors.Join(expiry)))}, refused, expiry, true},
		{"failing outright beside an expiry's failed aftermath", seam.Entry{}, errors.Join(lost, errors.Join(expiry)), lost, expiry, false},
		{"an expiry's failed aftermath alone", seam.Entry{}, errors.Join(expiry), expiry, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &life{}

			err := l.taken(tt.entry, tt.err)

			if !errors.Is(err, tt.want) || tt.want == nil && err != nil {
				t.Errorf("taken() = %v, want %v", err, tt.want)
			}
			if tt.trouble != nil && errors.Is(err, tt.trouble) {
				t.Errorf("taken() = %v, want %v left to the run's trouble alone", err, tt.trouble)
			}
			if trouble := l.trouble(); !errors.Is(trouble, tt.trouble) || tt.trouble == nil && trouble != nil {
				t.Errorf("the run's trouble = %v, want %v", trouble, tt.trouble)
			}
			_, failed := errors.AsType[*record.StateError](l.trouble())
			if tt.trouble != nil && failed != tt.state {
				t.Errorf("the run's trouble = %v, the state folder failing %t, want %t", l.trouble(), failed, tt.state)
			}
		})
	}
}

// 4.4.4: an apply's start the record refuses, the plan it was to apply
// having lapsed, which the record records expired first, its checkpoint
// failing: the run closes expired, and the expiry's failed aftermath is
// the run's to give, never lost to the refusal.
func TestAnExpirysFailedAftermathBesideARefusalIsTheRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run, l := offered(t)
		if _, err := run.Approve(t.Context(), l.st.Question, seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		if _, err := l.state(t.Context()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Hour)
		if err := os.Chmod(run.Dir(), 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(run.Dir(), 0o700) })

		_, err := l.record(t.Context(), seam.ApplyStarted{Round: 1})

		if end, err := interrupted(err); end != seam.StateExpired || err != nil {
			t.Errorf("interrupted(record(ApplyStarted)) = %q, %v, want the run expired", end, err)
		}
		if _, recorded := errors.AsType[*record.RecordedError](err); recorded {
			t.Errorf("record(ApplyStarted) = %v, want the expiry's aftermath left to the run's trouble alone", err)
		}
		if recorded, ok := errors.AsType[*record.RecordedError](l.trouble()); !ok || recorded.Entry.Event.Type() != seam.TypeAnswered {
			t.Errorf("the run's trouble = %v, want the expiry's failed aftermath", l.trouble())
		}
	})
}

// A close that finds its run ended by another process, as by a person's
// no while the engine failed, closes as the record ended it, beside the
// engine's error: an ended run is never left without its close.
func TestCloseTakesTheEndTheRecordGaveTheRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := rejectedRun(t)
		st, err := run.State(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		l := &life{run: run, st: st, round: 1, rounds: 1, unchanged: map[unit.Path]bool{}}
		lost := errors.New("the record went unreadable")

		err = l.close(t.Context(), t.Context(), seam.StateFailed, lost)

		if !errors.Is(err, lost) {
			t.Errorf("close() error = %v, want the engine's", err)
		}
		if st, _ := run.State(t.Context()); st.Finished == nil || st.Finished.End != seam.StateRejected {
			t.Errorf("the run's close = %+v, want rejected", st.Finished)
		}
	})
}

// A close recorded as the run ends elsewhere, as by a person's no or
// cancel landing after the close read the record, takes the end the record
// came to, a cancel outranking the close's own; one another process wrote
// already stands, and gives no error.
func TestARecordedCloseTakesTheEndAnotherProcessGaveTheRun(t *testing.T) {
	closed := func(t *testing.T) *record.Run {
		t.Helper()
		run := rejectedRun(t)
		if _, _, err := run.Append(t.Context(), seam.RunFinished{End: seam.StateRejected}); err != nil {
			t.Fatal(err)
		}
		return run
	}
	cancelled := func(t *testing.T) *record.Run {
		t.Helper()
		run := startedRun(t)
		if _, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
		return run
	}
	tests := []struct {
		name  string
		run   func(*testing.T) *record.Run
		close seam.State
		want  seam.State
	}{
		{"ended by a person's no", rejectedRun, seam.StateFailed, seam.StateRejected},
		{"closed already", closed, seam.StateFailed, seam.StateRejected},
		{"cancelled, closing done", cancelled, seam.StateDone, seam.StateCancelled},
		{"cancelled, closing failed", cancelled, seam.StateFailed, seam.StateCancelled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := tt.run(t)
				l := &life{run: run, round: 1, rounds: 1, unchanged: map[unit.Path]bool{}}

				err := l.recordClose(t.Context(), tt.close)

				if st, _ := run.State(t.Context()); err != nil || st.Finished == nil || st.Finished.End != tt.want {
					t.Errorf("recordClose(%s) = %v, the run's close %+v, want it closed %s, no error", tt.close, err, st.Finished, tt.want)
				}
			})
		})
	}
}

// 4.6.6: a run whose process stops once the run has handed an apply to
// Terragrunt writes its close on the context that outlives its own,
// waiting a moment for a record another process holds, failed, and gives
// its cause beside it. Where the stop cut the run short, as its cause
// being the stop's says though nothing marked it, the close says what the
// run was doing; where the run failed by itself and the stop came after,
// it says nothing of one. Before any apply, it writes none, leaving the
// run for the record to close.
func TestAStoppingRunsCloseOutlivesItsContext(t *testing.T) {
	failedByItself := errors.New("write the record: no space left on device")
	tests := []struct {
		name                  string
		applyStarted, stopped bool
		cause                 error
		// closed is whether the process closes the run, and stoppedWhile
		// what its close says the run was doing.
		closed       bool
		stoppedWhile seam.State
	}{
		{"cut short once an apply has been handed to Terragrunt", true, true, context.Canceled, true, seam.StatePlanning},
		{"its cause the stop's, though nothing marked it cut short", true, false, fmt.Errorf("check the account guard: %w", context.Canceled), true, seam.StatePlanning},
		{"failed by itself before a stop that cut nothing short", true, false, failedByItself, true, ""},
		{"before any apply", false, true, context.Canceled, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run := startedRun(t)
				st, err := run.State(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				l := &life{run: run, st: st, round: 1, rounds: 1, unchanged: map[unit.Path]bool{}, applyStarted: tt.applyStarted, stopped: tt.stopped}
				ctx, stop := context.WithCancel(t.Context())
				out, _, g := outlive(ctx)
				defer g.release()
				stop()
				held, let := holdRecord(t, run), make(chan struct{})
				go func() {
					defer close(let)
					time.Sleep(time.Second)
					_ = held.Close() // closing the file lets the lock go
				}()
				defer func() { <-let }()

				err = l.close(ctx, out, "", tt.cause)

				if !errors.Is(err, tt.cause) {
					t.Errorf("close() error = %v, want %v", err, tt.cause)
				}
				st, _ = run.State(t.Context())
				switch {
				case !tt.closed && st.Finished != nil:
					t.Errorf("the run's close = %+v, want none", st.Finished)
				case tt.closed && (st.Finished == nil || st.Finished.End != seam.StateFailed || st.Finished.StoppedWhile != tt.stoppedWhile):
					t.Errorf("the run's close = %+v, want failed, stopped while %q", st.Finished, tt.stoppedWhile)
				}
			})
		})
	}
}

// outliving is a context key of the tests' own.
type outliving struct{}

// The context a stopping run writes on keeps its context's values, and
// outlives it by one grace, which begins once the context has ended and
// no Terragrunt runs, whichever is later: Terragrunt winding down as it's
// interrupted holds it back.
func TestOutliveOutlivesItsContextByOneGraceFromTheLaterOfItsEndAndTerragruntsExit(t *testing.T) {
	tests := []struct {
		name string
		// before is what happens before the run's context ends; after, what
		// happens after it, before the grace is to begin.
		before, after func(*grace)
	}{
		{"no Terragrunt running", func(*grace) {}, func(*grace) {}},
		{"Terragrunt winding down", func(g *grace) { g.terragrunt(true) }, func(g *grace) {
			time.Sleep(time.Minute)
			g.terragrunt(false)
		}},
		{"Terragrunt exited before the context ended", func(g *grace) {
			g.terragrunt(true)
			g.terragrunt(false)
		}, func(*grace) {}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, stop := context.WithCancel(context.WithValue(t.Context(), outliving{}, "kept"))
				out, _, g := outlive(ctx)
				defer g.release()
				tt.before(g)

				stop()
				synctest.Wait()
				tt.after(g)
				time.Sleep(stopGrace - time.Nanosecond)
				synctest.Wait()
				alive := out.Err() == nil
				time.Sleep(time.Nanosecond)
				synctest.Wait()

				if !alive || out.Err() == nil || out.Value(outliving{}) != "kept" {
					t.Errorf("out alive %t just before the grace ran out, ended %v after it, its value %v; want alive, then ended, the value kept", alive, out.Err(), out.Value(outliving{}))
				}
			})
		})
	}
}

// The contexts a stopping run writes on end as its grace is released, and
// nothing of the grace begins after that.
func TestOutliveEndsAsItsGraceIsReleased(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		out, lines, g := outlive(ctx)

		g.release()
		g.stopped()
		stop()
		synctest.Wait()

		g.mu.Lock()
		begun := g.timer != nil || g.linesEnd != nil || g.limit != nil
		g.mu.Unlock()
		if out.Err() == nil || lines.Err() == nil || begun {
			t.Errorf("out ended %v, lines %v, once released, a grace begun after: %t; want both ended, none begun", out.Err(), lines.Err(), begun)
		}
	})
}

// Terragrunt hands over its every line before it exits, so the context its
// lines are written on ends 5s after the run's context, Terragrunt running
// or not, and the one a stopping run writes on ends by its limit, the
// runner's grace and 10s after the run's context, however long Terragrunt
// runs.
func TestOutliveEndsItsLinesAfterOneGraceAndItselfByItsLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithCancel(t.Context())
		out, lines, g := outlive(ctx)
		defer g.release()
		g.terragrunt(true)
		began := time.Now()
		stop()
		endsAt := func(name string, c context.Context, d time.Duration) {
			t.Helper()
			time.Sleep(time.Until(began.Add(d)) - time.Nanosecond)
			synctest.Wait()
			alive := c.Err() == nil
			time.Sleep(time.Nanosecond)
			synctest.Wait()
			if !alive || c.Err() == nil {
				t.Errorf("%s alive %t just before %v after the stop, ended %v at it; want alive, then ended", name, alive, d, c.Err())
			}
		}

		endsAt("lines", lines, 5*time.Second)
		endsAt("out", out, runner.Grace+10*time.Second)
	})
}

// Decision 56: every result Terragrunt reported is the run's whether or not
// its event could be written, so the close never reads a unit that applied
// as not reached, and a unit sent on to the next round waits for it, which
// the run's rounds count; the writes' errors come back joined.
func TestAnApplysEveryResultIsTheRunsThoughItsEventCantBeWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startedRun(t)
		holdRecord(t, run)
		ctx, stop := context.WithCancel(t.Context())
		stop()
		database, cache, stream := at(t, "acme-prod/production/api/database"), at(t, "acme-prod/production/api/cache"), at(t, "acme-prod/production/data/stream")
		l := &life{run: run, round: 1, rounds: 1, unchanged: map[unit.Path]bool{}}
		reported := ran{tofu: newTofuLines(), outcome: terragrunt.Outcome{Results: []terragrunt.Result{
			{Unit: database, Status: terragrunt.StatusSucceeded},
			{Unit: cache, Status: terragrunt.StatusFailed},
			{Unit: stream, Status: terragrunt.StatusFailed, Stale: true},
		}}}
		r := &round{n: 1, applies: []terragrunt.Unit{{Path: database}, {Path: cache}, {Path: stream}}}

		_, err := l.finishApply(ctx, ctx, r, reported, savedChanges{})

		if !errors.Is(err, context.Canceled) {
			t.Errorf("finishApply() error = %v, want the writes' errors", err)
		}
		if len(l.results) != 2 || l.results[0].Outcome != seam.OutcomeApplied || l.results[1].Outcome != seam.OutcomeFailed {
			t.Errorf("the run's results = %+v, want api/database applied and api/cache failed", l.results)
		}
		if len(l.pending) != 1 || l.pending[0].Unit != stream || l.rounds != 2 {
			t.Errorf("the run waits on %+v in %d rounds, want data/stream waiting for round 2", l.pending, l.rounds)
		}
	})
}

// 4.6.6: a call to the record that the stop keeps from it, its context
// ended while another process holds the record, marks the run cut short,
// which its close then says; one the record refuses for anything else
// doesn't, though the stop has come.
func TestARecordCallTheStopKeepsOutMarksTheRunCutShort(t *testing.T) {
	tests := []struct {
		name string
		run  func(*testing.T) *record.Run
		want bool
	}{
		{"kept out by the stop", func(t *testing.T) *record.Run {
			t.Helper()
			run := startedRun(t)
			holdRecord(t, run)
			return run
		}, true},
		{"refused, the run ended elsewhere", rejectedRun, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				l := &life{run: tt.run(t)}
				ctx, stop := context.WithCancel(t.Context())
				stop()

				_, err := l.record(ctx, seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: time.Now().Add(time.Hour)})

				if err == nil || l.stopped != tt.want {
					t.Errorf("record() = %v, the run cut short: %t, want an error, cut short: %t", err, l.stopped, tt.want)
				}
			})
		})
	}
}

// errStopped is the context's end that interrupted Terragrunt in the
// internal tests.
var errStopped = errors.New("the run's process stopped")

// 4.6.6: where the run's process stopping interrupted Terragrunt, Run
// gives the stop's error however writing what Terragrunt reported goes:
// its units' results not written, or the round's finish refused, as the
// run ended elsewhere. The stop cut the run short, which its close says.
func TestAStoppedApplysErrorIsRunsWhereItsWritesFail(t *testing.T) {
	tests := []struct {
		name string
		// run is the run, and what writing to it on ctx meets.
		run func(*testing.T) (*record.Run, context.Context)
		// status is how Terragrunt reported api/database.
		status terragrunt.Status
	}{
		{"its results not written", func(t *testing.T) (*record.Run, context.Context) {
			t.Helper()
			run := startedRun(t)
			holdRecord(t, run)
			ctx, stop := context.WithCancel(t.Context())
			stop()
			return run, ctx
		}, terragrunt.StatusSucceeded},
		{"its round's finish refused", func(t *testing.T) (*record.Run, context.Context) {
			t.Helper()
			return rejectedRun(t), t.Context()
		}, terragrunt.StatusUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				run, ctx := tt.run(t)
				database := at(t, "acme-prod/production/api/database")
				l := &life{run: run, round: 1, rounds: 1, unchanged: map[unit.Path]bool{}}
				stopped := ran{tofu: newTofuLines(), stopped: errStopped, outcome: terragrunt.Outcome{
					Signalled: true, Results: []terragrunt.Result{{Unit: database, Status: tt.status}},
				}}
				r := &round{n: 1, applies: []terragrunt.Unit{{Path: database}}}

				_, err := l.finishApply(ctx, ctx, r, stopped, savedChanges{})

				if !errors.Is(err, errStopped) || !l.stopped {
					t.Errorf("finishApply() error = %v, the run cut short: %t; want the stop's error, the run cut short", err, l.stopped)
				}
			})
		})
	}
}

// holdRecord takes run's record's lock, as another terrace process does
// while it writes, and is the file holding it: closing it lets the lock go,
// as the test's end does.
func holdRecord(t *testing.T, run *record.Run) *os.File {
	t.Helper()
	held, err := os.OpenFile(filepath.Join(run.Dir(), "events.jsonl"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	return held
}

// 4.8.2: a cancel that has landed by the time Terragrunt is to start, which
// the run's process has yet to see, starts nothing.
func TestTerragruntStartsNothingOnceACancelHasLanded(t *testing.T) {
	run := startedRun(t)
	if _, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	unseen := &watch{changed: make(chan struct{}, 1), cancelled: make(chan struct{})}
	l := &life{run: run, watch: unseen}
	started := false

	ran, err := l.terragrunt(t.Context(), t.Context(), call{phase: seam.PhaseApply, round: 1}, func(context.Context, terragrunt.RunInput) (terragrunt.Outcome, error) {
		started = true
		return terragrunt.Outcome{}, nil
	})

	if err != nil || started || !ran.cancelled {
		t.Errorf("terragrunt() = cancelled %t, %v, started: %t, want it cancelled, nothing started", ran.cancelled, err, started)
	}
}

// rejectedRun is a run a person has rejected, its close unwritten.
func rejectedRun(t *testing.T) *record.Run {
	t.Helper()
	run := startedRun(t)
	_, st, err := run.Append(t.Context(), seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run.Reject(t.Context(), st.Question, seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	return run
}

// startedRun is an apply of api/database, freshly started.
func startedRun(t *testing.T) *record.Run {
	t.Helper()
	return startedOf(t, config.VerbApply)
}

// startedOf is a run of verb over api/database, freshly started, its lease
// held here, as its process holds it.
func startedOf(t *testing.T, verb config.Verb) *record.Run {
	t.Helper()
	store, err := record.Open(record.Config{
		Dir:               t.TempDir(),
		Identity:          repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()},
		Host:              seam.Host{Name: "build-01", Boot: "8b3c6a1e-2f4d-4e5a-9c7b-1d2e3f4a5b6c"},
		LongestPlanExpiry: config.DefaultPlanExpiry,
	})
	if err != nil {
		t.Fatal(err)
	}
	database, err := unit.ParsePath("acme-prod/production/api/database")
	if err != nil {
		t.Fatal(err)
	}
	run, lease, err := store.Start(t.Context(), seam.RunStarted{
		Verb: verb, Target: database, By: seam.ByAgent, Tier: "production",
		Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelHuman},
		Units:  []seam.Unit{{Path: database, Name: database.String()}}, Count: 1,
	}, record.Facts{Root: t.TempDir()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	return run
}

// interruptedShortError is both an interrupt's error and a log read short,
// and wraps neither, so neither can be told apart.
type interruptedShortError struct{}

func (interruptedShortError) Error() string { return "interrupted, its log read short" }

func (interruptedShortError) Is(target error) bool {
	return target == context.Canceled || target == runner.ErrFollowFailed
}

// An interrupted Terragrunt's error is Run's only for what it says beyond
// the interrupt: its log read short, or its report unreadable, those
// branches alone, however deep the interrupt's own error, its context's
// end, is joined to them, led by the words of what wraps them, where those
// lead what they wrap. The interrupt alone says nothing the run's end
// doesn't, nor does what can't be told apart from it.
func TestBeyondInterruptKeepsWhatTheInterruptDoesntSay(t *testing.T) {
	short := fmt.Errorf("%w: read the output: %w", runner.ErrFollowFailed, io.ErrUnexpectedEOF)
	unreadable := fmt.Errorf("read terragrunt's report: %w", &terragrunt.FolderError{Err: fs.ErrPermission})
	ran := func(errs ...error) error { return fmt.Errorf("terragrunt run in /acme: %w", errors.Join(errs...)) }
	const in = "terragrunt run in /acme: "
	tests := []struct {
		name string
		err  error
		// kept are what Run must give of it, and said its words.
		kept []error
		said string
	}{
		{"the interrupt alone", ran(context.Canceled), nil, ""},
		{"its log read short", ran(context.Canceled, short), []error{short}, in + short.Error()},
		{"its report unreadable", ran(context.Canceled, unreadable), []error{unreadable}, in + unreadable.Error()},
		{"both, the interrupt joined deeper", ran(errors.Join(context.Canceled, short), unreadable), []error{short, unreadable}, in + short.Error() + "\n" + unreadable.Error()},
		{"its log read short, its context past its deadline", ran(context.DeadlineExceeded, short), []error{short}, in + short.Error()},
		{"wrapped in words that follow it", fmt.Errorf("%w, as terragrunt ran in /acme", errors.Join(context.Canceled, short)), []error{short}, short.Error()},
		{"the interrupt and its log read short, one error wrapping nothing", interruptedShortError{}, nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := beyondInterrupt(tt.err)

			if (got != nil) != (len(tt.kept) > 0) || errors.Is(got, context.Canceled) || errors.Is(got, context.DeadlineExceeded) {
				t.Errorf("beyondInterrupt(%v) = %v, want %v alone", tt.err, got, tt.kept)
			}
			if got != nil && got.Error() != tt.said {
				t.Errorf("beyondInterrupt(%v) says %q, want %q", tt.err, got, tt.said)
			}
			for _, k := range tt.kept {
				if !errors.Is(got, k) {
					t.Errorf("beyondInterrupt(%v) = %v, want it to keep %v", tt.err, got, k)
				}
			}
		})
	}
}
