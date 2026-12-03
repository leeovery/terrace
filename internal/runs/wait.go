package runs

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
)

// Wait follows run until it ends or waits for a person at a question it
// wasn't at when Wait began: the click, or a plan's offer standing (9.2.3,
// 9.2.7). It never returns for the sign-in, which only the person gives
// (9.2.4), nor for a click already landed and held for a login (4.4.7),
// and returns at once on a run that has ended (9.2.5). It's the run as it
// stood then; where ctx ends first, ctx's error. A run whose record this
// terrace can't read in full can't be followed: its error is the record's
// *record.UnreadableError, at once.
func Wait(ctx context.Context, run *record.Run) (record.RunState, error) {
	from, err := State(ctx, run)
	if err == nil {
		err = from.Unreadable
	}
	if err != nil || closed(from) {
		return from, err
	}
	return until(ctx, run, func(st record.RunState) bool {
		return st.State.Ended() || st.AwaitsApproval() && st.Question != from.Question
	}, nil)
}

// interruptEvery is how often a cancel that follows a running run to its
// close tries to send its Terragrunt the interrupt itself, until it has:
// the run's process may die after the cancel lands, before it passes the
// interrupt on.
const interruptEvery = time.Second

// PartFinishing is a cancelled run's running units finishing, its count
// how many still run, as Cancel tells it.
const PartFinishing progress.Part = "finishing"

// Cancel lands a cancel on run, by by, and follows it until it closes: at
// once for a run that waits on a person, and once its Terragrunt, its
// interrupt passed on, has exited for one that runs (4.8.3, 4.8.9),
// telling tell how many of its units still run as that changes
// (PartFinishing). A run already cancelling is followed to its close as
// well. On a run that has ended, its error is the
// *record.NotWaitingError the record refuses it with, and on one whose
// record this terrace can't read in full, the *record.UnreadableError.
func Cancel(ctx context.Context, run *record.Run, by seam.By, tell progress.Tell) (record.RunState, error) {
	st, err := standing(run.Cancel(ctx, by, seam.ViaCancel))
	if notWaiting, ok := errors.AsType[*record.NotWaitingError](err); ok && notWaiting.Run.State == seam.StateCancelling {
		st, err = notWaiting.Run, nil
	}
	if err != nil {
		return record.RunState{}, err
	}
	if st.State != seam.StateCancelling {
		return until(ctx, run, ended, nil)
	}
	return followCancelling(ctx, run, &finishing{tell: tell})
}

// finishing tells how many of a cancelled run's units still run, as its
// record says once caught up, and each time that changes after.
type finishing struct {
	tell     progress.Tell
	running  int
	caughtUp bool
	told     bool
}

// saw takes f, the record's next.
func (n *finishing) saw(f record.Followed) {
	was := n.running
	if p, ok := f.Entry.Event.(seam.Progress); ok {
		n.running = p.Running
	}
	if f.CaughtUp {
		n.caughtUp = true
	}
	if n.caughtUp && (!n.told || n.running != was) {
		n.told = true
		n.tell.Count(PartFinishing, n.running)
	}
}

// followCancelling follows run, cancelling, to its close, trying from the
// first and every interruptEvery to send its Terragrunt the interrupt
// itself, until it has: where the run's process has gone and Terragrunt
// runs on, nothing else would (decisions 52, 58), whether it died before
// the cancel landed or after. The record sends it once at most, whoever
// tries, and never where the run's process sent it. A try that fails ends
// the follow with its error.
func followCancelling(ctx context.Context, run *record.Run, n *finishing) (record.RunState, error) {
	follow, stop := context.WithCancelCause(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer stop(nil)
	wg.Go(func() {
		tick := time.NewTicker(interruptEvery)
		defer tick.Stop()
		for {
			sent, err := run.InterruptOrphaned(follow, runner.Interrupt)
			if err != nil {
				stop(err)
			}
			if sent || err != nil {
				return
			}
			select {
			case <-follow.Done():
				return
			case <-tick.C:
			}
		}
	})
	st, err := until(follow, run, ended, n.saw)
	if cause := context.Cause(follow); err != nil && ctx.Err() == nil && cause != nil {
		return st, cause
	}
	return st, err
}

// ended reports whether the run in st has ended.
func ended(st record.RunState) bool { return st.State.Ended() }

// closeGrace is how long a follower waits, once a run has ended, for the
// close its process writes after it, with the run's results and next
// steps: an answer or an expiry ends a run before its process closes it,
// and a process gone by then never does.
const closeGrace = 5 * time.Second

// closed reports whether st has ended and its close is written.
func closed(st record.RunState) bool { return st.State.Ended() && st.Finished != nil }

// until follows run, from its first event, until the state its events fold
// to, once it has caught up, is one done says it's done at, showing saw,
// where it's set, each it follows. Where that's an end, it waits up to
// closeGrace for the run's close.
func until(ctx context.Context, run *record.Run, done func(record.RunState) bool, saw func(record.Followed)) (record.RunState, error) {
	follow, stop := context.WithCancel(ctx)
	defer stop()
	var (
		st       record.RunState
		caughtUp bool
		grace    *time.Timer
	)
	defer func() {
		if grace != nil {
			grace.Stop()
		}
	}()
	for followed, err := range run.Follow(follow) {
		if err != nil {
			return st, err
		}
		if followed.CaughtUp {
			caughtUp = true
		} else {
			st.Apply(followed.Entry)
		}
		if saw != nil {
			saw(followed)
		}
		switch {
		case !caughtUp || !done(st):
		case !st.State.Ended() || closed(st):
			return st, nil
		case grace == nil:
			grace = time.AfterFunc(closeGrace, stop)
		}
	}
	return st, ctx.Err()
}

// Today are the runs of all, the kept runs as record.Store.List gives them,
// started on now's day, in now's zone, in all's order, newest first
// (3.1.12), and every run whose record can't be read in full, whenever it
// started: what terrace can't read may be the start it would date the run
// by, and the run may hold units (10.3.5).
func Today(all []record.RunState, now time.Time) []record.RunState {
	y, m, d := now.Date()
	from := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	to := from.AddDate(0, 0, 1)
	var today []record.RunState
	for _, st := range all {
		if st.Unreadable != nil || !st.StartedAt.Before(from) && st.StartedAt.Before(to) {
			today = append(today, st)
		}
	}
	return today
}
