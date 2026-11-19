package engine

import (
	"context"
	"sync"
	"time"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// watch follows a run's record for what lands on it from other processes:
// answers, sign-ins and cancels, first come first served as the record
// rules (4.4.8, 4.8). It says that something landed, for a wait to read the
// record again, and once a cancel has landed.
type watch struct {
	// changed holds one: an event landed since a wait last looked.
	changed chan struct{}
	// cancelled closes once a cancel has landed.
	cancelled chan struct{}
	stop      context.CancelFunc
	wg        sync.WaitGroup
}

// watchRun follows run until close.
func watchRun(ctx context.Context, run *record.Run) *watch {
	ctx, stop := context.WithCancel(ctx)
	w := &watch{changed: make(chan struct{}, 1), cancelled: make(chan struct{}), stop: stop}
	w.wg.Go(func() { w.follow(ctx, run) })
	return w
}

// close stops following and waits for the follower to end.
func (w *watch) close() {
	w.stop()
	w.wg.Wait()
}

// follow follows run until ctx ends. Where the record can't be read, it
// follows again after a tick, so a cancel is never missed for long.
func (w *watch) follow(ctx context.Context, run *record.Run) {
	cancelled := false
	for {
		for f, err := range run.Follow(ctx) {
			if err != nil {
				break
			}
			if _, ok := f.Entry.Event.(seam.CancelRequested); ok && !cancelled {
				close(w.cancelled)
				cancelled = true
			}
			select {
			case w.changed <- struct{}{}:
			default:
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(tick):
		}
	}
}

// isCancelled reports whether a cancel has landed.
func (w *watch) isCancelled() bool {
	select {
	case <-w.cancelled:
		return true
	default:
		return false
	}
}
