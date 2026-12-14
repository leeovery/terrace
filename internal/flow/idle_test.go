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
		State: seam.StateDone, At: seamtest.At(14, 20, 0), Applies: true,
	}}
	for _, w := range []int{52, 73, 108} {
		for _, r := range idle.Block(flow.Screen{Width: w, Height: 30}, flow.Tick{Now: seamtest.At(14, 31, 0)}) {
			if text := r.Text(); strings.Contains(text, "api-gateway") && (!strings.Contains(text, "apply …/") || r.Width() > w-1) {
				t.Errorf("at %d the last run reads %q, want its target cut from the start", w, text)
			}
		}
	}
}

// Decision 86: the last run says how it stands in words. One that waits
// on a person has no time of its own on record, so it says what it waits
// for and when its plan expires; one that ended says how and when, a run
// done by what it did, never a bare done, and one expired how far its
// round had come (87.6).
func TestTheLastRunSaysHowItStands(t *testing.T) {
	t.Parallel()
	ended, expires := seamtest.At(14, 20, 0), seamtest.At(15, 2, 0)
	tests := []struct {
		name string
		last flow.LastRun
		want string
	}{
		{"waiting for approval", flow.LastRun{Verb: config.VerbApply, State: seam.StateWaiting, ExpiresAt: expires, Applies: true},
			"? waiting for approval · plan expires 15:02"},
		{"waiting, with no delete sign-in set up", flow.LastRun{Verb: config.VerbApply, State: seam.StateWaiting, ExpiresAt: expires, SignInMissing: true, Applies: true},
			"? can't be approved: no delete sign-in was set up · plan expires 15:02"},
		{"approved, held for the apply login", flow.LastRun{Verb: config.VerbApply, State: seam.StateWaiting, ExpiresAt: expires, Held: true, Applies: true},
			"? approved · apply login logged out · plan expires 15:02"},
		{"waiting, its plan expiring on a later day", flow.LastRun{Verb: config.VerbApply, State: seam.StateWaiting, ExpiresAt: seamtest.At(24, 20, 0), Applies: true},
			"? waiting for approval · plan expires Wed 18 Nov 00:20"},
		{"waiting for the delete sign-in", flow.LastRun{Verb: config.VerbApply, State: seam.StateSigningIn, ExpiresAt: expires, Applies: true},
			"? waiting for your delete sign-in · plan expires 15:02"},
		{"a plan that can still be applied", flow.LastRun{Verb: config.VerbPlan, State: seam.StatePlanned, ExpiresAt: expires},
			"? planned · can still be applied until 15:02"},
		{"a plan with no delete sign-in set up", flow.LastRun{Verb: config.VerbPlan, State: seam.StatePlanned, ExpiresAt: expires, SignInMissing: true},
			"? planned · can't be approved: no delete sign-in was set up"},
		{"under way", flow.LastRun{Verb: config.VerbApply, State: seam.StateApplying, Applies: true}, "⠋ applying"},
		{"a plan done", flow.LastRun{Verb: config.VerbPlan, State: seam.StateDone, At: ended}, "✓ planned 14:20"},
		{"a plan taken and applied", flow.LastRun{Verb: config.VerbPlan, State: seam.StateDone, At: ended, Applies: true}, "✓ applied 14:20"},
		{"an apply done", flow.LastRun{Verb: config.VerbApply, State: seam.StateDone, At: ended, Applies: true}, "✓ applied 14:20"},
		{"a destroy done", flow.LastRun{Verb: config.VerbDestroy, State: seam.StateDone, At: ended, Applies: true}, "✓ destroyed 14:20"},
		{"a failure", flow.LastRun{Verb: config.VerbApply, State: seam.StateFailed, At: ended, Applies: true}, "✗ failed 14:20"},
		{"a plan expired", flow.LastRun{Verb: config.VerbPlan, State: seam.StateExpired, At: ended, Lapse: seam.LapsePlan},
			"◷ plan expired 14:20, not applied"},
		{"expired, not approved", flow.LastRun{Verb: config.VerbApply, State: seam.StateExpired, At: ended, Applies: true},
			"◷ expired 14:20, not approved"},
		{"expired, approved", flow.LastRun{Verb: config.VerbApply, State: seam.StateExpired, At: ended, Applies: true, Lapse: seam.LapseApproved},
			"◷ expired 14:20 · approved, not applied"},
		{"expired, waiting for the delete sign-in", flow.LastRun{Verb: config.VerbApply, State: seam.StateExpired, At: ended, Applies: true,
			Lapse: seam.LapseSigningIn}, "◷ expired 14:20 · waiting for the delete sign-in"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			last := tt.last
			last.Code, last.Target = "k7f2", "acme-prod/production"
			idle := flow.Idle{Repo: "~/infra", Since: seamtest.At(14, 26, 48), Zone: seamtest.Zone, Last: &last}
			var got string
			for _, r := range idle.Block(flow.Screen{Width: 138, Height: 30}, flow.Tick{Now: seamtest.At(14, 31, 0)}) {
				if text := r.Text(); strings.Contains(text, "last run") {
					got = text
				}
			}
			if want := "   last run k7f2 · " + string(last.Verb) + " acme-prod/production · " + tt.want; got != want {
				t.Errorf("the last run, a %s %s, reads %q, want %q", last.Verb, last.State, got, want)
			}
		})
	}
}
