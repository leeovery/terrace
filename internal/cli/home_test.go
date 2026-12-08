package cli_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terminal"
	"github.com/leeovery/terrace/internal/unit"
)

// alternate is what home writes as it takes the terminal, and normal what
// it writes as it gives it back.
const (
	alternate = "\x1b[?1049h\x1b[?25l"
	normal    = "\x1b[?1049l\x1b[?25h"
)

// homeAccounts are acme-prod, signed in, and acme-shared, signed out.
func homeAccounts() []lists.Account {
	return []lists.Account{
		{Name: "acme-prod", Dir: path("acme-prod"), Profiles: []lists.Profile{{Profile: "acme-prod", Login: lists.Login{SignedIn: true}}}},
		{Name: "acme-shared", Dir: path("acme-shared"), Profiles: []lists.Profile{{Profile: "acme-shared",
			Login: lists.Login{Command: "aws sso login --profile acme-shared"}}}},
	}
}

// homeUnits are vpc and database, in acme-prod's production tier,
// database reading vpc's outputs.
func homeUnits() []lists.Unit {
	levels := seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelNever}
	return []lists.Unit{
		{Path: vpc, Tier: "production", Account: path("acme-prod"), Levels: levels},
		{Path: database, Tier: "production", Account: path("acme-prod"), Levels: levels, Needs: []unit.Path{vpc}},
	}
}

// 3.1.3: bare terrace where stdout is no terminal prints the runs going or
// waiting and the accounts' logins, plain, finding no units.
func TestBareTerraceWithoutATerminalPrintsTheRunsGoingAndTheLogins(t *testing.T) {
	w := newWorld(t)
	w.waiting(seam.NeedClick)
	w.lists.accounts = homeAccounts()

	code, stdout, stderr := w.terrace()

	if code != 0 || stderr != "" {
		t.Errorf("terrace = %d, stderr %q; want 0 and nothing", code, stderr)
	}
	for _, want := range []string{"? k7f2  apply acme-prod/production", "waits for your approval",
		"logins  ✓ acme-prod   ✗ acme-shared logged out; to log in:", "   aws sso login --profile acme-shared"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("terrace printed\n%s\nwant %q in it", stdout, want)
		}
	}
	if strings.Contains(stdout, "\x1b") {
		t.Errorf("terrace printed %q, want no escape", stdout)
	}
	if want := []survey{{Cwd: root, Whole: true}}; !slices.Equal(w.lists.asked, want) || w.lists.logins != 1 {
		t.Errorf("terrace surveyed %+v and asked the logins %d times, want %+v once each", w.lists.asked, w.lists.logins, want)
	}
}

// 3.1.3: where its keys can't be read, as in a dumb terminal or a
// background job, bare terrace prints its plain output.
func TestBareTerraceWithoutKeysPrintsItsPlainOutput(t *testing.T) {
	tests := []struct {
		name       string
		term       string
		background bool
	}{
		{"a dumb terminal", "dumb", false},
		{"a background job", "xterm-256color", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.lists.accounts = homeAccounts()
			w.terminals = cli.Terminals{Stdin: true, Stdout: true}
			w.screen = &screen{cols: 108, rows: 24, background: tt.background}
			w.env = map[string]string{"TERM": tt.term}

			code, stdout, _ := w.terrace()

			if code != 0 || !strings.Contains(stdout, "no runs going or waiting") || strings.Contains(stdout, alternate) {
				t.Errorf("terrace = %d, printed %q; want 0 and the plain output", code, stdout)
			}
		})
	}
}

// inHome runs bare terrace in a terminal 108x24, or w's own screen, in w, home's units those
// of w.lists, and once the frame draws each of the texts, types the key
// after it, in turn; and is the exit status and stdout.
func inHome(t *testing.T, w *world, steps ...homeStep) (int, string) {
	t.Helper()
	w.terminals = cli.Terminals{Stdin: true, Stdout: true}
	scr, ok := w.screen.(*screen)
	if !ok {
		scr = &screen{cols: 108, rows: 24}
		w.screen = scr
	}
	w.env = map[string]string{"TERM": "xterm-256color"}
	out := &drawnOut{shown: make(chan struct{})}
	alongside(t, func() {
		for _, s := range steps {
			if !drawsIn(t.Context(), out, s.drawn) {
				return
			}
			k := s.key
			if k.At.IsZero() {
				k.At = w.clock.Now().Add(time.Second)
			}
			scr.keys.c <- k
		}
	})
	root := cli.NewRootCommand(w.deps())
	root.SetOut(out)
	root.SetErr(io.Discard)
	code := cli.Execute(t.Context(), root, nil, cli.Shower{Stderr: io.Discard, Zone: zone})
	if !scr.givenBack() {
		t.Error("home didn't put the terminal's keys back and hand Ctrl-Z back")
	}
	return code, out.String()
}

// homeStep is a key typed once the frame draws a text, read a second after
// the clock's now where it says no moment of its own.
type homeStep struct {
	drawn string
	key   terminal.Key
}

// drawsIn reports, once out holds drawn, true; false where ctx ends first.
func drawsIn(ctx context.Context, out *drawnOut, drawn string) bool {
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for !strings.Contains(out.String(), drawn) {
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
	}
	return true
}

// 3.1.3, decisions 75 and 76: bare terrace in a terminal opens home full
// screen on the repo's units as one discovery of the whole repo finds them,
// and asks the cloud of the logins, with no discovery of their own; q
// leaves it at once, the terminal as it was.
func TestBareTerraceInATerminalOpensHome(t *testing.T) {
	w := newWorld(t)
	w.lists.units, w.lists.accounts = homeUnits(), homeAccounts()

	code, out := inHome(t, w, homeStep{"acme-shared", terminal.Key{Rune: 'q'}})

	if code != 0 || !strings.HasPrefix(out, alternate) || !strings.HasSuffix(out, normal) {
		t.Errorf("terrace = %d, wrote %q; want 0, home on the alternate screen, then the terminal given back", code, out)
	}
	if want := []survey{{Cwd: root, Whole: true}}; !slices.Equal(w.lists.asked, want) || w.lists.logins != 1 {
		t.Errorf("home surveyed %+v and asked the logins %d times, want %+v once each", w.lists.asked, w.lists.logins, want)
	}
}

// Decision 76: home opens on the units its last discovery kept, saying
// it's finding them, until a fresh discovery replaces them; a first home,
// with none kept, opens on none.
func TestHomeOpensOnTheLastDiscoveryItKept(t *testing.T) {
	w := newWorld(t)
	w.lists.finding = make(chan struct{})
	_, first := inHome(t, w, homeStep{"finding units", terminal.Key{Rune: 'q'}})
	if strings.Contains(first, "database") {
		t.Errorf("a first home wrote %q, want no units before discovery has found them", first)
	}

	w.lists.finding = nil
	w.lists.units = homeUnits()
	inHome(t, w, homeStep{"database", terminal.Key{Rune: 'q'}})

	w.lists.finding, w.lists.units = make(chan struct{}), nil
	code, again := inHome(t, w, homeStep{"finding units", terminal.Key{Rune: 'q'}})
	if code != 0 || !strings.Contains(again, "database") {
		t.Errorf("home again = %d, wrote %q; want database, as the last discovery kept it, while it finds", code, again)
	}
}

// Decision 76: q while discovery runs gives the terminal's keys back at
// once, before the discovery, stopped, has ended, as one holding on
// through the runner's grace would.
func TestQWhileDiscoveryRunsGivesTheKeysBackAtOnce(t *testing.T) {
	w := newWorld(t)
	scr := &screen{cols: 108, rows: 24}
	w.screen = scr
	w.lists.finding, w.lists.deaf = make(chan struct{}), true
	var before bool
	alongside(t, func() {
		defer close(w.lists.finding)
		deadline := time.After(5 * time.Second)
		for !scr.givenBack() {
			select {
			case <-deadline:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
		before = true
	})

	code, out := inHome(t, w, homeStep{"finding units", terminal.Key{Rune: 'q'}})

	if code != 0 || !before || !strings.HasSuffix(out, normal) {
		t.Errorf("terrace = %d, keys back before discovery ended %v; want 0, true", code, before)
	}
}

// Decision 76: p or a while discovery runs hands over to the run at once,
// the discovery, stopped, waited for only after.
func TestAnApplyWhileDiscoveryRunsHandsOverAtOnce(t *testing.T) {
	w := newWorld(t)
	w.lists.units = homeUnits()
	inHome(t, w, homeStep{"vpc", terminal.Key{Rune: 'q'}})

	w.lists.finding, w.lists.deaf = make(chan struct{}), true
	w.lists.found.Store(false)
	var once sync.Once
	release := func() { once.Do(func() { close(w.lists.finding) }) }
	running := false
	w.launcher.err = errors.New("stopped once launched")
	w.launcher.launched = func() {
		running = !w.lists.found.Load()
		release()
	}
	alongside(t, func() {
		select {
		case <-time.After(5 * time.Second):
		case <-t.Context().Done():
		}
		release()
	})

	inHome(t, w, homeStep{"finding units", terminal.Key{Rune: 'a'}})

	if len(w.launcher.asked) != 1 || !running {
		t.Errorf("launched %+v, discovery still running then %v; want the apply launched before discovery ended", w.launcher.asked, running)
	}
}

// A discovery that fails behind home, or a discovery or a logins' asking
// that panics, ends home, the terminal given back, with its error the
// command's.
func TestADiscoveryThatFailsEndsHomeWithItsError(t *testing.T) {
	tests := []struct {
		name         string
		err          error
		panics       any
		loginsPanics any
		want         string
	}{
		{"fails", &lists.RefusedError{Err: errors.New("terrace.hcl: no tiers")}, nil, nil, "terrace.hcl: no tiers"},
		{"discovery panics", nil, "discovery broke", nil, "home's discovery or logins panicked: discovery broke"},
		{"the logins panic", nil, nil, "logins broke", "home's discovery or logins panicked: logins broke"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.lists.err, w.lists.panics, w.lists.loginsPanic, w.lists.finding = tt.err, tt.panics, tt.loginsPanics, make(chan struct{})
			out := &drawnOut{shown: make(chan struct{})}
			alongside(t, func() {
				if drawsIn(t.Context(), out, "finding units") {
					close(w.lists.finding)
				}
			})
			w.terminals = cli.Terminals{Stdin: true, Stdout: true}
			w.screen = &screen{cols: 108, rows: 24}
			w.env = map[string]string{"TERM": "xterm-256color"}
			root := cli.NewRootCommand(w.deps())
			root.SetOut(out)
			var stderr strings.Builder
			root.SetErr(&stderr)

			code := cli.Execute(t.Context(), root, nil, cli.Shower{Stderr: &stderr, Zone: zone})

			if got := out.String(); code == 0 || !strings.HasPrefix(got, alternate) || !strings.HasSuffix(got, normal) {
				t.Errorf("terrace = %d, wrote %q; want a failure, the terminal given back", code, got)
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("terrace said %q, want %q", stderr.String(), tt.want)
			}
		})
	}
}

// Decision 75, 4.1.7: a key that leaves home for what's under the cursor
// hands over, once the terminal is put back, to the command it names: s
// shows the run holding the unit; p plans it and a applies it, as the
// person, home's keys and Ctrl-Z given back before the run starts.
func TestAKeyThatLeavesHomeHandsOverToItsCommand(t *testing.T) {
	t.Run("s shows the run holding the unit", func(t *testing.T) {
		w := newWorld(t)
		w.waiting(seam.NeedClick)
		w.lists.units = homeUnits()

		code, out := inHome(t, w, homeStep{"vpc", terminal.Key{Rune: 's'}})

		after, ok := strings.CutPrefix(out[strings.Index(out, normal):], normal)
		if code != 0 || !ok || !strings.Contains(after, "k7f2") {
			t.Errorf("terrace = %d, wrote after home %q; want 0 and k7f2 shown", code, after)
		}
	})
	for _, tt := range []struct {
		key  rune
		verb config.Verb
	}{{'p', config.VerbPlan}, {'a', config.VerbApply}} {
		t.Run(string(tt.key)+" "+string(tt.verb)+"s the unit, as the person", func(t *testing.T) {
			w := newWorld(t)
			w.lists.units = homeUnits()
			w.launcher.err = errors.New("stopped once launched")

			inHome(t, w, homeStep{"vpc", terminal.Key{Rune: tt.key}})

			want := start.Input{Verb: tt.verb, Target: vpc.String(), By: seam.ByYou}
			if len(w.launcher.asked) != 1 || w.launcher.asked[0].Verb != want.Verb ||
				w.launcher.asked[0].Target != want.Target || w.launcher.asked[0].By != want.By {
				t.Errorf("launched %+v; want %+v", w.launcher.asked, want)
			}
			if !slices.Equal(w.launcher.handedOn, []bool{true}) {
				t.Errorf("at the launch, home's keys and Ctrl-Z given back to the start's display: %v, want true", w.launcher.handedOn)
			}
		})
	}
}

// Home full screen asks first for the environment's credentials, where
// they may ask the person something, before it opens, naming the verbs
// whose phases its logins are of, as accounts does; home printed, with no
// terminal to take, asks nothing first.
func TestHomeAsksPromptingCredentialsFirstBeforeItOpens(t *testing.T) {
	w := newWorld(t)
	w.lists.units = homeUnits()
	scr := &screen{cols: 108, rows: 24}
	w.screen = scr
	w.prompts = &prompter{untouched: func() bool { return !scr.claimed() }}

	inHome(t, w, homeStep{"vpc", terminal.Key{Rune: 'q'}})

	if want := []config.Verb{config.VerbApply, config.VerbDestroy}; !w.prompts.askedOnly(want) {
		t.Errorf("home asked first %v, the terminal untouched %t; want %v, untouched", w.prompts.asked, w.prompts.wasUntouched, want)
	}

	printed := newWorld(t)
	printed.lists.units = homeUnits()
	printed.prompts = &prompter{untouched: func() bool { return true }}
	printed.terrace()
	if !printed.prompts.askedOnly() {
		t.Errorf("home printed asked first %v, want nothing", printed.prompts.asked)
	}
}
