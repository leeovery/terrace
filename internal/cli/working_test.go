package cli_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/fanout"
	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terminal"
)

// workingFrames holds the working lines' golden frames: `go test
// ./internal/cli -run WorkingFrames -update` writes them again from what
// the commands draw.
const workingFrames = "testdata/frames"

// watchedOn has w's commands draw on a terminal width columns wide, 40
// tall, in colour, keys read from it, its clock the bubble's; and is the
// terminal and its screen.
func watchedOn(w *world, width int) (*frametest.Terminal, *screen) {
	scr := &screen{cols: width, rows: 40}
	w.screen, w.terminals = scr, cli.Terminals{Stdin: true, Stdout: true}
	w.env = map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"}
	w.now = time.Now
	return frametest.NewTerminal(width, 40), scr
}

// running runs args in w in the background, writing to out, until ctx
// ends; done waits for it, and is its exit status and stderr.
func running(ctx context.Context, w *world, out io.Writer, args ...string) (done func() (int, string)) {
	root := cli.NewRootCommand(w.deps()) //nolint:contextcheck // each command's context is cmd.Context(), which Execute sets from ctx
	var errOut bytes.Buffer
	root.SetIn(strings.NewReader(""))
	root.SetOut(out)
	root.SetErr(&errOut)
	finished := make(chan int, 1)
	go func() {
		finished <- cli.Execute(ctx, root, args, cli.Shower{Stderr: &errOut, Zone: zone, Profiles: w.cloud})
	}()
	return func() (int, string) {
		code := <-finished
		return code, errOut.String()
	}
}

// part tells p started, with count, takes d or until ctx ends, then tells
// it landed.
func part(ctx context.Context, tell progress.Tell, p progress.Part, count int, d time.Duration) error {
	defer tell.Start(p, count)()
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// parts tells each of steps in turn, as part does, until one fails.
func parts(ctx context.Context, tell progress.Tell, steps ...step) error {
	for _, s := range steps {
		if err := part(ctx, tell, s.part, s.count, s.took); err != nil {
			return err
		}
	}
	return nil
}

// step is a part of a command's work, the count it tells and the time it
// takes.
type step struct {
	part  progress.Part
	count int
	took  time.Duration
}

// checkingAccounts is accounts' work as the tests have it: Terragrunt's
// version at once, its units in a second, seven accounts' logins in two,
// then their write access in two.
func checkingAccounts(ctx context.Context, tell progress.Tell) error {
	return parts(ctx, tell, step{start.PartTerragrunt, 0, 0}, step{start.PartUnits, 0, time.Second},
		step{start.PartLogins, 7, 2 * time.Second}, step{lists.PartWriteAccess, 7, 2 * time.Second})
}

// checkingProfiles is accounts' work without the account guard: as
// checkingAccounts, but its one profile's login counted as a profile's.
func checkingProfiles(ctx context.Context, tell progress.Tell) error {
	return parts(ctx, tell, step{start.PartTerragrunt, 0, 0}, step{start.PartUnits, 0, time.Second},
		step{lists.PartProfileLogins, 1, 2 * time.Second}, step{lists.PartWriteAccess, 1, 2 * time.Second})
}

// checkingStart is a start's checks as the tests have them: Terragrunt's
// version in half a second, the units in a second, the logins in two, the
// config in two.
func checkingStart(ctx context.Context, tell progress.Tell) error {
	return parts(ctx, tell, step{start.PartTerragrunt, 0, 500 * time.Millisecond}, step{start.PartUnits, 0, time.Second},
		step{start.PartLogins, 0, 2 * time.Second}, step{start.PartConfig, 0, 2 * time.Second})
}

// readingOutputs is output's work as the tests have it: a start's checks
// in three seconds, then twelve units' outputs read in three.
func readingOutputs(ctx context.Context, tell progress.Tell) error {
	return parts(ctx, tell, step{start.PartTerragrunt, 0, 0}, step{start.PartUnits, 0, time.Second},
		step{start.PartLogins, 0, time.Second}, step{start.PartConfig, 0, time.Second}, step{lists.PartOutputs, 12, 3 * time.Second})
}

// spinners are the spinner's frames, each read as the first by shown.
const spinners = "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"

// shown is every row term shows, scrollback first, each spinner read as
// its first frame.
func shown(t *testing.T, term *frametest.Terminal) []string {
	t.Helper()
	if err := term.Err(); err != nil {
		t.Fatalf("the terminal was written what it can't apply: %v", err)
	}
	rows := term.Grid().Text()
	for i, r := range rows {
		rows[i] = strings.Map(func(c rune) rune {
			if strings.ContainsRune(spinners, c) {
				return '⠋'
			}
			return c
		}, r)
	}
	return rows
}

// spaced is left, then right ending at a terminal width columns wide's
// last column but one, as a line's right side is.
func spaced(left, right string, width int) string {
	return left + strings.Repeat(" ", width-1-len([]rune(left))-len([]rune(right))) + right
}

// sleepTo sleeps until d after since.
func sleepTo(since time.Time, d time.Duration) {
	time.Sleep(time.Until(since.Add(d)))
	synctest.Wait()
}

// Decision 85: accounts draws nothing within the spinner's first frame;
// from it, its header, the repo on its right, and under it what it's
// checking, each part dropping out as it lands, the logins counting the
// accounts once they're known, and the time from a second on. The page
// then settles in the block's place: the header once, with its count, and
// nothing of the working line left, the cursor shown.
func TestAccountsShowsItsHeaderThenWhatItsChecking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.lists.accounts, w.lists.working = someAccounts(), checkingAccounts
		term, _ := watchedOn(w, 73)
		since := time.Now()
		done := running(t.Context(), w, term, "accounts")
		header := spaced(" terrace ─ accounts", "/srv/infra", 73)

		sleepTo(since, flow80-time.Millisecond)
		if got := shown(t, term); len(got) != 0 {
			t.Fatalf("before the first frame the terminal shows %q, want nothing", got)
		}
		for _, at := range []struct {
			at   time.Duration
			line string
		}{
			{flow80, " ⠋ checking · units · logins · whether they can delete"},
			{1500 * time.Millisecond, spaced(" ⠋ checking · logins for 7 accounts · whether they can delete", "1s", 73)},
			{3500 * time.Millisecond, spaced(" ⠋ checking · whether they can delete", "3s", 73)},
		} {
			sleepTo(since, at.at)
			if got, want := shown(t, term), []string{header, "", at.line}; !slices.Equal(got, want) || !term.CursorHidden() {
				t.Errorf("%v on the terminal shows\n%q, the cursor hidden %t; want\n%q, hidden", at.at, got, term.CursorHidden(), want)
			}
		}

		code, stderr := done()
		got := shown(t, term)
		if code != 0 || stderr != "" || len(got) < 3 || term.CursorHidden() {
			t.Fatalf("terrace accounts = %d, %q, the terminal showing\n%s\nthe cursor hidden %t; want 0, the page, the cursor shown",
				code, stderr, strings.Join(got, "\n"), term.CursorHidden())
		}
		page := strings.Join(got, "\n")
		if !strings.HasPrefix(got[0], " terrace ─ accounts") || !strings.HasSuffix(got[0], "accounts") ||
			strings.Count(page, "terrace ─ accounts") != 1 || strings.Contains(page, "checking") || strings.ContainsAny(page, spinners) {
			t.Errorf("once settled the terminal shows\n%s\nwant the page alone, its header once and counted", page)
		}
	})
}

// Decisions 83 and 85: where terrace doesn't know the estate's accounts,
// the working line counts the logins it checks as profiles', and the page
// settles under the same header the working line had, the repo on its
// right and no count, saying so in place of the rows.
func TestAccountsTerraceDoesntKnowSettleUnderTheWorkingLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.lists.accounts, w.lists.working = unguardedAccounts(), checkingProfiles
		term, _ := watchedOn(w, 73)
		since := time.Now()
		done := running(t.Context(), w, term, "accounts")
		header := spaced(" terrace ─ accounts", "/srv/infra", 73)

		sleepTo(since, 1500*time.Millisecond)
		want := []string{header, "", spaced(" ⠋ checking · logins for 1 profile · whether they can delete", "1s", 73)}
		if got := shown(t, term); !slices.Equal(got, want) {
			t.Errorf("as it checks, accounts shows\n%q\nwant\n%q", got, want)
		}

		code, _ := done()
		got := shown(t, term)
		page := strings.Join(got, "\n")
		if code != 0 || len(got) == 0 || got[0] != header || strings.Count(page, "terrace ─ accounts") != 1 ||
			!strings.Contains(page, "terrace doesn't know which AWS accounts this repo uses") || strings.Contains(page, "checking") || term.CursorHidden() {
			t.Errorf("terrace accounts = %d, the terminal showing\n%s\nwant 0, the header %q once, that terrace doesn't know the accounts, nothing of the working line",
				code, page, header)
		}
	})
}

// flow80 is the spinner's first frame.
const flow80 = 80 * time.Millisecond

// Decision 85: nothing of a working line is drawn where no person watches
// it: under --json, to no terminal, or to a dumb one. A command that takes
// its time prints what one that doesn't would.
func TestNoWorkingLineWhereNoOneWatches(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		arrange func(w *world)
	}{
		{"--json", []string{"accounts", "--json"}, func(w *world) { watchedOn(w, 73) }},
		{"no terminal", []string{"accounts"}, func(*world) {}},
		{"a dumb terminal", []string{"accounts"}, func(w *world) {
			watchedOn(w, 73)
			w.env["TERM"] = "dumb"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				tt.arrange(w)
				w.now = nil
				w.lists.accounts = someAccounts()
				_, quick, _ := w.terrace(tt.args...)

				w.lists.working = checkingAccounts
				code, slow, _ := w.terrace(tt.args...)

				if code != 0 || slow != quick || strings.Contains(slow, hideCursor) {
					t.Errorf("terrace %s, taking its time, = %d,\n%q\nwant 0 and what it prints at once:\n%q", strings.Join(tt.args, " "), code, slow, quick)
				}
			})
		})
	}
}

// Decision 85: an interrupt as a list gathers, or Ctrl-\ as it sends
// SIGQUIT, erases its block and shows the cursor, the terminal put back
// from its hush, and the list exits as interrupted.
func TestAnInterruptPutsTheTerminalBack(t *testing.T) {
	tests := []struct {
		name string
		stop func(t *testing.T, w *world) (stop func(), ctx context.Context)
	}{
		{"an interrupt", func(t *testing.T, _ *world) (func(), context.Context) {
			t.Helper()
			ctx, interrupt := context.WithCancel(t.Context())
			return interrupt, ctx
		}},
		{"Ctrl-\\", func(t *testing.T, w *world) (func(), context.Context) {
			t.Helper()
			quit := make(chan struct{})
			w.quit = func(ctx context.Context) (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(ctx)
				go func() {
					select {
					case <-quit:
						cancel()
					case <-ctx.Done():
					}
				}()
				return ctx, cancel
			}
			return func() { close(quit) }, t.Context()
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.lists.accounts, w.lists.working = someAccounts(), checkingAccounts
				term, scr := watchedOn(w, 73)
				stop, ctx := tt.stop(t, w)
				done := running(ctx, w, term, "accounts")
				time.Sleep(2 * time.Second)
				synctest.Wait()

				stop()
				code, _ := done()

				if got := shown(t, term); code != 130 || len(got) != 0 || term.CursorHidden() || !scr.stops.released.Load() || !scr.hushedThenPutBack() {
					t.Errorf("stopped by %s, terrace accounts = %d, the terminal showing %q, the cursor hidden %t, Ctrl-Z handed back %t, hushed then put back %t; want 130, nothing, shown, handed back, put back",
						tt.name, code, got, term.CursorHidden(), scr.stops.released.Load(), scr.hushedThenPutBack())
				}
			})
		})
	}
}

// Decision 85: Ctrl-Z as a list gathers erases its block and shows the
// cursor before the process stops; once it's continued, the block is drawn
// again, and the page settles over it.
func TestCtrlZPutsTheTerminalBackAsAListGathers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.lists.accounts, w.lists.working = someAccounts(), checkingAccounts
		term, scr := watchedOn(w, 73)
		var (
			stoppedOn []string
			hidden    bool
		)
		scr.ctrlZ = make(chan os.Signal, 1)
		scr.suspended = func() { stoppedOn, hidden = shown(t, term), term.CursorHidden() }
		done := running(t.Context(), w, term, "accounts")
		time.Sleep(2 * time.Second)
		synctest.Wait()

		scr.ctrlZ <- syscall.SIGTSTP
		synctest.Wait()
		if len(stoppedOn) != 0 || hidden {
			t.Errorf("as the process stopped the terminal showed %q, the cursor hidden %t; want nothing, shown", stoppedOn, hidden)
		}
		time.Sleep(flow80)
		synctest.Wait()
		if got := shown(t, term); len(got) != 3 || !term.CursorHidden() {
			t.Errorf("continued, the terminal shows %q, want the block again", got)
		}

		if code, _ := done(); code != 0 || strings.Contains(strings.Join(shown(t, term), "\n"), "checking") || term.CursorHidden() {
			t.Errorf("terrace accounts = %d, the terminal showing %q; want 0 and the page alone, the cursor shown", code, shown(t, term))
		}
	})
}

// Decision 85: a list reads no keys, so Ctrl-C stays an interrupt, but
// hushes the terminal while its working line shows: what's typed
// meanwhile, an Enter among it, is neither echoed nor moves the block, and
// the page settles with nothing of it left. The terminal is put back
// around a Ctrl-Z's stop, hushed again once the process is continued, and
// put back once the page prints.
func TestWhatsTypedAsAListGathersLeavesNothingBehind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.lists.accounts, w.lists.working = someAccounts(), checkingAccounts
		term, scr := watchedOn(w, 73)
		hushedStopped := true
		scr.ctrlZ = make(chan os.Signal, 1)
		scr.suspended = func() { hushedStopped = scr.hushed() }
		since := time.Now()
		done := running(t.Context(), w, term, "accounts")

		sleepTo(since, 1500*time.Millisecond)
		scr.typed(term, "yes\r")
		sleepTo(since, 2*time.Second)
		scr.ctrlZ <- syscall.SIGTSTP
		synctest.Wait()
		hushedAgain := scr.hushed()
		scr.typed(term, "\r")

		code, _ := done()
		page := strings.Join(shown(t, term), "\n")
		if code != 0 || strings.Count(page, "terrace ─ accounts") != 1 || strings.Contains(page, "yes") || strings.Contains(page, "checking") {
			t.Errorf("typed at as it gathered, terrace accounts = %d, the terminal showing\n%s\nwant 0 and the page alone, nothing typed left", code, page)
		}
		if hushedStopped || !hushedAgain || !scr.hushedThenPutBack() {
			t.Errorf("hushed as the process stopped %t, once continued %t, put back after %t; want false, true, true",
				hushedStopped, hushedAgain, scr.hushedThenPutBack())
		}
	})
}

// Decision 85: a panic as a list gathers erases its block and shows the
// cursor before it goes on, Ctrl-Z handed back, carrying the stack of the
// goroutine that gathered, which the crash it ends in reports.
func TestAPanicAsAListGathersPutsTheTerminalBack(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.lists.working = func(ctx context.Context, tell progress.Tell) error {
			_ = part(ctx, tell, start.PartUnits, 0, time.Second)
			gatherPanics()
			return nil
		}
		term, scr := watchedOn(w, 73)
		root := cli.NewRootCommand(w.deps())
		root.SetOut(term)
		root.SetErr(io.Discard)
		defer func() {
			p, ok := recover().(*fanout.PanicError)
			if !ok || p.Value != "a list that can't be gathered" || !strings.Contains(p.Error(), "gatherPanics") {
				t.Errorf("terrace accounts panicked with %#v, want the list's panic, reporting the stack it panicked on", p)
			}
			if got := shown(t, term); len(got) != 0 || term.CursorHidden() || !scr.stops.released.Load() || !scr.hushedThenPutBack() {
				t.Errorf("after the panic the terminal shows %q, the cursor hidden %t, Ctrl-Z handed back %t, hushed then put back %t; want nothing, shown, handed back, put back",
					got, term.CursorHidden(), scr.stops.released.Load(), scr.hushedThenPutBack())
			}
		}()

		cli.Execute(t.Context(), root, []string{"accounts"}, cli.Shower{Stderr: io.Discard, Zone: zone})
	})
}

func gatherPanics() { panic("a list that can't be gathered") }

// prompter is Deps.Prompts: it keeps the verbs each ask first named, and
// whether, as it was last asked, the terminal was as the person left it,
// as untouched says.
type prompter struct {
	untouched    func() bool
	asked        [][]config.Verb
	wasUntouched bool
}

func (p *prompter) AskPromptingFirst(_ context.Context, _ string, verbs ...config.Verb) {
	p.asked = append(p.asked, verbs)
	p.wasUntouched = p.untouched()
}

// askedOnly reports whether the asks first named want, in turn, and, where
// there were any, the terminal was untouched as they were made.
func (p *prompter) askedOnly(want ...[]config.Verb) bool {
	same := slices.EqualFunc(p.asked, want, slices.Equal[[]config.Verb])
	return same && (len(want) == 0 || p.wasUntouched)
}

// The environment's credentials, where they may ask the person something
// on the terminal, as a credential_process wanting an MFA code, are asked
// for first by a command whose work checks logins, naming the verbs whose
// phases it checks, with the terminal as the person left it: before it's
// hushed, its keys read or anything drawn on it. A command that checks no
// logins, or under --json, asks for none.
func TestCredentialsThatMayPromptAreAskedBeforeTheTerminalIsTaken(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want [][]config.Verb
	}{
		{"accounts", []string{"accounts"}, [][]config.Verb{{config.VerbApply, config.VerbDestroy}}},
		{"output", []string{"output", "acme-prod/production"}, [][]config.Verb{{config.VerbOutput}}},
		{"plan", []string{"plan", "acme-prod/production"}, [][]config.Verb{{config.VerbPlan}}},
		{"destroy", []string{"destroy", "acme-prod/production"}, [][]config.Verb{{config.VerbDestroy}}},
		{"ls", []string{"ls"}, nil},
		{"accounts --json", []string{"accounts", "--json"}, nil},
		{"plan --json", []string{"plan", "acme-prod/production", "--json"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.lists.accounts, w.lists.outputs, w.lists.working = someAccounts(), someReads(), checkingAccounts
				w.launcher.then = planned(seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: 9 * time.Second})
				term, scr := watchedOn(w, 73)
				w.prompts = &prompter{untouched: func() bool { return !scr.claimed() && len(term.Grid().Text()) == 0 }}

				if code, stderr := running(t.Context(), w, term, tt.args...)(); code != 0 {
					t.Fatalf("terrace %s = %d, %q; want 0", strings.Join(tt.args, " "), code, stderr)
				}

				if !w.prompts.askedOnly(tt.want...) {
					t.Errorf("terrace %s asked first %v, the terminal untouched %t; want %v, untouched",
						strings.Join(tt.args, " "), w.prompts.asked, w.prompts.wasUntouched, tt.want)
				}
			})
		})
	}
}

// With no terminal to draw on, a command takes none, so nothing is asked
// for first: the credentials are asked for as the work goes.
func TestWithNoTerminalNothingIsAskedFirst(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"plan", []string{"plan", "acme-prod/production"}},
		{"accounts", []string{"accounts"}},
		{"output", []string{"output", "acme-prod/production"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.lists.accounts, w.lists.outputs = someAccounts(), someReads()
			w.launcher.then = planned(seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: 9 * time.Second})
			w.prompts = &prompter{untouched: func() bool { return true }}

			if code, _, stderr := w.terrace(tt.args...); code != 0 {
				t.Fatalf("terrace %s = %d, %q; want 0", strings.Join(tt.args, " "), code, stderr)
			}

			if !w.prompts.askedOnly() {
				t.Errorf("terrace %s with no terminal asked first %v, want nothing", strings.Join(tt.args, " "), w.prompts.asked)
			}
		})
	}
}

// Decision 85: a list in the terminal's background hushes nothing there,
// as setting the terminal would stop it: started there, as & starts it,
// or continued there after a Ctrl-Z, as bg continues it. Brought to the
// foreground, as fg brings it, the terminal is hushed within a spinner
// frame, and put back once the page prints.
func TestAListBroughtToTheForegroundIsHushed(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(scr *screen)
		away    func(scr *screen)
	}{
		{"started in the background", func(scr *screen) { scr.sentBack.Store(true) }, func(*screen) {}},
		{"continued in the background after Ctrl-Z", func(scr *screen) {
			scr.ctrlZ = make(chan os.Signal, 1)
			scr.suspended = func() { scr.sentBack.Store(true) }
		}, func(scr *screen) { scr.ctrlZ <- syscall.SIGTSTP }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.lists.accounts, w.lists.working = someAccounts(), checkingAccounts
				term, scr := watchedOn(w, 73)
				tt.arrange(scr)
				since := time.Now()
				done := running(t.Context(), w, term, "accounts")
				sleepTo(since, 500*time.Millisecond)
				tt.away(scr)

				sleepTo(since, time.Second)
				hushedAway := scr.hushed()
				scr.sentBack.Store(false)
				sleepTo(since, time.Second+flow80)
				hushedBack := scr.hushed()

				if code, _ := done(); code != 0 || hushedAway || !hushedBack || !scr.hushedThenPutBack() {
					t.Errorf("terrace accounts = %d, hushed in the background %t, brought back %t, put back after %t; want 0, false, true, true",
						code, hushedAway, hushedBack, scr.hushedThenPutBack())
				}
			})
		})
	}
}

// Decision 85: plan shows its run's title as its start checks, with no
// code, which the run has once it's made, and under it what the checks
// are doing; then the run's view takes the block over, its code in its
// title, and nothing of the checks is left.
func TestPlanShowsItsTitleThenItsChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.launcher.checks, w.launcher.then = checkingStart, planned(seam.RunFinished{})[:4]
		term, _ := watchedOn(w, 73)
		since := time.Now()
		done := running(t.Context(), w, term, "plan", "acme-prod/production")

		sleepTo(since, 2500*time.Millisecond)
		want := []string{" terrace  plan acme-prod/production", "", spaced(" ⠋ checking · logins · the units' config", "2s", 73)}
		if got := shown(t, term); !slices.Equal(got, want) {
			t.Errorf("as its start checks, plan shows\n%q\nwant\n%q", got, want)
		}

		sleepTo(since, 6*time.Second)
		run, err := w.store.Run("k7f2")
		if err != nil {
			t.Fatal(err)
		}
		w.append(run, seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: 9 * time.Second})
		code, stderr := done()
		page := strings.Join(shown(t, term), "\n")
		if code != 0 || !strings.Contains(page, "k7f2") || strings.Contains(page, "checking") || term.CursorHidden() {
			t.Errorf("terrace plan = %d, %q, the terminal showing\n%s\nwant 0, the run's view, its code in its title, nothing of the checks, the cursor shown",
				code, stderr, page)
		}
	})
}

// Decision 85: where keys are read, Ctrl-C as a start checks stops it: the
// block erased, the cursor shown, the keys put back, and plan exits as
// interrupted, with no run made.
func TestCtrlCStopsAStartAsItChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.launcher.checks = checkingStart
		term, scr := watchedOn(w, 73)
		done := running(t.Context(), w, term, "plan", "acme-prod/production")
		time.Sleep(1500 * time.Millisecond)
		synctest.Wait()

		scr.keys.c <- terminal.Key{Kind: terminal.KeyCtrlC}
		code, _ := done()

		if got := shown(t, term); code != 130 || len(got) != 0 || term.CursorHidden() || !scr.keys.closed.Load() {
			t.Errorf("Ctrl-C, terrace plan = %d, the terminal showing %q, the cursor hidden %t, the keys put back %t; want 130, nothing, shown, put back",
				code, got, term.CursorHidden(), scr.keys.closed.Load())
		}
		if _, err := w.store.Run("k7f2"); err == nil {
			t.Error("a start stopped as it checked made its run")
		}
	})
}

// Decision 85: a start its checks refuse under the live block erases the
// block, the cursor shown and the keys put back, and says why on stderr as
// it does where no one watches, exiting as refused, with no run made.
func TestARefusedStartErasesItsChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.launcher.checks = checkingStart
		w.launcher.err = &cloud.SignedOutError{Credentials: cloud.ProfileCredentials("acme-prod"), Err: cloud.ErrExpired}
		_, _, unwatched := w.terrace("plan", "acme-prod/production")
		term, scr := watchedOn(w, 73)
		since := time.Now()
		done := running(t.Context(), w, term, "plan", "acme-prod/production")

		sleepTo(since, 2500*time.Millisecond)
		if got := shown(t, term); len(got) != 3 {
			t.Fatalf("as its start checks, plan shows %q, want its title over its working line", got)
		}

		code, stderr := done()
		if got := shown(t, term); code != 3 || len(got) != 0 || term.CursorHidden() || !scr.keys.closed.Load() {
			t.Errorf("refused, terrace plan = %d, the terminal showing %q, the cursor hidden %t, the keys put back %t; want 3, nothing, shown, put back",
				code, got, term.CursorHidden(), scr.keys.closed.Load())
		}
		if stderr == "" || stderr != unwatched {
			t.Errorf("refused, terrace plan told\n%s\nwant what it tells where no one watches:\n%s", stderr, unwatched)
		}
		if _, err := w.store.Run("k7f2"); err == nil {
			t.Error("a refused start made its run")
		}
	})
}

// Decision 85: an apply's checks hand the terminal to its run's view, which
// reads the keys from there: the question the run waits at is answered
// from the terminal, a landing the click.
func TestAnApplyAnswersItsQuestionOnceItsChecksHandOver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.launcher.checks = checkingStart
		term, scr := watchedOn(w, 108)
		since := time.Now()
		done := running(t.Context(), w, term, "apply", "acme-prod/production")

		sleepTo(since, 6*time.Second)
		run, err := w.store.Run("k7f2")
		if err != nil {
			t.Fatal(err)
		}
		w.awaiting(run, seam.NeedClick)
		time.Sleep(time.Second) // the run read again, and drawn
		synctest.Wait()
		page := strings.Join(shown(t, term), "\n")
		if !strings.Contains(page, "Apply 4 changes across 2 units?") || strings.Contains(page, "checking") {
			t.Fatalf("waiting, terrace apply shows\n%s\nwant its question, nothing of its checks", page)
		}

		scr.keys.c <- terminal.Key{Kind: terminal.KeyRune, Rune: 'a', At: time.Now()}
		synctest.Wait()
		st, err := run.State(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if st.Answer == nil || st.Answer.Answered.By != seam.ByYou || st.Answer.Answered.Via != seam.ViaTerminal {
			t.Errorf("a pressed at the question, the run's answer = %+v, want approved by you from the terminal", st.Answer)
		}

		w.append(run, seam.ApplyStarted{Round: 1}, seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: time.Minute})
		if code, stderr := done(); code != 0 || term.CursorHidden() {
			t.Errorf("terrace apply = %d, %q, the cursor hidden %t; want 0, shown", code, stderr, term.CursorHidden())
		}
	})
}

// Decision 85: a launch that fails once its run is made exits as that
// failure, not as interrupted, though Ctrl-C came as it checked, read as a
// key or as an interrupt: the run exists.
func TestALaunchThatMadeItsRunIsntInterrupted(t *testing.T) {
	tests := []struct {
		name      string
		interrupt func(scr *screen, cancel context.CancelFunc)
	}{
		{"Ctrl-C read as a key", func(scr *screen, _ context.CancelFunc) { scr.keys.c <- terminal.Key{Kind: terminal.KeyCtrlC} }},
		{"an interrupt", func(_ *screen, cancel context.CancelFunc) { cancel() }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t)
				w.launcher.checks = func(ctx context.Context, _ progress.Tell) error {
					<-ctx.Done()
					return nil
				}
				w.launcher.err = &launch.RunError{Run: record.RunState{RunStarted: seam.RunStarted{Code: "k7f2"}}, Started: true, Err: errors.New("its lease couldn't be renewed")}
				term, scr := watchedOn(w, 73)
				ctx, cancel := context.WithCancel(t.Context())
				done := running(ctx, w, term, "plan", "acme-prod/production")
				time.Sleep(time.Second)
				synctest.Wait()

				tt.interrupt(scr, cancel)
				code, stderr := done()

				if code != 1 || !strings.Contains(stderr, "k7f2") {
					t.Errorf("%s, then its run made and failed, terrace plan = %d, %q; want 1, naming the run", tt.name, code, stderr)
				}
			})
		})
	}
}

// Decision 85: a run whose view can't start, its record gone between its
// start and its first read, erases the block its checks left drawn, the
// cursor shown.
func TestARunWhoseViewCantStartErasesItsChecks(t *testing.T) {
	w := newWorld(t)
	run := w.start(started(config.VerbPlan))
	if err := os.RemoveAll(run.Dir()); err != nil {
		t.Fatal(err)
	}
	term := frametest.NewTerminal(73, 40)

	err := cli.ViewAfterChecks(t.Context(), w.deps(), term, 73, run)

	if got := shown(t, term); err == nil || len(got) != 0 || term.CursorHidden() {
		t.Errorf("its record gone, the view = %v, the terminal showing %q, the cursor hidden %t; want its error, nothing shown, the cursor shown",
			err, got, term.CursorHidden())
	}
}

// breaking is a terminal whose writes fail once it's broken, as one gone
// does.
type breaking struct {
	io.Writer
	broken atomic.Bool
}

func (b *breaking) Write(p []byte) (int, error) {
	if b.broken.Load() {
		return 0, syscall.EIO
	}
	return b.Writer.Write(p)
}

// Decision 85: a working line that can't be drawn, the terminal gone,
// stops the work it shows rather than wait on it, and the command fails
// as the terminal did.
func TestAWorkingLineThatCantBeDrawnStopsItsWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.lists.working = func(ctx context.Context, tell progress.Tell) error {
			return part(ctx, tell, start.PartUnits, 0, time.Hour)
		}
		term, _ := watchedOn(w, 73)
		out := &breaking{Writer: term}
		since := time.Now()
		done := running(t.Context(), w, out, "accounts")
		sleepTo(since, time.Second)

		out.broken.Store(true)
		code, stderr := done()

		if took := time.Since(since); code != 1 || !strings.Contains(stderr, syscall.EIO.Error()) || took >= time.Hour {
			t.Errorf("its terminal gone, terrace accounts = %d, %q after %v; want 1, the terminal's error, at once", code, stderr, took)
		}
	})
}

// applyingTwo is an apply in w with two of its units running.
func applyingTwo(t *testing.T, w *world) {
	t.Helper()
	run := w.waiting(seam.NeedClick)
	if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	w.append(run, seam.ApplyStarted{Round: 1}, seam.Progress{Phase: seam.PhaseApply, Round: 1, Total: 2, Running: 2})
}

// Decision 85: cancel shows its header at once, the run's code and what it
// is, then that it waits while the run's units finish, counting them down;
// then the close settles in the block's place.
func TestCancelShowsItsHeaderAsItWaits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		applyingTwo(t, w)
		term, _ := watchedOn(w, 73)
		since := time.Now()
		done := running(t.Context(), w, term, "cancel", "k7f2")
		header := spaced(" terrace ─ cancel k7f2", "apply acme-prod/production", 73)

		sleepTo(since, 1500*time.Millisecond)
		if got, want := shown(t, term), []string{header, "", spaced(" ⠋ waiting while 2 units finish", "1s", 73)}; !slices.Equal(got, want) {
			t.Errorf("as it waits cancel shows\n%q\nwant\n%q", got, want)
		}
		run, err := w.store.Run("k7f2")
		if err != nil {
			t.Fatal(err)
		}
		w.append(run, seam.Progress{Phase: seam.PhaseApply, Round: 1, Done: 1, Total: 2, Running: 1})
		sleepTo(since, 2500*time.Millisecond)
		if got, want := shown(t, term), []string{header, "", spaced(" ⠋ waiting while 1 unit finishes", "2s", 73)}; !slices.Equal(got, want) {
			t.Errorf("with a unit left cancel shows\n%q\nwant\n%q", got, want)
		}

		w.append(run, seam.RoundFinished{Round: 1}, seam.RunFinished{End: seam.StateCancelled, Round: 1, Rounds: 1})
		code, stderr := done()
		page := strings.Join(shown(t, term), "\n")
		if code != 0 || strings.Count(page, "cancel k7f2") != 1 || strings.Contains(page, "waiting") || term.CursorHidden() {
			t.Errorf("terrace cancel = %d, %q, the terminal showing\n%s\nwant 0, its header once over the close, the cursor shown", code, stderr, page)
		}
	})
}

// framing is a command's working line as a frame holds it: what's set up,
// the command, and how far into its work it's drawn.
type framing struct {
	arrange func(t *testing.T, w *world)
	args    []string
	at      time.Duration
}

// framings are the working lines' frames, by their stem.
var framings = map[string]framing{
	"working-accounts": {func(_ *testing.T, w *world) { w.lists.accounts, w.lists.working = someAccounts(), checkingAccounts },
		[]string{"accounts"}, 2500 * time.Millisecond},
	"working-ls": {func(_ *testing.T, w *world) {
		w.lists.working = func(ctx context.Context, tell progress.Tell) error {
			return part(ctx, tell, start.PartUnits, 0, 6*time.Second)
		}
	}, []string{"ls"}, 4 * time.Second},
	"working-output": {func(_ *testing.T, w *world) { w.lists.working = readingOutputs },
		[]string{"output", "acme-prod/production"}, 4 * time.Second},
	"working-plan": {func(_ *testing.T, w *world) { w.launcher.checks = checkingStart },
		[]string{"plan", "acme-prod/production"}, 2500 * time.Millisecond},
	"working-cancel": {applyingTwo, []string{"cancel", "k7f2"}, 4 * time.Second},
}

// TestWorkingFramesDrawAsTheirGoldenFrames holds each command's working
// line under its header, drawn to a virtual terminal at each of the width
// sweep's widths, to its golden frame, cell for cell.
func TestWorkingFramesDrawAsTheirGoldenFrames(t *testing.T) {
	drawn := map[string]string{}
	for stem, f := range framings {
		for _, width := range []int{52, 73, 108} {
			name := stem + "-" + strconv.Itoa(width)
			t.Run(name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					w := newWorld(t)
					f.arrange(t, w)
					term, _ := watchedOn(w, width)
					ctx, stop := context.WithCancel(t.Context())
					since := time.Now()
					done := running(ctx, w, term, f.args...)
					sleepTo(since, f.at)
					if err := term.Err(); err != nil {
						t.Fatal(err)
					}
					drawn[name] = term.ANSI()
					stop()
					done()
				})
			})
		}
	}
	frametest.Check(t, workingFrames, drawn, nil)
}

// Decision 85: output says it's checking, as a start does, then reading
// its units' outputs, counting the units, then that alone once they're
// read.
func TestOutputChecksThenReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.lists.outputs = someReads()
		w.lists.working = func(ctx context.Context, tell progress.Tell) error {
			if err := readingOutputs(ctx, tell); err != nil {
				return err
			}
			time.Sleep(time.Second)
			return nil
		}
		term, _ := watchedOn(w, 73)
		since := time.Now()
		done := running(t.Context(), w, term, "output", "acme-prod/production")
		for _, at := range []struct {
			at   time.Duration
			line string
		}{
			{500 * time.Millisecond, " ⠋ checking · units · logins · the units' config"},
			{4 * time.Second, spaced(" ⠋ reading the outputs of 12 units", "4s", 73)},
			{6500 * time.Millisecond, spaced(" ⠋ reading outputs", "6s", 73)},
		} {
			sleepTo(since, at.at)
			if got := shown(t, term); len(got) != 3 || got[2] != at.line {
				t.Errorf("%v on, output shows %q, want its working line %q", at.at, got, at.line)
			}
		}
		if code, stderr := done(); code != 0 {
			t.Errorf("terrace output = %d, %q; want 0", code, stderr)
		}
	})
}
