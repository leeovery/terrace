package flow_test

import (
	"context"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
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

// watch's waiting line cuts a repo too long for it from the start, short
// of the time it's waited.
func TestTheWaitingLineCutsALongRepo(t *testing.T) {
	t.Parallel()
	idle := flow.Idle{Repo: "~/Code/acme/" + strings.Repeat("infrastructure-", 4) + "live", Since: seamtest.At(14, 26, 48), Zone: seamtest.Zone}
	for _, w := range []int{52, 73, 108} {
		for _, r := range idle.Block(flow.Screen{Width: w, Height: 30}, flow.Tick{Now: seamtest.At(14, 31, 0)}) {
			text := r.Text()
			if !strings.Contains(text, "waiting for the next run in") {
				continue
			}
			if !strings.Contains(text, "in …") || !strings.Contains(text, "-live  ") || !strings.HasSuffix(text, "4m 12s") || r.Width() > w-1 {
				t.Errorf("at %d the waiting line reads %q, want the repo cut from its start, then the time", w, text)
			}
		}
	}
}

// The last run's target, too long for its line, is cut from its start, as
// the header cuts it.
func TestTheLastRunsLongTargetIsCut(t *testing.T) {
	t.Parallel()
	idle := flow.Idle{Repo: "~/infra", Since: seamtest.At(14, 26, 48), Zone: seamtest.Zone, Last: &flow.LastRun{
		Code: "k7f2", Verb: "apply", Target: "acme-prod/production/" + strings.Repeat("services/", 10) + "api-gateway",
		State: seam.StateDone, At: seamtest.At(14, 20, 0),
	}}
	for _, w := range []int{52, 73, 108} {
		for _, r := range idle.Block(flow.Screen{Width: w, Height: 30}, flow.Tick{Now: seamtest.At(14, 31, 0)}) {
			if text := r.Text(); strings.Contains(text, "api-gateway") && (!strings.Contains(text, "apply …/") || r.Width() > w-1) {
				t.Errorf("at %d the last run reads %q, want its target cut from the start", w, text)
			}
		}
	}
}

// Decision 86: the last run says how it stands in words: what it waits for
// and since when, a plan that can still be applied, and a run done by
// what it did, never a bare done.
func TestTheLastRunSaysHowItStands(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		verb  config.Verb
		state seam.State
		want  string
	}{
		{"waiting for approval", config.VerbApply, seam.StateWaiting, "? waiting for approval since 14:02"},
		{"waiting for the delete sign-in", config.VerbApply, seam.StateSigningIn, "? waiting for your delete sign-in since 14:02"},
		{"a plan that can still be applied", config.VerbPlan, seam.StatePlanned, "? planned 14:02 · can still be applied"},
		{"a plan done", config.VerbPlan, seam.StateDone, "✓ planned 14:02"},
		{"an apply done", config.VerbApply, seam.StateDone, "✓ applied 14:02"},
		{"a destroy done", config.VerbDestroy, seam.StateDone, "✓ destroyed 14:02"},
		{"a failure", config.VerbApply, seam.StateFailed, "✗ failed 14:02"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			last := flow.LastRun{Code: "k7f2", Verb: tt.verb, Target: "acme-prod/production", State: tt.state}
			var stands []string
			for _, g := range last.Groups(100, "14:02")[2:] {
				var text strings.Builder
				for _, sp := range g {
					text.WriteString(sp.Text)
				}
				stands = append(stands, text.String())
			}
			if got := strings.Join(stands, " · "); got != tt.want {
				t.Errorf("the last run, a %s %s, stands %q, want %q", tt.verb, tt.state, got, tt.want)
			}
		})
	}
}
