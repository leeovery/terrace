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

// Follow yields the run's events from its first, then each as it's recorded,
// until ctx ends or the caller stops: every view replays what has settled,
// then follows (4.S16). A line still being written waits for its newline.
// Events may follow the run's close, as a note can, so the caller decides
// when it has seen enough.
//
// While the run is live, the follower checks about once a second that its
// process is still there, and closes it as failed where it isn't (4.6.6), so
// the follower sees that close.
func (r *Run) Follow(ctx context.Context) iter.Seq2[seam.Entry, error] {
	return func(yield func(seam.Entry, error) bool) {
		if err := r.follow(ctx, yield); err != nil {
			yield(seam.Entry{}, fmt.Errorf("follow run %s: %w", r.code, err))
		}
	}
}

// follow yields the run's entries until ctx ends or yield stops, and is the
// error that stopped it. Each poll reads on from the newline that ends the
// last line yielded, so a line torn by a writer that died, and cut off by
// the next append, is never read in part.
func (r *Run) follow(ctx context.Context, yield func(seam.Entry, error) bool) error {
	f, err := os.Open(r.path(eventsFile))
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }() // read only
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	var (
		st   RunState
		read int64
	)
	for polls := 0; ; polls++ {
		b, err := readFrom(f, read)
		if err != nil {
			return err
		}
		entries, rest, err := readLines(b)
		read += int64(len(b) - len(rest))
		for _, e := range entries {
			st.Apply(e)
			if !yield(e, nil) {
				return nil
			}
		}
		if err != nil {
			return err
		}
		if st.Live() && polls%livenessPolls == 0 {
			if _, err := r.State(); err != nil {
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
