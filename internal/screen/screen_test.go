package screen_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/terminal"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// view is a view that draws one row saying its size; it keeps how often
// it was told of the time and the keys it took, and is done on q.
type view struct {
	mu     sync.Mutex
	ticks  int
	taken  []terminal.Key
	panics bool
	fails  error
}

func (v *view) Draw(size screen.Size, _ time.Time) []ink.Row {
	if v.panics {
		panic("drawn")
	}
	var row ink.Row
	row.Put(0, fmt.Sprintf("%dx%d", size.Cols, size.Rows), ink.Plain)
	return []ink.Row{row}
}

func (v *view) Key(_ context.Context, k terminal.Key) (bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.taken = append(v.taken, k)
	return k.Kind == terminal.KeyRune && k.Rune == 'q', v.fails
}

func (v *view) took() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return len(v.taken)
}

func (v *view) Tick(context.Context, time.Time) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.ticks++
	return nil
}

func (v *view) ticked() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.ticks
}

// terminalOut is what the surface wrote, safe to read as it writes, and
// failing every write once broken.
type terminalOut struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	broken bool
}

func (o *terminalOut) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.broken {
		return 0, syscall.EIO
	}
	return o.buf.Write(p)
}

func (o *terminalOut) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

func (o *terminalOut) since(n int) string { return o.String()[n:] }

// surface is a surface on a terminal of size, with its keys, stops and
// resizes, the suspends and resumes it made, and whether the process is
// in the foreground.
type surface struct {
	s          *screen.Surface
	out        *terminalOut
	keys       chan terminal.Key
	stops      chan os.Signal
	resizes    chan os.Signal
	size       atomic.Pointer[screen.Size]
	background atomic.Bool
	hangsUp    atomic.Bool
	suspends   atomic.Int32
	resumes    atomic.Int32
	// fenced is what was written as the keys were each fenced.
	fenced []string
}

func newSurface() *surface {
	ts := &surface{
		out: &terminalOut{}, keys: make(chan terminal.Key), stops: make(chan os.Signal), resizes: make(chan os.Signal),
	}
	ts.size.Store(&screen.Size{Cols: 60, Rows: 20})
	ts.s = &screen.Surface{
		Out:  ts.out,
		Size: func() screen.Size { return *ts.size.Load() },
		Now:  time.Now,
		Keyboard: flow.Keyboard{
			Keys:  ts.keys,
			Stops: ts.stops,
			Suspend: func() error {
				ts.suspends.Add(1)
				if ts.hangsUp.Load() {
					return terminal.ErrHungUp
				}
				return nil
			},
			Fence: func() error {
				ts.fenced = append(ts.fenced, ts.out.String())
				return nil
			},
		},
		Resizes:    ts.resizes,
		Foreground: func() bool { return !ts.background.Load() },
		Resume:     func() error { ts.resumes.Add(1); return nil },
	}
	return ts
}

// run runs the surface on v, and is what it returned once it has.
func (ts *surface) run(ctx context.Context, v screen.View) func() error {
	var err error
	done := make(chan struct{})
	go func() {
		defer close(done)
		err = ts.s.Run(ctx, v)
	}()
	return func() error {
		<-done
		return err
	}
}

// frame is what Write writes for a view of one row reading text on a
// terminal of size.
func frame(text string, size screen.Size) string {
	var row ink.Row
	row.Put(0, text, ink.Plain)
	return screen.Write([]ink.Row{row}, size, ink.Palette{})
}

// The surface's writes, by their exact bytes: the alternate screen
// entered and the cursor hidden, each frame from the top left, each row
// drawn and the rest of it erased, the screen erased from the row after
// the last, held together as one; and on leaving, the alternate screen left and the cursor shown.
func TestTheSurfaceWritesByTheirBytes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ts := newSurface()
		ended := ts.run(t.Context(), &view{})
		synctest.Wait()
		ts.keys <- terminal.Key{Rune: 'q', At: time.Now()}
		if err := ended(); err != nil {
			t.Fatal(err)
		}
		drawn := "\x1b[?2026h\x1b[H60x20\x1b[K\r\n\x1b[J\x1b[?2026l"
		if got := frame("60x20", screen.Size{Cols: 60, Rows: 20}); got != drawn {
			t.Errorf("a frame writes %q, want %q", got, drawn)
		}
		want := "\x1b[?1049h\x1b[?25l" + drawn + "\x1b[?1049l\x1b[?25h"
		if got := ts.out.String(); got != want {
			t.Errorf("wrote %q, want %q", got, want)
		}
	})
}

// However the surface ends, the terminal is left as it was: the view
// done, as q, Esc and Ctrl-C leave it; the context ended, as a signal
// ends it; the view's error; and a panic, which goes on once the terminal
// is put back. A terminal that hung up as a signal ended the view is no
// failure, though it takes no write.
func TestTheSurfaceLeavesTheTerminalAsItWasHoweverItEnds(t *testing.T) {
	failed := errors.New("the record can't be read")
	tests := []struct {
		name  string
		view  *view
		end   func(ts *surface, cancel context.CancelFunc)
		err   error
		panic bool
		left  bool
	}{
		{"the view done", &view{}, func(ts *surface, _ context.CancelFunc) { ts.keys <- terminal.Key{Rune: 'q', At: time.Now()} }, nil, false, true},
		{"a signal", &view{}, func(_ *surface, cancel context.CancelFunc) { cancel() }, nil, false, true},
		{"the view's error", &view{fails: failed}, func(ts *surface, _ context.CancelFunc) { ts.keys <- terminal.Key{Rune: 'x', At: time.Now()} }, failed, false, true},
		{"a hangup", &view{}, func(ts *surface, cancel context.CancelFunc) {
			ts.out.mu.Lock()
			ts.out.broken = true
			ts.out.mu.Unlock()
			cancel()
		}, nil, false, false},
		{"a panic", &view{panics: true}, nil, nil, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ts := newSurface()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tt.panic {
					func() {
						defer func() {
							if recover() == nil {
								t.Error("the view's panic didn't go on")
							}
						}()
						_ = ts.s.Run(ctx, tt.view)
					}()
				} else {
					ended := ts.run(ctx, tt.view)
					synctest.Wait()
					tt.end(ts, cancel)
					if err := ended(); !errors.Is(err, tt.err) {
						t.Errorf("Run() = %v, want %v", err, tt.err)
					}
				}
				got := ts.out.String()
				if !strings.HasPrefix(got, screen.Enter) || strings.HasSuffix(got, screen.Leave) != tt.left {
					t.Errorf("wrote %q, want it to take the alternate screen, and give it back: %t", got, tt.left)
				}
			})
		})
	}
}

// A resize draws the view again at once, at the terminal's new size: laid
// out at the least width, and the terminal's own height however short,
// and cut to what fits.
func TestAResizeDrawsTheViewAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ts := newSurface()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ended := ts.run(ctx, &view{})
		synctest.Wait()
		for _, size := range []screen.Size{{Cols: 100, Rows: 30}, {Cols: 40, Rows: 5}} {
			ts.size.Store(&size)
			ts.resizes <- syscall.SIGWINCH
			synctest.Wait()
			laid := size.Laid()
			want := frame(fmt.Sprintf("%dx%d", laid.Cols, laid.Rows), size)
			if got := ts.out.String(); !strings.HasSuffix(got, want) {
				t.Errorf("resized to %dx%d, last wrote …%q, want %q", size.Cols, size.Rows, got[max(len(got)-60, 0):], want)
			}
		}
		if laid := (screen.Size{Cols: 40, Rows: 5}).Laid(); laid != (screen.Size{Cols: 52, Rows: 5}) {
			t.Errorf("40x5 is laid out at %v, want 52x5", laid)
		}
		cancel()
		if err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}

// Ctrl-Z gives the terminal back before the process stops, and once it's
// continued, the view is read afresh, then drawn from nothing on the
// alternate screen taken again.
func TestCtrlZGivesTheTerminalBackThenDrawsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ts := newSurface()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		v := &view{}
		ended := ts.run(ctx, v)
		synctest.Wait()
		before := len(ts.out.String())
		ts.stops <- syscall.SIGTSTP
		synctest.Wait()
		want := screen.Leave + screen.Enter + frame("60x20", screen.Size{Cols: 60, Rows: 20})
		if got := ts.out.since(before); got != want {
			t.Errorf("Ctrl-Z wrote %q, want %q", got, want)
		}
		if n := ts.suspends.Load(); n != 1 || v.ticked() != 1 {
			t.Errorf("the process was stopped %d times and the view read %d; want once each", n, v.ticked())
		}
		if len(ts.fenced) != 2 {
			t.Errorf("the keys were fenced %d times, want twice: once the first frame was written, and once the frame after fg was", len(ts.fenced))
		}
		cancel()
		if err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}

// Continued in the background after Ctrl-Z, as bg continues it, the
// process leaves the screen to the shell, drawing nothing; brought back
// to the foreground, it reads its keys again, takes the screen and draws
// the view afresh.
func TestCtrlZThenBgLeavesTheScreenToTheShell(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ts := newSurface()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ended := ts.run(ctx, &view{})
		synctest.Wait()
		ts.background.Store(true)
		ts.stops <- syscall.SIGTSTP
		synctest.Wait()
		before := len(ts.out.String())
		time.Sleep(3 * screen.TickEvery)
		synctest.Wait()
		if got := ts.out.since(before); got != "" {
			t.Errorf("in the background, the surface wrote %q, want nothing", got)
		}
		ts.background.Store(false)
		time.Sleep(screen.TickEvery)
		synctest.Wait()
		if got := ts.out.since(before); !strings.HasPrefix(got, screen.Enter) || !strings.Contains(got, "60x20") {
			t.Errorf("back in the foreground, the surface wrote %q, want the screen taken and the view drawn", got)
		}
		if ts.resumes.Load() != 1 {
			t.Errorf("back in the foreground, keys resumed %d times, want once", ts.resumes.Load())
		}
		cancel()
		if err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}

// Each second the view is told of the time; a frame the same as the last
// isn't written again.
func TestAFrameTheSameIsNotWrittenAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ts := newSurface()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		v := &view{}
		ended := ts.run(ctx, v)
		time.Sleep(3*screen.TickEvery + time.Millisecond)
		synctest.Wait()
		if v.ticked() != 3 || strings.Count(ts.out.String(), "\x1b[H") != 1 {
			t.Errorf("3 seconds on, told %d times and written %d; want 3, and written once", v.ticked(), strings.Count(ts.out.String(), "\x1b[H"))
		}
		cancel()
		if err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}

// A row that fills the screen's width keeps its last cell, in the middle
// and at the foot, as a terminal draws it, its cursor waiting to wrap
// there; a frame of fewer rows than the last erases those under it.
func TestAFullWidthRowKeepsItsLastCell(t *testing.T) {
	rowsOf := func(texts ...string) []ink.Row {
		rows := make([]ink.Row, len(texts))
		for i, s := range texts {
			rows[i].Put(0, s, ink.Plain)
		}
		return rows
	}
	tests := []struct {
		name   string
		frames [][]ink.Row
		want   []string
	}{
		{"full rows in the middle and at the foot", [][]ink.Row{rowsOf("0123456789", "ab", "ABCDEFGHIJ")},
			[]string{"0123456789", "ab", "ABCDEFGHIJ"}},
		{"a full last row above rows erased", [][]ink.Row{rowsOf("xxxxxxxxxx", "xxxxxxxxxx", "xxxxxxxxxx"), rowsOf("ab", "ABCDEFGHIJ")},
			[]string{"ab", "ABCDEFGHIJ", ""}},
	}
	size := screen.Size{Cols: 10, Rows: 3}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			term := frametest.NewFullScreen(size.Cols, size.Rows)
			written := screen.Enter
			for _, f := range tt.frames {
				written += screen.Write(f, size, ink.Palette{})
			}
			if _, err := term.Write([]byte(written)); err != nil {
				t.Fatal(err)
			}
			if got := term.Screen(); !slices.Equal(got, tt.want) {
				t.Errorf("the screen reads %q, want %q", got, tt.want)
			}
		})
	}
}

// A terminal that hangs up while the process is stopped ends the view as
// done, no failure, and the screen, given back for Ctrl-Z, isn't given
// back again; nor is it once the process, continued in the background,
// ends there.
func TestAScreenGivenBackIsntGivenBackAgain(t *testing.T) {
	tests := []struct {
		name       string
		hangsUp    bool
		background bool
	}{
		{"a hang-up while stopped", true, false},
		{"an end in the background", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ts := newSurface()
				ts.hangsUp.Store(tt.hangsUp)
				ts.background.Store(tt.background)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				ended := ts.run(ctx, &view{})
				synctest.Wait()
				ts.stops <- syscall.SIGTSTP
				synctest.Wait()
				cancel()
				if err := ended(); err != nil {
					t.Errorf("Run() = %v, want nil", err)
				}
				if got := ts.out.String(); strings.Count(got, screen.Leave) != 1 || !strings.HasSuffix(got, screen.Leave) {
					t.Errorf("wrote %q, want the screen given back once, for Ctrl-Z", got)
				}
			})
		})
	}
}

// Decision 76: every key typed before the view's first frame could be seen
// is thrown away, the keys fenced once that frame is written, and only
// then.
func TestTheKeysAreFencedOnceTheFirstFrameIsWritten(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ts := newSurface()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ended := ts.run(ctx, &view{})
		synctest.Wait()
		ts.keys <- terminal.Key{Rune: 'x'}
		synctest.Wait()
		cancel()
		if err := ended(); err != nil {
			t.Fatal(err)
		}
		want := screen.Enter + frame("60x20", screen.Size{Cols: 60, Rows: 20})
		if len(ts.fenced) != 1 || ts.fenced[0] != want {
			t.Errorf("the keys were fenced as %q was written, want once, as %q was", ts.fenced, want)
		}
	})
}

// Decision 76, after decision 38: a key read before the frame that took the
// screen was on it is thrown away, whatever the key: typed ahead of the
// first frame, q, / and an arrow among them; or read as the terminal was
// resized, before the frame at its new size. A key read after, the view
// takes.
func TestAKeyReadBeforeTheFrameThatTookTheScreenIsThrownAway(t *testing.T) {
	tests := []struct {
		name string
		// before sends keys read before the frame that took the screen.
		before func(ts *surface, at time.Time)
	}{
		{"typed ahead of the first frame", func(ts *surface, at time.Time) {
			for _, k := range []terminal.Key{{Rune: 'q'}, {Rune: '/'}, {Kind: terminal.KeyDown}} {
				k.At = at.Add(-time.Second)
				ts.keys <- k
			}
		}},
		{"read as the terminal was resized", func(ts *surface, at time.Time) {
			time.Sleep(time.Millisecond)
			ts.resizes <- syscall.SIGWINCH
			ts.keys <- terminal.Key{Rune: 'q', At: at.Add(time.Millisecond / 2)}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ts := newSurface()
				ts.resizes = make(chan os.Signal, 1)
				ts.s.Resizes = ts.resizes
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				v := &view{}
				ended := ts.run(ctx, v)
				synctest.Wait()
				tt.before(ts, time.Now())
				synctest.Wait()
				if n := v.took(); n != 0 {
					t.Errorf("the view took %d keys read before the frame that took the screen, want none", n)
				}
				ts.keys <- terminal.Key{Rune: 'q', At: time.Now()}
				if err := ended(); err != nil || v.took() != 1 {
					t.Errorf("q read once the frame was on screen: Run() = %v, the view took %d keys; want it done on q", err, v.took())
				}
			})
		})
	}
}

// busyView is a view that draws the time it's drawn at, so each draw
// writes, and says it's busy while busy is set; it counts its draws.
type busyView struct {
	view
	busy  atomic.Bool
	draws atomic.Int32
}

func (v *busyView) Draw(_ screen.Size, now time.Time) []ink.Row {
	v.draws.Add(1)
	var row ink.Row
	row.Put(0, now.Format(time.StampMilli), ink.Plain)
	return []ink.Row{row}
}

func (v *busyView) Busy() bool { return v.busy.Load() }

// Decision 85: while a view shows something under way, the surface draws
// it at every spinner frame; once nothing is, only as it's told of the
// time, each second.
func TestABusyViewIsDrawnAtEverySpinnerFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ts := newSurface()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		v := &busyView{}
		v.busy.Store(true)
		ended := ts.run(ctx, v)
		synctest.Wait()

		time.Sleep(10*flow.SpinnerFrame + time.Millisecond)
		synctest.Wait()
		if got := v.draws.Load(); got != 11 {
			t.Errorf("busy for 10 spinner frames, drawn %d times, want 11: the first, then each frame", got)
		}

		v.busy.Store(false)
		time.Sleep(screen.TickEvery)
		synctest.Wait()
		was := v.draws.Load()
		time.Sleep(2 * screen.TickEvery)
		synctest.Wait()
		if got := v.draws.Load() - was; got != 2 {
			t.Errorf("idle for 2 seconds, drawn %d times, want 2: one a second", got)
		}
		cancel()
		if err := ended(); err != nil {
			t.Fatal(err)
		}
	})
}
