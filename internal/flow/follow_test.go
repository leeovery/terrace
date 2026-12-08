package flow_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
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
// settles, and the block as it last stood. A recorder of rows alone draws
// no block.
type recorder struct {
	rowsAlone bool
	mu        sync.Mutex
	settled   []string
	block     []string
	blocks    int
	closed    bool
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

func (r *recorder) Live() bool { return !r.rowsAlone }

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

// reads reports whether the block holds text, its lines wrapped as they
// may be.
func (r *recorder) reads(text string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Contains(strings.Join(strings.Fields(strings.Join(r.block, " ")), " "), text)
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
	size    atomic.Pointer[flow.Screen]
	cancels atomic.Int32
	f       *flow.Follower
}

func newFollowing(now time.Time) *following {
	fw := &following{out: &recorder{}, events: make(chan flow.Event, 4096), keys: make(chan terminal.Key)}
	fw.resize(108, 40)
	fw.f = &flow.Follower{
		View:     flow.NewView(flow.Options{Zone: seamtest.Zone}),
		Out:      fw.out,
		Screen:   func() flow.Screen { return *fw.size.Load() },
		Now:      func() time.Time { return now },
		Keyboard: flow.Keyboard{Keys: fw.keys},
		Cancel:   func(context.Context) error { fw.cancels.Add(1); return nil },
	}
	return fw
}

// resize sizes the follower's terminal width columns by height rows.
func (fw *following) resize(width, height int) {
	fw.size.Store(&flow.Screen{Width: width, Height: height})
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
		if fw.out.drawnBlocks() != 0 || !strings.Contains(fw.out.settledText(), "✓ delete sign-in 14:11") {
			t.Fatalf("replaying, %d blocks drawn and rows settled\n%s\nwant every row so far and no block", fw.out.drawnBlocks(), fw.out.settledText())
		}

		fw.events <- flow.Event{CaughtUp: true}
		synctest.Wait()
		if !fw.out.shows("✓ api/queue") || !fw.out.shows("ctrl-c detach or cancel") {
			t.Errorf("caught up, the block reads %q, want the apply's rows with its keys", fw.out.block)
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
		if got := fw.out.settledText(); !strings.Contains(got, "you stopped watching at 14:17 · k7f2 is still running") || !strings.Contains(got, "terrace watch k7f2") {
			t.Errorf("detached, the rows settled end\n%s\nwant the run still running and how to follow it", got)
		}
		if !fw.out.isClosed() {
			t.Error("the output wasn't closed, want the terminal left as it was")
		}
	})
}

// A view ends as its run closes, the close settled; and where the run waits
// on a person it can't ask, reading no keys, it says what the run waits for
// and ends (3.3.2).
func TestAFollowerEndsAtTheCloseOrTheQuestion(t *testing.T) {
	tests := []struct {
		name    string
		entries []seam.Entry
		want    flow.Ending
		says    []string
	}{
		{"the close", seamtest.K7F2().Entries, flow.EndClosed, []string{"✓ applied 14:26 · 41 changes · 15m 02s"}},
		{"the question", seamtest.K7F2().Until(seamtest.At(14, 3, 0)), flow.EndWaits,
			[]string{"k7f2 waits for your approval, then your delete sign-in · plan expires 15:02", "see the plan and approve it"}},
		{"the sign-in", seamtest.K7F2().Until(seamtest.At(14, 10, 30)), flow.EndWaits,
			[]string{"k7f2 waits for your delete sign-in · plan expires 15:02", "give the delete sign-in there"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fw := newFollowing(seamtest.At(14, 3, 0))
				fw.f.View = flow.NewView(flow.Options{Zone: seamtest.Zone, KeysUnread: true})
				fw.replay(tt.entries)
				end, err := fw.run(t.Context())()
				if end != tt.want || err != nil {
					t.Errorf("Run() = %d, %v; want %d", end, err, tt.want)
				}
				for _, says := range tt.says {
					if !strings.Contains(fw.out.settledText(), says) {
						t.Errorf("the rows settled\n%s\nwant %q among them", fw.out.settledText(), says)
					}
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

// A terminal narrowed below the flow's least width, or shortened below ten
// rows, mid-run has its block erased, rows still settling, as has one the
// process is in the background of, where a block would draw over the
// shell; once there's room again the block is drawn again
// (design/terminal-ui.md, "Narrow, short or dumb terminals").
func TestABlockGoesWhileItsTerminalHasNoRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fw := newFollowing(seamtest.K7F2Applying)
		fw.replay(seamtest.K7F2().Until(seamtest.K7F2Applying))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ended := fw.run(ctx)
		synctest.Wait()
		steps := []struct {
			name   string
			screen flow.Screen
			block  bool
		}{
			{"roomy", flow.Screen{Width: 108, Height: 40}, true},
			{"narrowed to 51", flow.Screen{Width: 51, Height: 40}, false},
			{"widened to 52", flow.Screen{Width: 52, Height: 40}, true},
			{"shortened to 9", flow.Screen{Width: 108, Height: 9}, false},
			{"heightened to 10", flow.Screen{Width: 108, Height: 10}, true},
			{"in the background", flow.Screen{Width: 108, Height: 40, Background: true}, false},
			{"in the foreground again", flow.Screen{Width: 108, Height: 40}, true},
		}
		for _, step := range steps {
			fw.size.Store(&step.screen)
			time.Sleep(flow.SpinnerFrame)
			synctest.Wait()
			if got := fw.out.shows("applied"); got != step.block {
				t.Errorf("%s, a block shows: %t, want %t; it reads %q", step.name, got, step.block, fw.out.block)
			}
		}
		cancel()
		if _, err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}

// Ctrl-Z erases the block and puts the terminal back before the process
// stops, and once it's continued the block is drawn again from nothing.
func TestCtrlZPutsTheTerminalBackAndRedrawsOnceContinued(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fw := newFollowing(seamtest.K7F2Applying)
		stops := make(chan os.Signal)
		var suspends, closedFirst atomic.Int32
		fw.f.Keyboard.Stops = stops
		fw.f.Keyboard.Suspend = func() error {
			suspends.Add(1)
			if fw.out.isClosed() {
				closedFirst.Add(1)
			}
			return nil
		}
		fw.replay(seamtest.K7F2().Until(seamtest.K7F2Applying))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ended := fw.run(ctx)
		synctest.Wait()
		drawn := fw.out.drawnBlocks()

		stops <- syscall.SIGTSTP
		synctest.Wait()

		if suspends.Load() != 1 || closedFirst.Load() != 1 {
			t.Errorf("%d suspends, %d with the block erased first; want one, after the erase", suspends.Load(), closedFirst.Load())
		}
		if fw.out.drawnBlocks() <= drawn || !fw.out.shows("ctrl-c detach or cancel") {
			t.Errorf("continued, the block reads %q, want it drawn again", fw.out.block)
		}
		cancel()
		if _, err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}

// Where no block can hold it, on a terminal of rows alone or one too
// narrow for a block, Ctrl-C's question settles once as rows, and is
// answered below them: Esc goes back, d detaches (spec 4.8.1).
func TestWithNoBlockCtrlCAsksItsQuestionOnceBelowTheRows(t *testing.T) {
	tests := []struct {
		name      string
		rowsAlone bool
		width     int
	}{
		{"rows alone", true, 108},
		{"too narrow", false, 51},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fw := newFollowing(seamtest.K7F2Applying)
				fw.out.rowsAlone = tt.rowsAlone
				fw.resize(tt.width, 40)
				fw.replay(seamtest.K7F2().Until(seamtest.K7F2Applying))
				ended := fw.run(t.Context())
				synctest.Wait()
				const asked = "Detach from k7f2, or cancel it?"
				for _, k := range []terminal.Key{{Kind: terminal.KeyCtrlC}, {Kind: terminal.KeyCtrlC}, {Kind: terminal.KeyEnter}} {
					fw.keys <- k
					synctest.Wait()
				}
				if n := strings.Count(fw.out.settledText(), asked); n != 1 {
					t.Errorf("the question settled %d times, want once:\n%s", n, fw.out.settledText())
				}
				if !strings.Contains(fw.out.settledText(), "d detach   c cancel   esc back") {
					t.Errorf("the rows settled\n%s\nwant the keys that answer", fw.out.settledText())
				}
				fw.keys <- terminal.Key{Rune: 'd'}
				if end, err := ended(); end != flow.EndDetached || err != nil {
					t.Errorf("Run() = %d, %v; want a detach", end, err)
				}
				if fw.out.drawnBlocks() != 0 {
					t.Errorf("%d blocks drawn, want none", fw.out.drawnBlocks())
				}
			})
		})
	}
}

// Where no live block can show the run's title, it settles once, as the
// run starts: an apply with no approval, on a terminal too short, too
// narrow or in its background, or with rows alone, says what it is long
// before its close (design/terminal-ui.md, "Width").
func TestWithNoBlockTheTitleSettlesAsTheRunStarts(t *testing.T) {
	tests := []struct {
		name      string
		rowsAlone bool
		screen    flow.Screen
	}{
		{"too short", false, flow.Screen{Width: 108, Height: 8}},
		{"too narrow", false, flow.Screen{Width: 40, Height: 40}},
		{"in the background", false, flow.Screen{Width: 108, Height: 40, Background: true}},
		{"rows alone", true, flow.Screen{Width: 108, Height: 40}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fw := newFollowing(seamtest.P2G7Applying)
				fw.out.rowsAlone = tt.rowsAlone
				fw.size.Store(&tt.screen)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				ended := fw.run(ctx)
				fw.events <- flow.Event{CaughtUp: true}
				run := seamtest.P2G7().Until(seamtest.P2G7Applying)
				fw.events <- flow.Event{Entry: run[0]}
				synctest.Wait()
				if got := fw.out.settledText(); !strings.Contains(got, "terrace  apply acme-staging/staging/api") || !strings.Contains(got, "tier staging") {
					t.Errorf("as the run starts, the rows settled read\n%s\nwant its title and the line under it", got)
				}
				for _, e := range run[1:] {
					fw.events <- flow.Event{Entry: e}
				}
				synctest.Wait()
				if n := strings.Count(fw.out.settledText(), "terrace  apply"); n != 1 {
					t.Errorf("the title settled %d times, want once:\n%s", n, fw.out.settledText())
				}
				cancel()
				if _, err := ended(); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

// A context that ends as the record's events stop is a detach, every time,
// never a view gone with nothing said.
func TestAContextEndingAsTheEventsStopDetaches(t *testing.T) {
	t.Parallel()
	for range 100 {
		fw := newFollowing(seamtest.K7F2Applying)
		fw.f.View = flow.NewView(flow.Options{Zone: seamtest.Zone, Run: seam.RunStarted{Code: "k7f2"}})
		close(fw.events)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if end, err := fw.f.Run(ctx, fw.events); end != flow.EndDetached || err != nil {
			t.Fatalf("Run() = %d, %v; want a detach", end, err)
		}
	}
}

// broken is an Output on a terminal that's gone: every write fails.
type broken struct{}

func (broken) Draw(_, _ []ink.Row) error { return errHungUp }
func (broken) Live() bool                { return true }
func (broken) Close() error              { return errHungUp }

var errHungUp = errors.New("write /dev/ttys001: input/output error")

// A hangup's detach is a clean end even where the terminal, gone, takes no
// more writes (4.8.7).
func TestAHangupDetachesCleanlyWithTheTerminalGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fw := newFollowing(seamtest.K7F2Applying)
		fw.f.Out = broken{}
		ctx, cancel := context.WithCancel(t.Context())
		ended := fw.run(ctx)
		synctest.Wait()
		cancel()
		if end, err := ended(); end != flow.EndDetached || err != nil {
			t.Errorf("Run() = %d, %v; want a clean detach", end, err)
		}
	})
}

// Ctrl-C's question stays in sight, once, as the room changes: asked in the
// block and the block gone, it settles as rows; settled as rows and the
// block back, the block draws only the keys that answer it; Esc takes it
// down, and the next Ctrl-C asks it again.
func TestCtrlCsQuestionStaysInSightOnceAsTheRoomChanges(t *testing.T) {
	const asked = "Detach from k7f2, or cancel it?"
	tests := []struct {
		name  string
		first int
	}{
		{"asked in the block", 108},
		{"asked as rows", 51},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				fw := newFollowing(seamtest.K7F2Applying)
				fw.resize(tt.first, 40)
				fw.replay(seamtest.K7F2().Until(seamtest.K7F2Applying))
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				ended := fw.run(ctx)
				synctest.Wait()
				step := func(width int, k *terminal.Key) {
					fw.resize(width, 40)
					if k != nil {
						fw.keys <- *k
					}
					time.Sleep(flow.SpinnerFrame)
					synctest.Wait()
				}
				shown := func() int {
					n := strings.Count(fw.out.settledText(), asked)
					if fw.out.shows(asked) {
						n++
					}
					return n
				}
				ctrlC, escape := terminal.Key{Kind: terminal.KeyCtrlC}, terminal.Key{Kind: terminal.KeyEsc}

				step(tt.first, &ctrlC)
				for _, width := range []int{51, 108, 51, 108} {
					step(width, nil)
					if n := shown(); n != 1 {
						t.Fatalf("at %d columns the question shows %d times, want once; rows\n%s\nblock %q", width, n, fw.out.settledText(), fw.out.block)
					}
				}
				if !fw.out.shows("d detach   c cancel   esc back") {
					t.Errorf("the block reads %q, want the keys that answer the question", fw.out.block)
				}
				step(108, &ctrlC)
				if n := shown(); n != 1 {
					t.Errorf("a second Ctrl-C shows the question %d times, want once", n)
				}
				step(108, &escape)
				if !fw.out.shows("ctrl-c detach or cancel") {
					t.Errorf("after Esc the block reads %q, want its key line back", fw.out.block)
				}
				step(51, &ctrlC)
				if n := strings.Count(fw.out.settledText(), asked); n != 2 {
					t.Errorf("asked again with no room, the question settled %d times in all, want twice", n)
				}
				cancel()
				if _, err := ended(); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}

// A terminal that hung up while the process was stopped is a hangup's
// clean detach once it's continued (4.8.7).
func TestATerminalHungUpWhileStoppedDetachesCleanly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fw := newFollowing(seamtest.K7F2Applying)
		stops := make(chan os.Signal)
		fw.f.Keyboard.Stops = stops
		fw.f.Keyboard.Suspend = func() error { return terminal.ErrHungUp }
		fw.replay(seamtest.K7F2().Until(seamtest.K7F2Applying))
		ended := fw.run(t.Context())
		synctest.Wait()
		stops <- syscall.SIGTSTP
		if end, err := ended(); end != flow.EndDetached || err != nil {
			t.Errorf("Run() = %d, %v; want a clean detach", end, err)
		}
	})
}

// goneOnResume is an Output on a window closed while the process was
// stopped: it reads as a terminal still, and every write after the stop
// fails.
type goneOnResume struct{ recorder }

func (g *goneOnResume) Draw(settled, block []ink.Row) error {
	if g.isClosed() {
		return errHungUp
	}
	return g.recorder.Draw(settled, block)
}

// A write that fails once the process is continued is a hangup's clean
// detach: macOS reads a closed window's terminal as one still, and fails
// the write (4.8.7).
func TestAWriteFailingOnceContinuedDetachesCleanly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fw := newFollowing(seamtest.K7F2Applying)
		fw.f.Out = &goneOnResume{}
		stops := make(chan os.Signal)
		fw.f.Keyboard.Stops = stops
		fw.f.Keyboard.Suspend = func() error { return nil }
		fw.replay(seamtest.K7F2().Until(seamtest.K7F2Applying))
		ended := fw.run(t.Context())
		synctest.Wait()
		stops <- syscall.SIGTSTP
		if end, err := ended(); end != flow.EndDetached || err != nil {
			t.Errorf("Run() = %d, %v; want a clean detach", end, err)
		}
	})
}
