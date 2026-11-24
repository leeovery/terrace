package home_test

import (
	"context"
	"io"
	"os"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/home"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terminal"
)

// Decision 76, after decision 38: after Ctrl-Z, a key typed in the shell
// once the process is back in the foreground, and read before home has
// taken the screen back, acts on nothing; one read once it has, acts.
// Continued in the foreground at once, as fg continues it, the keys are read
// again as the process goes on; continued in the background first, as bg
// does, home takes the screen back at the tick after fg.
func TestAKeyReadBeforeHomeTakesTheScreenBackActsOnNothing(t *testing.T) {
	for _, background := range []bool{false, true} {
		name := "ctrl-z, then fg"
		if background {
			name = "ctrl-z, bg, then fg"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				keys, stops := make(chan terminal.Key), make(chan os.Signal)
				var foreground atomic.Bool
				foreground.Store(true)
				var resumed atomic.Pointer[time.Time]
				stamp := func() { now := time.Now(); resumed.Store(&now) }
				s := &screen.Surface{
					Out:  io.Discard,
					Size: func() screen.Size { return screen.Size{Cols: 108, Rows: 24} },
					Now:  time.Now,
					Keyboard: flow.Keyboard{Keys: keys, Stops: stops, Suspend: func() error {
						if background {
							foreground.Store(false)
							return nil
						}
						time.Sleep(time.Hour)
						stamp()
						time.Sleep(time.Millisecond)
						return nil
					}},
					Foreground: foreground.Load,
					Resume:     func() error { stamp(); return nil },
				}
				h := home.New(nil, homeWorld())
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				done := make(chan error, 1)
				go func() { done <- s.Run(ctx, h) }()
				synctest.Wait()
				stops <- syscall.SIGTSTP
				synctest.Wait()
				var typed time.Time
				if background {
					time.Sleep(3*time.Second + time.Second/2)
					foreground.Store(true)
					time.Sleep(100 * time.Millisecond)
					typed = time.Now()
					time.Sleep(2 * time.Second)
				} else {
					time.Sleep(time.Hour + time.Second)
					typed = *resumed.Load()
				}
				synctest.Wait()
				keys <- terminal.Key{Rune: 'a', At: typed}
				synctest.Wait()
				if left := h.Left(); left.Action != home.ActionNone {
					t.Fatalf("a read at %v, before home took the screen back, left it to %+v", typed, left)
				}
				keys <- terminal.Key{Rune: 'a', At: time.Now()}
				synctest.Wait()
				if left := h.Left(); left.Action != home.ActionApply {
					t.Errorf("a read once home took the screen back left it to %+v, want it to apply vpc", left)
				}
				cancel()
				if err := <-done; err != nil {
					t.Error(err)
				}
			})
		})
	}
}

// Decision 76: s and w act on the run the frame showed under the cursor,
// never on one the world names when the key is taken: a key read before
// the frame that showed a run that came since acts on nothing; and once a
// tick has read a world with another run, with no frame drawn since, s
// shows the run the frame showed.
func TestShowAndWatchActOnTheRunTheFrameShowed(t *testing.T) {
	t.Parallel()
	size := screen.Size{Cols: 108, Rows: 24}
	held := homeWorld()
	for i, u := range held.Units {
		if u.Path == prod("platform/vpc") {
			held.Units[i].Holding = []runs.Holding{{Run: "z9z9", Verb: config.VerbApply, State: seam.StatePlanning}}
		}
	}

	t.Run("read before the frame that showed the run", func(t *testing.T) {
		t.Parallel()
		for _, key := range []rune{'s', 'w'} {
			src := &worlds{homeWorld(), held}
			h := home.New(src, src.next())
			onScreen(h, size, at1410)
			if err := h.Tick(t.Context(), at1410.Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			onScreen(h, size, at1410.Add(time.Second))
			if left, _ := h.Key(t.Context(), terminal.Key{Rune: key, At: at1410.Add(time.Second / 2)}); left {
				t.Errorf("%c read before the frame that showed z9z9 left home to %+v, want nothing", key, h.Left())
			}
		}
	})
	t.Run("after a tick, no frame drawn since", func(t *testing.T) {
		t.Parallel()
		src := &worlds{homeWorld(), held}
		h := home.New(src, src.next())
		onScreen(h, size, at1410)
		if err := h.Tick(t.Context(), at1410.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		if left, _ := h.Key(t.Context(), terminal.Key{Rune: 'w', At: at1410.Add(time.Second)}); left {
			t.Errorf("w left home to %+v, a run no frame showed, want nothing", h.Left())
		}
		left, _ := h.Key(t.Context(), terminal.Key{Rune: 's', At: at1410.Add(time.Second)})
		if want := (home.Leave{Action: home.ActionShow, Code: "b81c", Target: prod("platform/vpc")}); !left || h.Left() != want {
			t.Errorf("s left home %v to %+v, want %+v, the run the frame showed", left, h.Left(), want)
		}
	})
}
