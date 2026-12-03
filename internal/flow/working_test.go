package flow_test

import (
	"context"
	"errors"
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
	"github.com/leeovery/terrace/internal/terminal"
)

// working is a command at work on a virtual terminal: its header, what it's
// doing as the test tells it, the terminal's size as the test sets it,
// and the bubble's clock.
type working struct {
	t      *testing.T
	term   *frametest.Terminal
	region *flow.Region
	w      *flow.Working

	mu     sync.Mutex
	doing  flow.Doing
	screen flow.Screen
}

func newWorking(t *testing.T, width, height int) *working {
	t.Helper()
	wk := &working{t: t, term: frametest.NewTerminal(width, height), screen: flow.Screen{Width: width, Height: height}}
	wk.doing = flow.Doing{Verb: "checking", Parts: parts("units", "logins", "write access")}
	wk.region = flow.NewRegion(wk.term, nordfox, func() int { return wk.size().Width })
	wk.w = &flow.Working{
		Out:    wk.region,
		Screen: wk.size,
		Now:    time.Now,
		Header: func(width int) []ink.Row {
			p := flow.NewPage(width)
			p.Header([]ink.Span{ink.S("accounts", ink.Bold)}, []ink.Span{ink.S("~/infra", ink.Faint)})
			return p.Rows()
		},
		Doing: func() flow.Doing {
			wk.mu.Lock()
			defer wk.mu.Unlock()
			return wk.doing
		},
	}
	return wk
}

func (wk *working) size() flow.Screen {
	wk.mu.Lock()
	defer wk.mu.Unlock()
	return wk.screen
}

func (wk *working) tell(d flow.Doing) {
	wk.mu.Lock()
	defer wk.mu.Unlock()
	wk.doing = d
}

func (wk *working) resize(s flow.Screen) {
	wk.mu.Lock()
	defer wk.mu.Unlock()
	wk.screen = s
}

// start runs the block in the bubble until stop is called, which is
// whether it drew one, and its error.
func (wk *working) start() (stop func() (bool, error)) {
	ctx, cancel := context.WithCancel(wk.t.Context())
	var (
		wg   sync.WaitGroup
		drew bool
		err  error
	)
	wg.Go(func() { drew, err = wk.w.Run(ctx) })
	return func() (bool, error) {
		cancel()
		wg.Wait()
		return drew, err
	}
}

// text is what the terminal shows, every row written.
func (wk *working) text() []string {
	wk.t.Helper()
	if err := wk.term.Err(); err != nil {
		wk.t.Fatalf("the terminal was written what it can't apply: %v", err)
	}
	return wk.term.Grid().Text()
}

// Decision 85: nothing is drawn before the spinner's first frame, so work
// done within it draws nothing; from it on, the header, a blank row and the
// working line, the cursor hidden.
func TestWorkingDrawsFromTheSpinnersFirstFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wk := newWorking(t, 73, 36)
		stop := wk.start()

		synctest.Sleep(flow.SpinnerFrame - time.Millisecond)
		if got := wk.text(); len(got) != 0 {
			t.Fatalf("before the first frame the terminal shows %q, want nothing", got)
		}
		synctest.Sleep(time.Millisecond)

		header, line := " terrace ─ accounts                                              ~/infra", " checking · units · logins · write access"
		got := wk.text()
		if len(got) != 3 || got[0] != header || got[1] != "" || !strings.HasSuffix(got[2], line) || !wk.term.CursorHidden() {
			t.Errorf("at the first frame the terminal shows\n%q, the cursor hidden %t; want %q, a blank row, then the spinner and %q, hidden",
				got, wk.term.CursorHidden(), header, line)
		}
		if drew, err := stop(); !drew || err != nil {
			t.Errorf("Run() = %t, %v; want drawn", drew, err)
		}
	})
}

// Work done before the first frame draws nothing at all.
func TestWorkingDrawsNothingForWorkDoneWithinAFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wk := newWorking(t, 73, 36)
		stop := wk.start()
		synctest.Sleep(flow.SpinnerFrame / 2)

		drew, err := stop()

		if drew || err != nil || len(wk.text()) != 0 || wk.term.CursorHidden() {
			t.Errorf("Run() = %t, %v, the terminal showing %q; want nothing drawn", drew, err, wk.text())
		}
	})
}

// The working line, at a width and a moment into the work: each part still
// under way, then how many more where they don't fit, and from a second
// on, the time, as a unit's clock reads it.
func TestTheWorkingLine(t *testing.T) {
	tests := []struct {
		name  string
		width int
		doing flow.Doing
		at    time.Duration
		want  string
	}{
		{"every part under way", 73, flow.Doing{Verb: "checking", Parts: parts("units", "logins", "write access")}, 800 * time.Millisecond,
			" ⠋ checking · units · logins · write access"},
		{"a part landed", 73, flow.Doing{Verb: "checking", Parts: []flow.Part{counted, {Name: "write access"}}}, 800 * time.Millisecond,
			" ⠋ checking · logins for 7 accounts · write access"},
		{"counts that don't fit give way first", 52, flow.Doing{Verb: "checking", Parts: []flow.Part{counted, {Name: "write access"}}}, 4 * time.Second,
			" ⠋ checking · logins · write access              4s"},
		{"every part landed", 73, flow.Doing{Verb: "checking"}, 800 * time.Millisecond,
			" ⠋ checking"},
		{"from a second on, the time", 73, flow.Doing{Verb: "finding units"}, 4 * time.Second,
			" ⠋ finding units                                                      4s"},
		{"past a minute", 73, flow.Doing{Verb: "finding units"}, 64 * time.Second,
			" ⠋ finding units                                                  1m 04s"},
		{"parts that don't fit give way from the end", 52,
			flow.Doing{Verb: "checking", Parts: parts("Terragrunt", "units", "logins", "the config")}, 4 * time.Second,
			" ⠋ checking · Terragrunt · units · and 2 more    4s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				wk := newWorking(t, tt.width, 36)
				wk.tell(tt.doing)
				stop := wk.start()

				synctest.Sleep(tt.at)

				got := wk.text()
				if len(got) != 3 || got[2] != tt.want {
					t.Errorf("at %v, %d wide, the working line is %q, want %q", tt.at, tt.width, got, tt.want)
				}
				_, _ = stop()
			})
		})
	}
}

// parts are parts named in full alone.
func parts(names ...string) []flow.Part {
	out := make([]flow.Part, len(names))
	for i, n := range names {
		out[i] = flow.Part{Name: n}
	}
	return out
}

// counted is the logins of seven accounts, short without their count.
var counted = flow.Part{Name: "logins for 7 accounts", Short: "logins"}

// Decision 85: what the command prints settles over the block, in its
// place: nothing of the working line stays in the scrollback, nothing
// prints twice, and the cursor is shown again.
func TestWhatACommandPrintsSettlesOverItsWorkingLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wk := newWorking(t, 73, 4)
		stop := wk.start()
		synctest.Sleep(4 * time.Second)
		if _, err := stop(); err != nil {
			t.Fatal(err)
		}
		page := flow.NewPage(73)
		page.Header([]ink.Span{ink.S("accounts", ink.Bold)}, []ink.Span{ink.S("~/infra · 2 accounts", ink.Faint)})
		page.Gap(1)
		for _, a := range []string{"acme-prod", "acme-staging"} {
			page.Line().Put(3, a, ink.Bold)
			page.Next()
		}

		if err := wk.region.Draw(page.Rows(), nil); err != nil {
			t.Fatal(err)
		}

		want := []string{" terrace ─ accounts                                 ~/infra · 2 accounts", "", "   acme-prod", "   acme-staging"}
		if got := wk.text(); !slices.Equal(got, want) || wk.term.CursorHidden() {
			t.Errorf("once settled the terminal shows\n%q, the cursor hidden %t; want\n%q, shown", got, wk.term.CursorHidden(), want)
		}
	})
}

// Below the narrow limits, or in the terminal's background, no block is
// drawn, but the spinner turns on, so it's drawn once there's room; one
// drawn is erased as the room goes.
func TestWorkingDrawsOnlyWhereThereIsRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wk := newWorking(t, 73, 36)
		wk.resize(flow.Screen{Width: 51, Height: 36})
		stop := wk.start()
		synctest.Sleep(time.Second)
		if got := wk.text(); len(got) != 0 {
			t.Fatalf("51 wide, the terminal shows %q, want nothing", got)
		}

		wk.resize(flow.Screen{Width: 73, Height: 36})
		synctest.Sleep(flow.SpinnerFrame)
		if got := wk.text(); len(got) != 3 {
			t.Fatalf("grown to 73, the terminal shows %q, want the block", got)
		}

		wk.resize(flow.Screen{Width: 73, Height: 36, Background: true})
		synctest.Sleep(flow.SpinnerFrame)
		if got := wk.text(); len(got) != 0 || wk.term.CursorHidden() {
			t.Errorf("in the background, the terminal shows %q, the cursor hidden %t; want the block erased, the cursor shown", got, wk.term.CursorHidden())
		}
		_, _ = stop()
	})
}

// stopped records the terminal as a Ctrl-Z found it as the process
// stopped.
type stopped struct {
	term   *frametest.Terminal
	text   []string
	hidden bool
	times  int
}

func (s *stopped) suspend() error {
	s.text, s.hidden, s.times = s.term.Grid().Text(), s.term.CursorHidden(), s.times+1
	return nil
}

// Decision 85: Ctrl-Z erases the block and shows the cursor before the
// process stops, and once it's continued, the block is drawn again.
func TestCtrlZPutsTheTerminalBackWhileWorking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wk := newWorking(t, 73, 36)
		stops := make(chan os.Signal, 1)
		st := &stopped{term: wk.term}
		wk.w.Keyboard = flow.Keyboard{Stops: stops, Suspend: st.suspend}
		stop := wk.start()
		synctest.Sleep(time.Second)

		stops <- syscall.SIGTSTP
		synctest.Wait()

		if st.times != 1 || len(st.text) != 0 || st.hidden {
			t.Errorf("as the process stopped the terminal showed %q, the cursor hidden %t; want the block erased, the cursor shown", st.text, st.hidden)
		}
		synctest.Sleep(flow.SpinnerFrame)
		if got := wk.text(); len(got) != 3 || !wk.term.CursorHidden() {
			t.Errorf("continued, the terminal shows %q, the cursor hidden %t; want the block again", got, wk.term.CursorHidden())
		}
		_, _ = stop()
	})
}

// The block asks at every spinner frame for the terminal to be set again,
// where the process is back in its foreground and it isn't (Back); a
// terminal that can't be set ends the block with its error.
func TestWorkingSetsTheTerminalAgainOnceBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wk := newWorking(t, 73, 36)
		broken := errors.New("the terminal can't be set")
		var asked atomic.Int32
		var failing atomic.Bool
		wk.w.Keyboard = flow.Keyboard{Back: func() (bool, error) {
			asked.Add(1)
			if failing.Load() {
				return false, broken
			}
			return true, nil
		}}
		stop := wk.start()
		synctest.Sleep(3*flow.SpinnerFrame + time.Millisecond)
		frames := asked.Load()

		failing.Store(true)
		synctest.Sleep(flow.SpinnerFrame)
		_, err := stop()

		if frames != 3 || !errors.Is(err, broken) {
			t.Errorf("the block asked Back %d times in 3 frames, then ended with %v; want 3, then %v", frames, err, broken)
		}
	})
}

// Where keys are read, Ctrl-C interrupts the work; other keys do nothing.
func TestCtrlCInterruptsTheWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wk := newWorking(t, 73, 36)
		keys := make(chan terminal.Key)
		interrupted := 0
		wk.w.Keyboard = flow.Keyboard{Keys: keys}
		wk.w.Interrupt = func() { interrupted++ }
		stop := wk.start()

		keys <- terminal.Key{Kind: terminal.KeyRune, Rune: 'q'}
		keys <- terminal.Key{Kind: terminal.KeyCtrlC}
		_, _ = stop()

		if interrupted != 1 {
			t.Errorf("q, then Ctrl-C, interrupted the work %d times, want once", interrupted)
		}
	})
}

// Decision 85: a panic as the block is drawn shows the cursor before it
// goes on.
func TestAPanicWhileWorkingShowsTheCursor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wk := newWorking(t, 73, 36)
		header := wk.w.Header
		frames := 0
		wk.w.Header = func(width int) []ink.Row {
			if frames++; frames == 3 {
				panic("a header that can't be drawn")
			}
			return header(width)
		}
		defer func() {
			if p := recover(); p == nil || !strings.Contains(p.(string), "can't be drawn") {
				t.Errorf("Run() panicked with %v, want the header's panic", p)
			}
			if wk.term.CursorHidden() || len(wk.text()) != 0 {
				t.Errorf("after the panic the terminal shows %q, the cursor hidden %t; want the block erased, the cursor shown", wk.text(), wk.term.CursorHidden())
			}
		}()

		_, _ = wk.w.Run(t.Context())
	})
}
