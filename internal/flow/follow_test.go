package flow_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
	"github.com/leeovery/terrace/internal/terminal"
)

// recorder is an Output that keeps what's drawn on it: every row that
// settles, and the block as it last stood.
type recorder struct {
	mu      sync.Mutex
	settled []string
	block   []string
	blocks  int
	closed  bool
}

func (r *recorder) Draw(settled, block []ink.Row) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range settled {
		r.settled = append(r.settled, settled[i].Text())
	}
	r.block = r.block[:0]
	for i := range block {
		r.block = append(r.block, block[i].Text())
	}
	if len(block) > 0 {
		r.blocks++
	}
	return nil
}

func (r *recorder) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	return nil
}

// shows reports whether the block as it last stood holds text.
func (r *recorder) shows(text string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Contains(strings.Join(r.block, "\n"), text)
}

// drawnBlocks is how many times a block has been drawn.
func (r *recorder) drawnBlocks() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.blocks
}

// isClosed reports whether the output was closed.
func (r *recorder) isClosed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

// settledText is every row that settled, a line each.
func (r *recorder) settledText() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.settled, "\n")
}

// following is a follower of a run's events on a recorder, with keys
// typed at it, and the cancels it lands.
type following struct {
	out     *recorder
	events  chan flow.Event
	keys    chan terminal.Key
	cancels atomic.Int32
	f       *flow.Follower
}

func newFollowing(now time.Time) *following {
	fw := &following{out: &recorder{}, events: make(chan flow.Event, 512), keys: make(chan terminal.Key)}
	fw.f = &flow.Follower{
		View:   flow.NewView(flow.Options{Zone: seamtest.Zone}),
		Out:    fw.out,
		Screen: func() flow.Screen { return flow.Screen{Width: 108, Height: 40} },
		Now:    func() time.Time { return now },
		Keys:   fw.keys,
		Cancel: func(context.Context) error { fw.cancels.Add(1); return nil },
	}
	return fw
}

// replay queues entries, then word that the follower has caught up.
func (fw *following) replay(entries []seam.Entry) {
	for _, e := range entries {
		fw.events <- flow.Event{Entry: e}
	}
	fw.events <- flow.Event{CaughtUp: true}
}

// run runs the follower in the bubble, and is how it ended once it has.
func (fw *following) run(ctx context.Context) func() (flow.Ending, error) {
	var (
		end flow.Ending
		err error
	)
	done := make(chan struct{})
	go func() {
		defer close(done)
		end, err = fw.f.Run(ctx, fw.events)
	}()
	return func() (flow.Ending, error) {
		<-done
		return end, err
	}
}

// 4.S16: a view replays every row settled so far with no block between
// them, and once caught up draws the live block, redrawn as the spinner
// turns.
func TestAFollowerReplaysThenDrawsTheBlock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fw := newFollowing(seamtest.K7F2Applying)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		for _, e := range seamtest.K7F2().Until(seamtest.K7F2Applying) {
			fw.events <- flow.Event{Entry: e}
		}
		ended := fw.run(ctx)
		synctest.Wait()
		if fw.out.drawnBlocks() != 0 || !strings.Contains(fw.out.settledText(), "✓ api/queue") {
			t.Fatalf("replaying, %d blocks drawn and rows settled\n%s\nwant every row so far and no block", fw.out.drawnBlocks(), fw.out.settledText())
		}

		fw.events <- flow.Event{CaughtUp: true}
		synctest.Wait()
		if !fw.out.shows("ctrl-c detach or cancel") {
			t.Errorf("caught up, the block reads %q, want it with its keys", fw.out.block)
		}
		drawn := fw.out.drawnBlocks()
		time.Sleep(flow.SpinnerFrame)
		synctest.Wait()
		if fw.out.drawnBlocks() <= drawn {
			t.Error("a spinner frame on, the block wasn't drawn again")
		}
		cancel()
		if end, err := ended(); end != flow.EndDetached || err != nil {
			t.Errorf("Run() = %d, %v; want a detach as its context ends", end, err)
		}
	})
}

// 4.8.1: Ctrl-C asks whether to detach or cancel; Esc goes back, Enter
// answers nothing, c cancels and d detaches (4.8.5).
func TestCtrlCAsksWhetherToDetachOrCancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fw := newFollowing(seamtest.K7F2Applying)
		fw.replay(seamtest.K7F2().Until(seamtest.K7F2Applying))
		ended := fw.run(t.Context())
		synctest.Wait()
		const asked = "Detach from k7f2, or cancel it?"
		steps := []struct {
			name  string
			key   terminal.Key
			asked bool
		}{
			{"Ctrl-C", terminal.Key{Kind: terminal.KeyCtrlC}, true},
			{"Enter", terminal.Key{Kind: terminal.KeyEnter}, true},
			{"Esc", terminal.Key{Kind: terminal.KeyEsc}, false},
			{"Ctrl-C again", terminal.Key{Kind: terminal.KeyCtrlC}, true},
			{"c", terminal.Key{Rune: 'c'}, false},
			{"d with nothing asked", terminal.Key{Rune: 'd'}, false},
			{"Ctrl-C once more", terminal.Key{Kind: terminal.KeyCtrlC}, true},
		}
		for _, step := range steps {
			fw.keys <- step.key
			synctest.Wait()
			if got := fw.out.shows(asked); got != step.asked {
				t.Errorf("after %s, the question shows: %t, want %t; the block reads %q", step.name, got, step.asked, fw.out.block)
			}
		}
		if n := fw.cancels.Load(); n != 1 {
			t.Errorf("%d cancels landed, want 1, from c", n)
		}

		fw.keys <- terminal.Key{Rune: 'd'}
		end, err := ended()
		if end != flow.EndDetached || err != nil {
			t.Errorf("Run() = %d, %v; want a detach", end, err)
		}
		if got := fw.out.settledText(); !strings.Contains(got, "k7f2 still running · detached 14:17") || !strings.Contains(got, "terrace watch k7f2") {
			t.Errorf("detached, the rows settled end\n%s\nwant the run still running and how to follow it", got)
		}
		if !fw.out.isClosed() {
			t.Error("the output wasn't closed, want the terminal left as it was")
		}
	})
}

// A view ends as its run closes, the close settled; and where the run waits
// on a person it can't ask, it says what the run waits for and ends
// (3.3.2).
func TestAFollowerEndsAtTheCloseOrTheQuestion(t *testing.T) {
	tests := []struct {
		name    string
		entries []seam.Entry
		want    flow.Ending
		says    string
	}{
		{"the close", seamtest.K7F2().Entries, flow.EndClosed, "✓ k7f2 done · 2 rounds"},
		{"the question", seamtest.K7F2().Until(seamtest.At(14, 3, 0)), flow.EndWaits, "k7f2 waits for your click and sign-in · expires 15:02"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fw := newFollowing(seamtest.At(14, 3, 0))
				fw.replay(tt.entries)
				end, err := fw.run(t.Context())()
				if end != tt.want || err != nil {
					t.Errorf("Run() = %d, %v; want %d", end, err, tt.want)
				}
				if !strings.Contains(fw.out.settledText(), tt.says) {
					t.Errorf("the rows settled\n%s\nwant %q among them", fw.out.settledText(), tt.says)
				}
			})
		})
	}
}

// A record that can't be read any further ends the view with its error.
func TestAFollowerEndsOnTheRecordsError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fw := newFollowing(seamtest.K7F2Applying)
		gone := errors.New("follow run k7f2: the record's folder is gone")
		fw.events <- flow.Event{Err: gone}
		if _, err := fw.run(t.Context())(); !errors.Is(err, gone) {
			t.Errorf("Run() error = %v, want %v", err, gone)
		}
	})
}
