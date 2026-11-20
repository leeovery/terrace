package flow_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
	"github.com/leeovery/terrace/internal/terminal"
)

func waiter(out flow.Output, keys <-chan terminal.Key, next func(context.Context) (seam.Code, bool, error)) *flow.Waiter {
	return &flow.Waiter{
		Idle:     flow.Idle{Repo: "~/infra", Since: seamtest.At(14, 26, 48), Zone: seamtest.Zone},
		Out:      out,
		Screen:   func() flow.Screen { return flow.Screen{Width: 108, Height: 40} },
		Now:      func() time.Time { return seamtest.At(14, 31, 0) },
		Keyboard: flow.Keyboard{Keys: keys},
		Next:     next,
	}
}

// 3.1.8: with nothing going, watch waits for the next run in the repo, and
// follows it once one starts.
func TestWatchWaitsForTheNextRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		out := &recorder{}
		polls := 0
		w := waiter(out, nil, func(context.Context) (seam.Code, bool, error) {
			polls++
			return "b6m3", polls == 3, nil
		})
		code, found, err := w.Run(t.Context())
		if code != "b6m3" || !found || err != nil {
			t.Errorf("Run() = %q, %t, %v; want b6m3, found on the third look", code, found, err)
		}
		if out.settledText() == "" || !out.isClosed() {
			t.Errorf("watch settled %q and closed: %t; want its header settled and the block erased", out.settledText(), out.isClosed())
		}
	})
}

// Ctrl-C stops watch's wait, as does a hangup or terminate signal ending
// its context.
func TestWatchsWaitStops(t *testing.T) {
	never := func(context.Context) (seam.Code, bool, error) { return "", false, nil }
	t.Run("Ctrl-C", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			keys := make(chan terminal.Key)
			go func() { keys <- terminal.Key{Kind: terminal.KeyCtrlC} }()
			if _, found, err := waiter(&recorder{}, keys, never).Run(t.Context()); found || err != nil {
				t.Errorf("Run() = %t, %v; want stopped", found, err)
			}
		})
	})
	t.Run("a signal", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			if _, found, err := waiter(&recorder{}, nil, never).Run(ctx); found || err != nil {
				t.Errorf("Run() = %t, %v; want stopped", found, err)
			}
		})
	})
}

// Once the run watch followed ends, its wait draws below that run's view, a
// blank row between.
func TestWatchsWaitBelowARunLeavesABlankRow(t *testing.T) {
	t.Parallel()
	for _, below := range []bool{false, true} {
		rows := texts(flow.Idle{Repo: "~/infra", Below: below}.Header(108))
		if got := rows[0] == ""; got != below {
			t.Errorf("below a run: %t, the header's rows are %q; want a blank first: %t", below, rows, below)
		}
	}
}
