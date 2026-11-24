package home_test

import (
	"context"
	"os"
	"slices"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/home"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terminal"
)

// slowOut is a terminal whose writes take 50ms once slow is set, as a busy
// terminal or an ssh link makes them.
type slowOut struct{ slow atomic.Bool }

func (o *slowOut) Write(p []byte) (int, error) {
	if o.slow.Load() {
		time.Sleep(50 * time.Millisecond)
	}
	return len(p), nil
}

// slowTerminal is a terminal writing to out, its size size, 108x24 where
// nil, resized through resizes.
type slowTerminal struct {
	out     *slowOut
	size    func() screen.Size
	resizes chan os.Signal
}

// run runs home over src, its world first w, on a surface on st until the
// test ends; and is the home, and a channel to type at it.
func (st slowTerminal) run(t *testing.T, src home.Source, w home.World) (*home.Home, chan<- terminal.Key) {
	t.Helper()
	keys := make(chan terminal.Key)
	size := st.size
	if size == nil {
		size = func() screen.Size { return screen.Size{Cols: 108, Rows: 24} }
	}
	s := &screen.Surface{Out: st.out, Size: size, Now: time.Now, Keyboard: flow.Keyboard{Keys: keys}, Resizes: st.resizes}
	h := home.New(src, w)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx, h) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return h, keys
}

// Decision 76: what an action key acts on is what the frame on the screen
// showed, from the moment its write returned: a key read while the frame
// that first shows something new is still being written acts on nothing,
// the frame before it being what's on the screen. The new comes by a move,
// by a tick bringing a run, and by a tick taking the cursor's unit away.
func TestAKeyReadWhileItsFrameIsWrittenActsOnNothing(t *testing.T) {
	held := homeWorld()
	for i, u := range held.Units {
		if u.Path == prod("platform/vpc") {
			held.Units[i].Holding = []runs.Holding{{Run: "z9z9", Verb: config.VerbApply, State: seam.StatePlanning}}
		}
	}
	gone := homeWorld()
	gone.Units = slices.DeleteFunc(gone.Units, func(u lists.Unit) bool { return u.Path == prod("platform/vpc") })
	tests := []struct {
		name  string
		then  home.World
		moved terminal.Key
		key   rune
	}{
		{"after a move", homeWorld(), terminal.Key{Kind: terminal.KeyLeft}, 'a'},
		{"after a tick brought a run", held, terminal.Key{}, 's'},
		{"after a tick took the unit away", gone, terminal.Key{}, 'a'},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				out := &slowOut{}
				src := &worlds{homeWorld(), tt.then}
				h, keys := slowTerminal{out: out}.run(t, src, src.next())
				synctest.Wait()
				time.Sleep(time.Second / 2)
				out.slow.Store(true)
				if tt.moved.Kind == terminal.KeyLeft {
					tt.moved.At = time.Now()
					keys <- tt.moved
				} else {
					time.Sleep(time.Second / 2)
				}
				time.Sleep(10 * time.Millisecond)
				keys <- terminal.Key{Rune: tt.key, At: time.Now()}
				synctest.Wait()
				if left := h.Left(); left.Action != home.ActionNone {
					t.Errorf("%c read while the frame showing what's new was written left home to %+v, want nothing", tt.key, left)
				}
			})
		})
	}
}

// Decision 76: a run starting on the row under the cursor doesn't stop a
// or p acting on the row, plainly on the screen all along; nor does the
// clock drawing the frame again, unchanged under the cursor, stop a key
// read before it.
func TestAnActionKeysTimeIsItsTargetsOwn(t *testing.T) {
	t.Parallel()
	size := screen.Size{Cols: 108, Rows: 24}
	held := homeWorld()
	for i, u := range held.Units {
		if u.Path == prod("platform/vpc") {
			held.Units[i].Holding = []runs.Holding{{Run: "z9z9", Verb: config.VerbApply, State: seam.StatePlanning}}
		}
	}
	src := &worlds{homeWorld(), held}
	h := home.New(src, src.next())
	onScreen(h, size, at1410)
	onScreen(h, size, at1410.Add(time.Second))
	if err := h.Tick(t.Context(), at1410.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	onScreen(h, size, at1410.Add(2*time.Second))
	readBefore := terminal.Key{At: at1410.Add(time.Second / 2), Kind: terminal.KeyRune}
	readBefore.Rune = 's'
	if left, _ := h.Key(t.Context(), readBefore); left {
		t.Errorf("s read before the frame that showed z9z9 left home to %+v, want nothing", h.Left())
	}
	readBefore.Rune = 'a'
	if left, _ := h.Key(t.Context(), readBefore); !left || h.Left().Target != prod("platform/vpc") {
		t.Errorf("a read once vpc was on the screen, before frames the clock and z9z9 drew, left %v to %+v; want it to apply vpc", left, h.Left())
	}
}

// Decision 38: a key read once the terminal was resized, before any frame
// at its new size, acts on nothing, whichever the surface takes first.
func TestAKeyReadAfterAResizeBeforeItsFrameActsOnNothing(t *testing.T) {
	for range 24 {
		synctest.Test(t, func(t *testing.T) {
			var rows atomic.Int32
			rows.Store(24)
			resizes := make(chan os.Signal, 1)
			st := slowTerminal{out: &slowOut{}, resizes: resizes,
				size: func() screen.Size { return screen.Size{Cols: 108, Rows: int(rows.Load())} }}
			h, keys := st.run(t, &slowSource{homeWorld()}, homeWorld())
			synctest.Wait()
			time.Sleep(time.Second + 50*time.Millisecond)
			rows.Store(20)
			resizes <- syscall.SIGWINCH
			time.Sleep(10 * time.Millisecond)
			keys <- terminal.Key{Rune: 'a', At: time.Now()}
			synctest.Wait()
			if left := h.Left(); left.Action != home.ActionNone {
				t.Errorf("a read after the resize, before a frame at the new size, left home to %+v", left)
			}
		})
	}
}

// slowSource is a source whose reads take 100ms.
type slowSource struct{ w home.World }

func (s *slowSource) World(context.Context) (home.World, error) {
	time.Sleep(100 * time.Millisecond)
	return s.w, nil
}
