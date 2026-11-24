package screen_test

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/terminal"
)

// stuckView is view with a Tick that holds until release closes.
type stuckView struct {
	view
	release chan struct{}
}

func (v *stuckView) Draw(size screen.Size, now time.Time) []ink.Row { return v.view.Draw(size, now) }

func (v *stuckView) Tick(context.Context, time.Time) error {
	<-v.release
	return nil
}

// Decision 38: a resize and a key both waiting as the surface comes back
// from a slow tick, the key read after the resize and before the frame at
// the new size: whichever the surface takes first, the key is thrown away.
func TestAKeyWithAResizeWaitingIsThrownAway(t *testing.T) {
	taken := 0
	for range 40 {
		synctest.Test(t, func(t *testing.T) {
			ts := newSurface()
			keys, resizes := make(chan terminal.Key, 1), make(chan os.Signal, 1)
			ts.s.Keyboard.Keys, ts.s.Resizes = keys, resizes
			v := &stuckView{release: make(chan struct{})}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ended := ts.run(ctx, v)
			synctest.Wait()
			time.Sleep(screen.TickEvery)
			synctest.Wait()
			ts.size.Store(&screen.Size{Cols: 80, Rows: 20})
			resizes <- syscall.SIGWINCH
			time.Sleep(time.Millisecond)
			keys <- terminal.Key{Rune: 'x', At: time.Now()}
			time.Sleep(time.Millisecond)
			close(v.release)
			synctest.Wait()
			taken += v.took()
			cancel()
			if err := ended(); err != nil {
				t.Error(err)
			}
		})
	}
	if taken > 0 {
		t.Errorf("a key read after a resize, before the frame at the new size, was taken %d times in 40", taken)
	}
}

// A resize the terminal came back from, to the size the frame on it was
// written at, writes the frame again whole: the terminal may have reflowed
// it meanwhile.
func TestAResizeBackToTheSameSizeWritesTheFrameAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ts := newSurface()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ended := ts.run(ctx, &view{})
		synctest.Wait()
		before := len(ts.out.String())
		ts.resizes <- syscall.SIGWINCH
		synctest.Wait()
		if got := ts.out.since(before); !strings.Contains(got, "60x20") {
			t.Errorf("after a resize the surface wrote %q, want the frame again", got)
		}
		cancel()
		if err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}

// slowWriter takes 50ms over each write, keeping when the last returned.
type slowWriter struct{ returned atomic.Pointer[time.Time] }

func (w *slowWriter) Write(p []byte) (int, error) {
	time.Sleep(50 * time.Millisecond)
	now := time.Now()
	w.returned.Store(&now)
	return len(p), nil
}

// Decision 38: the frame that takes the screen is on it once its write
// returns: a key read while it's written, the screen still the shell's,
// is thrown away; and so is a key read while the screen is the shell's,
// as after Ctrl-Z and bg.
func TestAKeyReadBeforeTheFrameIsOnTheScreenIsThrownAway(t *testing.T) {
	t.Run("read while the first frame is written", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ts := newSurface()
			out := &slowWriter{}
			ts.s.Out = out
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			v := &view{}
			ended := ts.run(ctx, v)
			time.Sleep(75 * time.Millisecond)
			read := time.Now()
			synctest.Wait()
			ts.keys <- terminal.Key{Rune: 'x', At: read}
			synctest.Wait()
			if v.took() != 0 || !read.Before(*out.returned.Load()) {
				t.Errorf("a key read at %v, the frame's write returning at %v, was taken %d times; want none", read, *out.returned.Load(), v.took())
			}
			cancel()
			if err := ended(); err != nil {
				t.Fatal(err)
			}
		})
	})
	t.Run("read while the screen is the shell's", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ts := newSurface()
			ts.background.Store(true)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			v := &view{}
			ended := ts.run(ctx, v)
			synctest.Wait()
			ts.stops <- syscall.SIGTSTP
			synctest.Wait()
			ts.keys <- terminal.Key{Rune: 'x', At: time.Now()}
			synctest.Wait()
			if v.took() != 0 {
				t.Errorf("a key read while the screen was the shell's was taken %d times, want none", v.took())
			}
			cancel()
			if err := ended(); err != nil {
				t.Fatal(err)
			}
		})
	})
}

// Decision 38: a key read once the terminal was resized, its SIGWINCH not
// yet on the channel, is thrown away: the size the frame was written at
// says the screen moved.
func TestAKeyReadBeforeItsResizesSignalIsThrownAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ts := newSurface()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		v := &view{}
		ended := ts.run(ctx, v)
		synctest.Wait()
		time.Sleep(10 * time.Millisecond)
		ts.size.Store(&screen.Size{Cols: 80, Rows: 20})
		ts.keys <- terminal.Key{Rune: 'x', At: time.Now()}
		synctest.Wait()
		if v.took() != 0 {
			t.Errorf("a key read after a resize whose SIGWINCH hadn't come was taken %d times, want none", v.took())
		}
		cancel()
		if err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}
