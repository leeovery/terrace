package record

import (
	"context"
	"fmt"
	"iter"
	"os"
	"time"

	"github.com/leeovery/terrace/internal/seam"
)

const (
	// pollEvery is how often a follower looks for new events.
	pollEvery = 100 * time.Millisecond
	// livenessPolls is how many polls a follower makes between checks that a
	// live run's process is still there.
	livenessPolls = 10
)

// Followed is what Follow yields: an entry, or, once, word that the follower
// has caught up, with no entry.
type Followed struct {
	Entry seam.Entry
	// CaughtUp marks the end of the replay: every entry the record held
	// when following began has come before it (4.S16).
	CaughtUp bool
}

// Follow yields the run's events from its first, then each as it's recorded,
// until ctx ends or the caller stops: every view replays what has settled,
// says it has caught up, then follows (4.S16). A line still being written
// waits for its newline. Events may follow the run's close, as a note can,
// so the caller decides when it has seen enough.
//
// While the run is live, or ended with no close, the follower checks about
// once a second that its process is still there and its question hasn't
// lapsed, closing it where its process has gone, as failed where it was
// live and else as it ended (4.6.6), or expiring it (4.4.4), so the
// follower sees that close or expiry.
func (r *Run) Follow(ctx context.Context) iter.Seq2[Followed, error] {
	return func(yield func(Followed, error) bool) {
		if err := r.follow(ctx, yield); err != nil {
			yield(Followed{}, fmt.Errorf("follow run %s: %w", r.code, err))
		}
	}
}

// follow yields the run's entries until ctx ends or yield stops, and is the
// error that stopped it. Each poll reads on from the end of the last whole
// line read, so a line is never read in part.
func (r *Run) follow(ctx context.Context, yield func(Followed, error) bool) error {
	f, err := os.Open(r.path(eventsFile))
	if err != nil {
		return r.failed(err)
	}
	defer func() { _ = f.Close() }() // read only
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	var (
		st       RunState
		read     int64
		caughtUp bool
	)
	for polls := 0; ; polls++ {
		b, err := readFrom(f, read)
		if err != nil {
			return r.failed(err)
		}
		entries, n, err := readLines(b)
		read += int64(n)
		for _, e := range entries {
			st.Apply(e)
			if !yield(Followed{Entry: e}, nil) {
				return nil
			}
		}
		if err != nil {
			return r.failed(err)
		}
		if !caughtUp {
			caughtUp = true
			if !yield(Followed{CaughtUp: true}, nil) {
				return nil
			}
		}
		if (st.Live() || st.unclosed()) && polls%livenessPolls == 0 {
			if err := r.settleIfStale(ctx, st); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// settleIfStale brings the run in st, live or unclosed, up to date where its
// question has lapsed or its process has gone, so the follower sees the
// expiry or the close. A lease that can't be probed is taken as held, and
// what can't be settled now, the next tick tries again; the run gone is a
// *NotFoundError, which ends the follower.
func (r *Run) settleIfStale(ctx context.Context, st RunState) error {
	if gone, _ := r.gone(st); gone || st.lapsed(r.store.now()) {
		if _, err := r.settle(ctx); isNotFound(err) {
			return err
		}
	}
	return nil
}
