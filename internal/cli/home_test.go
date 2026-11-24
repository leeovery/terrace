package cli_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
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
	for _, want := range []string{"? k7f2  apply acme-prod/production", "waits for your click",
		"✓ acme-prod   ✗ acme-shared signed out; to sign in:", "   aws sso login --profile acme-shared"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("terrace printed\n%s\nwant %q in it", stdout, want)
		}
	}
	if strings.Contains(stdout, "\x1b") {
		t.Errorf("terrace printed %q, want no escape", stdout)
	}
	if want := []start.SurveyInput{{Cwd: root}}; !slices.Equal(w.lists.asked, want) {
		t.Errorf("terrace asked the lists %+v, want the accounts alone, %+v", w.lists.asked, want)
	}
}

// inHome runs bare terrace in a terminal 108x24 in w, home's units those
// of w.lists, and once the frame draws each of the texts, types the key
// after it, in turn; and is the exit status and stdout.
func inHome(t *testing.T, w *world, steps ...homeStep) (int, string) {
	t.Helper()
	w.terminals = cli.Terminals{Stdin: true, Stdout: true}
	scr := &screen{cols: 108, rows: 24}
	w.screen = scr
	w.env = map[string]string{"TERM": "xterm-256color"}
	out := &drawnOut{shown: make(chan struct{})}
	alongside(t, func() {
		for _, s := range steps {
			if !drawsIn(t.Context(), out, s.drawn) {
				return
			}
			scr.keys.c <- s.key
		}
	})
	root := cli.NewRootCommand(w.deps())
	root.SetOut(out)
	root.SetErr(io.Discard)
	code := cli.Execute(t.Context(), root, nil, cli.Shower{Stderr: io.Discard, Zone: zone})
	if scr.keys == nil || !scr.keys.closed.Load() || scr.stops == nil || !scr.stops.released.Load() {
		t.Error("home didn't put the terminal's keys back and hand Ctrl-Z back")
	}
	return code, out.String()
}

// homeStep is a key typed once the frame draws a text.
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

// 3.1.3, decision 75: bare terrace in a terminal opens home full screen on
// the repo's units as discovery finds them, from the root, and q leaves
// it at once, the terminal as it was.
func TestBareTerraceInATerminalOpensHome(t *testing.T) {
	w := newWorld(t)
	w.lists.units, w.lists.accounts = homeUnits(), homeAccounts()

	code, out := inHome(t, w, homeStep{"database", terminal.Key{Rune: 'q'}})

	if code != 0 || !strings.HasPrefix(out, alternate) || !strings.HasSuffix(out, normal) {
		t.Errorf("terrace = %d, wrote %q; want 0, home on the alternate screen, then the terminal given back", code, out)
	}
	if !slices.Contains(w.lists.asked, start.SurveyInput{Cwd: root, Whole: true}) {
		t.Errorf("home asked the lists %+v, want the whole repo's units", w.lists.asked)
	}
}

// A discovery that fails ends home, the terminal given back, with the
// discovery's error the command's.
func TestADiscoveryThatFailsEndsHomeWithItsError(t *testing.T) {
	w := newWorld(t)
	w.lists.err = &lists.RefusedError{Err: errors.New("terrace.hcl: no tiers")}

	code, out := inHome(t, w)

	if code == 0 || !strings.HasPrefix(out, alternate) || !strings.HasSuffix(out, normal) {
		t.Errorf("terrace = %d, wrote %q; want a failure, the terminal given back", code, out)
	}
}

// Decision 75, 4.1.7: a key that leaves home for what's under the cursor
// hands over, once the terminal is put back, to the command it names: s
// shows the run holding the unit; p plans it, as the person.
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
	t.Run("p plans the unit, as the person", func(t *testing.T) {
		w := newWorld(t)
		w.lists.units = homeUnits()
		w.launcher.then = planned(seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1})

		code, _ := inHome(t, w, homeStep{"vpc", terminal.Key{Rune: 'p'}})

		want := start.Input{Verb: config.VerbPlan, Target: vpc.String(), By: seam.ByYou}
		if code != 0 || len(w.launcher.asked) != 1 || w.launcher.asked[0].Verb != want.Verb ||
			w.launcher.asked[0].Target != want.Target || w.launcher.asked[0].By != want.By {
			t.Errorf("terrace = %d, launched %+v; want 0 and %+v", code, w.launcher.asked, want)
		}
	})
}
