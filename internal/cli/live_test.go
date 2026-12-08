package cli_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terminal"
)

// screen is a terminal for a run's view: its size, its background, keys
// that never come, and Ctrl-Z, never pressed. A background job's screen
// gives no keys. It counts the times its background is asked alone, and
// whether the context it was last asked under had ended.
type screen struct {
	cols, rows int
	bg         *ink.RGB
	background bool
	// sentBack is whether the job is in the terminal's background now, as
	// & and bg leave it, which a test changes as the command runs.
	sentBack   atomic.Bool
	keys       *keys
	stops      *stops
	asked      int
	askedEnded bool
	// ctrlZ is the person's Ctrl-Z, where it's set, and suspended what's
	// done as each is answered, the process stopping.
	ctrlZ     chan os.Signal
	suspended func()

	// mu guards opened, taken and hushes: every keys, Ctrl-Z and hushing
	// of the terminal taken, in turn.
	mu     sync.Mutex
	opened []*keys
	taken  []*stops
	hushes []*hush
}

// givenBack reports whether keys were read and Ctrl-Z taken, and every
// one of them given back since.
func (s *screen) givenBack() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.opened) == 0 || len(s.taken) == 0 {
		return false
	}
	for _, k := range s.opened {
		if !k.closed.Load() {
			return false
		}
	}
	for _, st := range s.taken {
		if !st.released.Load() {
			return false
		}
	}
	return true
}

// handedOn reports whether keys were read and Ctrl-Z taken more than once
// each, every one given back but the last, which is held: what took them
// before gave them back to what holds them now.
func (s *screen) handedOn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.opened) < 2 || len(s.taken) < 2 {
		return false
	}
	for i, k := range s.opened {
		if k.closed.Load() == (i == len(s.opened)-1) {
			return false
		}
	}
	for i, st := range s.taken {
		if st.released.Load() == (i == len(s.taken)-1) {
			return false
		}
	}
	return true
}

func (s *screen) Background(ctx context.Context) (ink.RGB, bool, error) {
	s.asked++
	s.askedEnded = ctx.Err() != nil
	if s.bg == nil || !s.Foreground() {
		return ink.RGB{}, false, nil
	}
	return *s.bg, true, nil
}

func (s *screen) Size() (int, int) { return s.cols, s.rows }

func (s *screen) Foreground() bool { return !s.background && !s.sentBack.Load() }

func (s *screen) TakeStops() terminal.StopSource {
	s.stops = &stops{c: s.ctrlZ, suspended: s.suspended}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.taken = append(s.taken, s.stops)
	return s.stops
}

// stops is Ctrl-Z, pressed where c is set, that knows whether it was
// handed back; suspended is done as each is answered, where it's set.
type stops struct {
	c         chan os.Signal
	suspended func()
	released  atomic.Bool
}

func (s *stops) C() <-chan os.Signal { return s.c }

func (s *stops) Suspend(keys terminal.Pauser) error {
	if keys != nil {
		_ = keys.Pause() // the fakes' never fail
	}
	if s.suspended != nil {
		s.suspended()
	}
	if keys != nil {
		return keys.Resume()
	}
	return nil
}

func (s *screen) Hush() terminal.Hushing {
	h := &hush{foreground: s.Foreground}
	h.on.Store(s.Foreground())
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hushes = append(s.hushes, h)
	return h
}

// hushed reports whether the terminal is hushed now.
func (s *screen) hushed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range s.hushes {
		if h.on.Load() {
			return true
		}
	}
	return false
}

// claimed reports whether the terminal was hushed or its keys read.
func (s *screen) claimed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.hushes) > 0 || len(s.opened) > 0
}

// hushedThenPutBack reports whether the terminal was hushed, and every
// hushing of it put back since.
func (s *screen) hushedThenPutBack() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.hushes) == 0 {
		return false
	}
	for _, h := range s.hushes {
		if !h.closed.Load() || h.on.Load() {
			return false
		}
	}
	return true
}

// typed is keys typed at the terminal, written to term as the terminal
// echoes them, an Enter a new line, unless it's hushed.
func (s *screen) typed(term io.Writer, keys string) {
	if s.hushed() {
		return
	}
	_, _ = io.WriteString(term, strings.ReplaceAll(keys, "\r", "\r\n")) // the fake terminal takes every write
}

// hush is a hushing of a terminal: on while it's hushed, and closed once
// it's put back for good; foreground is whether the job is in the
// terminal's foreground, where alone it's hushed.
type hush struct {
	on, closed atomic.Bool
	foreground func() bool
}

func (h *hush) Back() (bool, error) {
	if h.on.Load() || h.closed.Load() || !h.foreground() {
		return false, nil
	}
	h.on.Store(true)
	return true, nil
}

func (h *hush) Pause() error {
	h.on.Store(false)
	return nil
}

func (h *hush) Resume() error {
	h.on.Store(h.foreground() && !h.closed.Load())
	return nil
}

func (h *hush) Close() error {
	h.on.Store(false)
	h.closed.Store(true)
	return nil
}

func (s *stops) Release() { s.released.Store(true) }

func (s *screen) OpenKeys(ask terminal.Ask) (terminal.KeySource, error) {
	if !s.Foreground() {
		return nil, terminal.ErrBackground
	}
	s.keys = &keys{c: make(chan terminal.Key), ask: ask}
	if ask == terminal.AskBackground {
		s.keys.bg = s.bg
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.opened = append(s.opened, s.keys)
	return s.keys, nil
}

// keys are a terminal's keys, none typed, that know what the terminal was
// asked and whether they were put back.
type keys struct {
	c      chan terminal.Key
	bg     *ink.RGB
	ask    terminal.Ask
	closed atomic.Bool
}

func (k *keys) C() <-chan terminal.Key { return k.c }

func (*keys) Fence() error { return nil }

func (k *keys) Pause() error { return nil }

func (k *keys) Resume() error { return nil }

func (*keys) Back() (bool, error) { return false, nil }

func (k *keys) Background() (ink.RGB, bool) {
	if k.bg == nil {
		return ink.RGB{}, false
	}
	return *k.bg, true
}

func (k *keys) Close() error {
	k.closed.Store(true)
	return nil
}

// drawnOut is a command's stdout that says when a live block is first
// drawn on it, the cursor hidden; where mark is set, once mark is drawn
// too, as a run's code is by its own view, never by the start's display
// before it.
type drawnOut struct {
	mu    sync.Mutex
	b     bytes.Buffer
	shown chan struct{}
	once  sync.Once
	mark  string
}

func (o *drawnOut) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	n, err := o.b.Write(p)
	drawn := o.b.Bytes()
	if bytes.Contains(drawn, []byte(hideCursor)) && bytes.Contains(drawn, []byte(o.mark)) {
		o.once.Do(func() { close(o.shown) })
	}
	return n, err
}

func (o *drawnOut) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.String()
}

const (
	hideCursor = "\x1b[?25l"
	showCursor = "\x1b[?25h"
)

// live runs a plan in a terminal in w, its units planned as it starts and
// its close recorded once its run's view is up, and is its exit status
// and stdout. The start's display hides the cursor before the run's view
// draws, while the run is still being made, so the view is known by the
// run's code.
func live(t *testing.T, w *world) (int, string) {
	t.Helper()
	w.terminals = cli.Terminals{Stdin: true, Stdout: true}
	w.launcher.then = planned(seam.RunFinished{})[:4]
	out := &drawnOut{shown: make(chan struct{}), mark: "k7f2"}
	ctx, cancel := context.WithTimeout(t.Context(), liveWithin)
	defer cancel()
	alongside(t, func() {
		select {
		case <-out.shown:
		case <-ctx.Done():
			return
		}
		run, err := w.store.Run("k7f2")
		if err != nil {
			t.Error(err)
			return
		}
		w.appendIn(context.WithoutCancel(ctx), run, seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: 9 * time.Second})
	})
	root := cli.NewRootCommand(w.deps())
	root.SetOut(out)
	root.SetErr(io.Discard)
	code := cli.Execute(ctx, root, []string{"plan", "acme-prod/production"}, cli.Shower{Stderr: io.Discard, Zone: zone})
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("the run's view never closed within %s; it drew:\n%q", liveWithin, out.String())
	}
	return code, out.String()
}

// liveWithin is how long live gives a run's view to draw and close, far
// longer than it takes, so a view that never does fails rather than hangs.
const liveWithin = 30 * time.Second

// 4.1.6, 8.2.1: in a terminal, the command that starts a run shows it live:
// the cursor hidden and the block redrawn in place, then, as the run
// closes, the block erased, the cursor shown again, the terminal's keys
// put back and Ctrl-Z handed back.
func TestAStartInATerminalShowsItsRunLive(t *testing.T) {
	w := newWorld(t)
	scr := &screen{cols: 108, rows: 40}
	w.screen = scr
	w.env = map[string]string{"COLORTERM": "truecolor", "TERM": "xterm-256color"}

	code, out := live(t, w)

	if code != 0 {
		t.Errorf("terrace plan = %d, want 0", code)
	}
	for _, want := range []string{hideCursor, "\x1b[J", "\x1b[0;38;2;98;163;251m", showCursor, "planned 14:00 · 1 change"} {
		if !strings.Contains(out, want) {
			t.Errorf("terrace plan wrote no %q, want the live block drawn in colour, then the close:\n%q", want, out)
		}
	}
	if strings.LastIndex(out, showCursor) < strings.LastIndex(out, hideCursor) {
		t.Errorf("terrace plan left the cursor hidden:\n%q", out)
	}
	if scr.keys == nil || !scr.keys.closed.Load() {
		t.Error("the terminal's keys weren't read and put back")
	}
	if scr.stops == nil || !scr.stops.released.Load() {
		t.Error("Ctrl-Z wasn't taken for the view and handed back")
	}
}

// Without room for a block, or in a dumb terminal, rows settle as plain
// output has them, in colour, with no block; the keys are still read, so
// Ctrl-C asks its question below the rows, but a dumb terminal is never
// asked anything, its background or the question's fence, nor set to
// bracketed paste. Where stdin is no terminal, or the process is in its
// background, no key is read, and the view goes on without
// (design/terminal-ui.md, "Narrow, short or dumb terminals", "NO_COLOR";
// spec 4.8.1).
func TestATerminalsViewKeepsToItsRoomAndSettings(t *testing.T) {
	const xterm = "xterm-256color"
	tests := []struct {
		name     string
		scr      *screen
		term     string
		stdin    bool
		wantKeys bool
		wantAsk  terminal.Ask
	}{
		{"too narrow", &screen{cols: 51, rows: 40}, xterm, true, true, terminal.AskBackground},
		{"too short", &screen{cols: 108, rows: 9}, xterm, true, true, terminal.AskBackground},
		{"dumb", &screen{cols: 108, rows: 40}, "dumb", true, true, terminal.AskNothing},
		{"stdin no terminal", &screen{cols: 51, rows: 40}, xterm, false, false, terminal.AskNothing},
		{"a background job", &screen{cols: 51, rows: 40, background: true}, xterm, true, false, terminal.AskNothing},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.screen, w.env, w.terminals = tt.scr, map[string]string{"TERM": tt.term}, cli.Terminals{Stdin: tt.stdin, Stdout: true}
			w.launcher.then = planned(seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: 9 * time.Second})

			code, out, _ := w.terrace("plan", "acme-prod/production")

			if code != 0 || strings.Contains(out, hideCursor) || strings.Contains(out, "\x1b[J") || !strings.Contains(out, "\x1b[0;1m") {
				t.Errorf("terrace plan = %d, %q; want its rows settled in colour, with no block", code, out)
			}
			if got := tt.scr.keys != nil; got != tt.wantKeys {
				t.Errorf("the terminal's keys read = %t, want %t", got, tt.wantKeys)
			}
			if tt.scr.keys != nil && tt.scr.keys.ask != tt.wantAsk {
				t.Errorf("the terminal was asked %d, want %d", tt.scr.keys.ask, tt.wantAsk)
			}
		})
	}
	t.Run("NO_COLOR", func(t *testing.T) {
		w := newWorld(t)
		scr := &screen{cols: 108, rows: 40}
		w.screen, w.env = scr, map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1"}

		code, out := live(t, w)

		if code != 0 || !strings.Contains(out, hideCursor) || strings.Contains(out, "\x1b[0") {
			t.Errorf("terrace plan = %d, %q; want the live block with no colour", code, out)
		}
		if scr.keys.ask != terminal.AskAttributes {
			t.Errorf("the terminal was asked %d, want its attributes alone, as the question's fence", scr.keys.ask)
		}
	})
}

// The accent's shade is the terminal's background's, else COLORFGBG's,
// else dark (8.3.2).
func TestTheAccentTakesTheTerminalsShade(t *testing.T) {
	light := ink.RGB{R: 0xf6, G: 0xf2, B: 0xee}
	tests := []struct {
		name string
		bg   *ink.RGB
		env  map[string]string
		want string
	}{
		{"a light background answered", &light, map[string]string{"COLORFGBG": "15;0"}, "38;2;41;107;189"},
		{"no answer, COLORFGBG light", nil, map[string]string{"COLORFGBG": "0;15"}, "38;2;41;107;189"},
		{"neither", nil, nil, "38;2;98;163;251"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.screen = &screen{cols: 108, rows: 40, bg: tt.bg}
			w.env = map[string]string{"COLORTERM": "truecolor"}
			maps.Copy(w.env, tt.env)
			if _, out := live(t, w); !strings.Contains(out, tt.want) {
				t.Errorf("the accent isn't drawn as %s:\n%q", tt.want, out)
			}
		})
	}
}
