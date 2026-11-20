package runs

import (
	"context"
	"errors"
	"fmt"
	"time"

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
	})
}

// Cancel lands a cancel on run, by by, and follows it until it closes: at
// once for a run that waits on a person, and once its Terragrunt, its
// interrupt passed on, has exited for one that runs (4.8.3, 4.8.9). Where
// the run's process has gone and its Terragrunt runs on, the cancel that
// lands sends Terragrunt the interrupt itself, as nothing else would. A
// run already cancelling is followed to its close as well, sent nothing
// more. On a run that has ended, its error is the *record.NotWaitingError
// the record refuses it with, and on one whose record this terrace can't
// read in full, the *record.UnreadableError.
func Cancel(ctx context.Context, run *record.Run, by seam.By) (record.RunState, error) {
	st, err := standing(run.Cancel(ctx, by, seam.ViaCancel))
	if notWaiting, ok := errors.AsType[*record.NotWaitingError](err); ok && notWaiting.Run.State == seam.StateCancelling {
		err = nil
	} else if err == nil && st.State == seam.StateCancelling {
		err = interruptOrphan(run)
	}
	if err != nil {
		return record.RunState{}, err
	}
	return until(ctx, run, func(st record.RunState) bool { return st.State.Ended() })
}

// interruptOrphan sends one interrupt to the Terragrunt of run, a cancel
// just landed on it, where the run's process has gone and Terragrunt runs
// on (decision 58), as that process would have sent it (decision 52). A
// run whose process lives interrupts its own Terragrunt.
func interruptOrphan(run *record.Run) error {
	pid, ok, err := run.Leader()
	if ok && err == nil {
		err = runner.Interrupt(pid)
	}
	if err != nil {
		return fmt.Errorf("interrupt the Terragrunt of run %s, cancelling: %w", run.Code(), err)
	}
	return nil
}

// closeGrace is how long a follower waits, once a run has ended, for the
// close its process writes after it, with the run's results and next
// steps: an answer or an expiry ends a run before its process closes it,
// and a process gone by then never does.
const closeGrace = 5 * time.Second

// closed reports whether st has ended and its close is written.
func closed(st record.RunState) bool { return st.State.Ended() && st.Finished != nil }

// until follows run, from its first event, until the state its events fold
// to, once it has caught up, is one done says it's done at. Where that's
// an end, it waits up to closeGrace for the run's close.
func until(ctx context.Context, run *record.Run, done func(record.RunState) bool) (record.RunState, error) {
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

// Today are the kept runs started on now's day, in now's zone, newest
// first (3.1.12), and every run whose record can't be read in full,
// whenever it started: what terrace can't read may be the start it would
// date the run by, and the run may hold units (10.3.5).
func Today(ctx context.Context, s *record.Store, now time.Time) ([]record.RunState, error) {
	all, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	y, m, d := now.Date()
	from := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	to := from.AddDate(0, 0, 1)
	var today []record.RunState
	for _, st := range all {
		if st.Unreadable != nil || !st.StartedAt.Before(from) && st.StartedAt.Before(to) {
			today = append(today, st)
		}
	}
	return today, nil
}
