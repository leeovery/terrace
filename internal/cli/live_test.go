package cli_test

import (
	"bytes"
	"io"
	"maps"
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

// screen is a terminal for a run's view: its size, its background, and keys
// that never come.
type screen struct {
	cols, rows int
	bg         *ink.RGB
	keys       *keys
}

func (s *screen) Size() (int, int) { return s.cols, s.rows }

func (s *screen) Background() (ink.RGB, bool) {
	if s.bg == nil {
		return ink.RGB{}, false
	}
	return *s.bg, true
}

func (s *screen) OpenKeys() (terminal.KeySource, error) {
	s.keys = &keys{c: make(chan terminal.Key)}
	return s.keys, nil
}

// keys are a terminal's keys, none typed, that know whether they were put
// back.
type keys struct {
	c      chan terminal.Key
	closed atomic.Bool
}

func (k *keys) C() <-chan terminal.Key { return k.c }

func (k *keys) Close() error {
	k.closed.Store(true)
	return nil
}

// drawnOut is a command's stdout that says when a live block is first
// drawn on it, the cursor hidden.
type drawnOut struct {
	mu    sync.Mutex
	b     bytes.Buffer
	shown chan struct{}
	once  sync.Once
}

func (o *drawnOut) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if bytes.Contains(p, []byte(hideCursor)) {
		o.once.Do(func() { close(o.shown) })
	}
	return o.b.Write(p)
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
// its close recorded once its view's block is up, and is its exit status
// and stdout.
func live(t *testing.T, w *world) (int, string) {
	t.Helper()
	w.terminals = cli.Terminals{Stdin: true, Stdout: true}
	w.launcher.then = planned(seam.RunFinished{})[:4]
	out := &drawnOut{shown: make(chan struct{})}
	alongside(t, func() {
		select {
		case <-out.shown:
		case <-t.Context().Done():
			return
		}
		run, err := w.store.Run("k7f2")
		if err != nil {
			t.Error(err)
			return
		}
		w.append(run, seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: 9 * time.Second})
	})
	root := cli.NewRootCommand(w.deps())
	root.SetOut(out)
	root.SetErr(io.Discard)
	code := cli.Execute(t.Context(), root, []string{"plan", "acme-prod/production"}, cli.Shower{Stderr: io.Discard, Zone: zone})
	return code, out.String()
}

// 4.1.6, 8.2.1: in a terminal, the command that starts a run shows it live:
// the cursor hidden and the block redrawn in place, then, as the run
// closes, the block erased, the cursor shown again and the terminal's keys
// put back.
func TestAStartInATerminalShowsItsRunLive(t *testing.T) {
	w := newWorld(t)
	scr := &screen{cols: 108, rows: 40}
	w.screen = scr
	w.env = map[string]string{"COLORTERM": "truecolor", "TERM": "xterm-256color"}

	code, out := live(t, w)

	if code != 0 {
		t.Errorf("terrace plan = %d, want 0", code)
	}
	for _, want := range []string{hideCursor, "\x1b[J", "\x1b[0;38;2;98;163;251m", showCursor, "k7f2 planned"} {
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
}

// Without room for a block, or in a dumb terminal, rows settle as plain
// output has them, in colour, and Ctrl-C stays an interrupt; NO_COLOR draws
// the live block with no colour at all (design/terminal-ui.md, "Narrow,
// short or dumb terminals", "NO_COLOR").
func TestATerminalsViewKeepsToItsRoomAndSettings(t *testing.T) {
	tests := []struct {
		name string
		scr  *screen
		env  map[string]string
	}{
		{"too narrow", &screen{cols: 51, rows: 40}, map[string]string{"TERM": "xterm-256color"}},
		{"too short", &screen{cols: 108, rows: 9}, map[string]string{"TERM": "xterm-256color"}},
		{"dumb", &screen{cols: 108, rows: 40}, map[string]string{"TERM": "dumb"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.screen, w.env, w.terminals = tt.scr, tt.env, cli.Terminals{Stdin: true, Stdout: true}
			w.launcher.then = planned(seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: 9 * time.Second})

			code, out, _ := w.terrace("plan", "acme-prod/production")

			if code != 0 || strings.Contains(out, hideCursor) || strings.Contains(out, "\x1b[J") || !strings.Contains(out, "\x1b[0;1m") {
				t.Errorf("terrace plan = %d, %q; want its rows settled in colour, with no block", code, out)
			}
			if tt.scr.keys != nil {
				t.Error("the terminal's keys were read where there's no block, want Ctrl-C left an interrupt")
			}
		})
	}
	t.Run("NO_COLOR", func(t *testing.T) {
		w := newWorld(t)
		w.screen, w.env = &screen{cols: 108, rows: 40}, map[string]string{"TERM": "xterm-256color", "NO_COLOR": "1"}

		code, out := live(t, w)

		if code != 0 || !strings.Contains(out, hideCursor) || strings.Contains(out, "\x1b[0") {
			t.Errorf("terrace plan = %d, %q; want the live block with no colour", code, out)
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
