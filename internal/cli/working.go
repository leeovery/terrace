package cli

import (
	"context"
	"errors"
	"sync"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/fanout"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/start"
)

// reports are what a command's work has told of its parts so far: each
// part's last report.
type reports map[progress.Part]progress.Report

// told keeps what a command's work tells, for its working line to read at
// each frame.
type told struct {
	mu   sync.Mutex
	last reports
}

// tell keeps r as its part's last report.
func (t *told) tell(r progress.Report) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.last == nil {
		t.last = reports{}
	}
	t.last[r.Part] = r
}

// doing is what words say of the reports so far.
func (t *told) doing(words func(reports) flow.Doing) flow.Doing {
	t.mu.Lock()
	defer t.mu.Unlock()
	return words(t.last)
}

// naming is how the working line names a part, from its last report.
type naming struct {
	part  progress.Part
	words func(progress.Report) flow.Part
}

// called is a part the working line names in words alone.
func called(part progress.Part, words string) naming {
	return naming{part: part, words: func(progress.Report) flow.Part { return flow.Part{Name: words} }}
}

// under are the names of those of parts that haven't landed, in their
// order: a part not yet started is still to come.
func (r reports) under(parts ...naming) []flow.Part {
	var out []flow.Part
	for _, p := range parts {
		if got := r[p.part]; !got.Landed {
			out = append(out, p.words(got))
		}
	}
	return out
}

// The parts of the commands' work as their working lines name them
// (design/terminal-ui.md, "The working line").
var (
	terragruntPart    = called(start.PartTerragrunt, "Terragrunt's version")
	unitsPart         = called(start.PartUnits, "units")
	loginsPart        = loginsFor(start.PartLogins, "account", "accounts")
	profileLoginsPart = loginsFor(lists.PartProfileLogins, "profile", "profiles")
	configPart        = called(start.PartConfig, "the units' config")
	writeAccessPart   = called(lists.PartWriteAccess, "whether they can delete")
)

// loginsFor names the logins part, counting what it checks the logins of,
// one and many, once it's told how many; "logins" alone till then, and
// where room is short.
func loginsFor(part progress.Part, one, many string) naming {
	return naming{part: part, words: func(r progress.Report) flow.Part {
		if r.Count == 0 {
			return flow.Part{Name: "logins"}
		}
		return flow.Part{Name: "logins for " + flow.Plural(r.Count, one, many), Short: "logins"}
	}}
}

// accountsDoing is what accounts is doing: checking its units, then each
// account's login, then its write access. Without the account guard, the
// logins are the everyday profiles', counted as such.
func accountsDoing(r reports) flow.Doing {
	logins := loginsPart
	if _, profiles := r[lists.PartProfileLogins]; profiles {
		logins = profileLoginsPart
	}
	return flow.Doing{Verb: "checking", Parts: r.under(unitsPart, logins, writeAccessPart)}
}

// lsDoing is what ls is doing.
func lsDoing(reports) flow.Doing { return flow.Doing{Verb: "finding units"} }

// outputDoing is what output is doing: a start's checks, then reading its
// units' outputs, counting the units while they're read once it's told how
// many.
func outputDoing(r reports) flow.Doing {
	if got, reading := r[lists.PartOutputs]; reading {
		if got.Count == 0 || got.Landed {
			return flow.Doing{Verb: "reading outputs"}
		}
		return flow.Doing{Verb: "reading the outputs of " + flow.Plural(got.Count, "unit", "units")}
	}
	return flow.Doing{Verb: "checking", Parts: r.under(unitsPart, loginsPart, configPart)}
}

// startDoing is what plan, apply and destroy are doing before their run is
// made: its start's checks.
func startDoing(r reports) flow.Doing {
	return flow.Doing{Verb: "checking", Parts: r.under(terragruntPart, unitsPart, loginsPart, configPart)}
}

// cancelDoing is what cancel is doing: waiting while the run's running
// units finish, where it knows of any, and else for the run to stop.
func cancelDoing(r reports) flow.Doing {
	if f := r[runs.PartFinishing]; f.Count > 0 {
		return flow.Doing{Verb: "waiting while " + flow.Plural(f.Count, "unit finishes", "units finish")}
	}
	return flow.Doing{Verb: "waiting for the run to stop"}
}

// showing is how a command shows a person its work before what it prints
// is ready (decision 85): its header as it's known so far, and what words
// say it's doing from what the work tells; and the verbs whose phases'
// logins the work checks, none for work that asks the cloud nothing.
type showing struct {
	head   func(width int) []ink.Row
	words  func(reports) flow.Doing
	logins []config.Verb
}

// everyday are the verbs whose phases accounts and home check the logins
// of: every tier's everyday phases, as an apply or a destroy runs them.
var everyday = []config.Verb{config.VerbApply, config.VerbDestroy}

// working runs work, drawing w on d from the spinner's first frame until
// work returns (flow.Working), and reports whether it drew a block, which
// it leaves drawn for what's printed next to settle over. Where d reads
// keys, Ctrl-C interrupts the work. Work that fails once its ctx has
// ended, by a signal or Ctrl-C, fails as signalled, but for a launch that
// failed once its run was made: that run goes on, and the command exits as
// its failure says. A drawing that fails interrupts the work, and its error
// is the one told. A panic in work puts the terminal back before it goes
// on, as a *fanout.PanicError holding the stack of the work's goroutine.
func (c commands) working(ctx context.Context, d display, w showing, work func(context.Context, progress.Tell) error) (bool, error) {
	workCtx, interrupt := context.WithCancel(ctx)
	defer interrupt()
	drawCtx, worked := context.WithCancel(ctx)
	defer worked()
	var (
		t        told
		wg       sync.WaitGroup
		err      error
		panicked *fanout.PanicError
	)
	wg.Go(func() {
		defer worked()
		defer func() {
			if v := recover(); v != nil {
				panicked = fanout.Caught(v)
			}
		}()
		err = work(workCtx, t.tell)
	})
	line := flow.Working{
		Out: d.out, Screen: d.screen, Now: c.deps.Now, Keyboard: d.keyboard(), Header: w.head,
		Doing: func() flow.Doing { return t.doing(w.words) },
	}
	if d.keys != nil {
		line.Interrupt = interrupt
	}
	drew, drawErr := line.Run(drawCtx)
	if drawErr != nil {
		interrupt()
	}
	wg.Wait()
	if panicked != nil {
		_ = d.out.Close() // the panic is what's told
		panic(panicked)
	}
	if drawErr != nil {
		return drew, drawErr
	}
	if _, made := errors.AsType[*launch.RunError](err); err != nil && workCtx.Err() != nil && !made {
		return drew, &signalledError{err: err}
	}
	return drew, err
}

// quittable is ctx, ended too as Deps.Quit ends it, where it's set.
func (c commands) quittable(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.deps.Quit == nil {
		return context.WithCancel(ctx)
	}
	return c.deps.Quit(ctx)
}

// askPromptingFirst asks for the environment's credentials, where they may
// ask the person something on the terminal, such as a credential_process
// wanting an MFA code, and a phase of verbs may run with them: before the
// command takes the terminal to read its keys or hush it, with the
// terminal as the person left it (Deps.Prompts). A folder that can't be
// read asks nothing: the command meets it.
func (c commands) askPromptingFirst(ctx context.Context, verbs ...config.Verb) {
	if c.deps.Prompts == nil || len(verbs) == 0 {
		return
	}
	cwd, err := c.deps.Getwd()
	if err != nil {
		return
	}
	c.deps.Prompts.AskPromptingFirst(ctx, cwd, verbs...)
}

// onTerminal reports whether stdout is a terminal terrace draws on.
func (c commands) onTerminal() bool { return c.deps.Terminals.Stdout && c.deps.Screen != nil }

// watchable reports whether a person watches what a command writes as f
// says, in a terminal, so its work is shown them as it goes (decision
// 85): with no --json, to a terminal, and not a dumb one.
func (c commands) watchable(f format) bool {
	return !f.json && c.onTerminal() && c.getenv()("TERM") != "dumb"
}

// page is what a list prints: its document under --json, and else its
// rows at a width.
type page struct {
	json any
	rows func(width int) []ink.Row
}

// gathered prints the page gather gathers, as emitList does. Where a
// person watches it (watchable), the list's header and what it's doing
// draw as a live block from the spinner's first frame, worded as w says
// from what gather tells, and the page settles over it (decision 85).
// Meanwhile Ctrl-Z erases the block, the cursor shown, before the process
// stops; and SIGTERM and SIGHUP end the gathering as an interrupt does,
// the terminal put back. A list reads no keys, so Ctrl-C stays an
// interrupt, but hushes the terminal until its page prints: an Enter
// echoed would move the cursor under the block. Meanwhile Ctrl-\ ends the
// gathering as an interrupt does, the terminal put back (Deps.Quit).
func (c commands) gathered(cmd *cobra.Command, f format, w showing, gather func(context.Context, progress.Tell) (page, error)) error {
	if !c.watchable(f) {
		p, err := gather(cmd.Context(), nil)
		if err != nil {
			return err
		}
		return c.emitList(cmd, f, p.json, p.rows)
	}
	ctx, stop := c.terminable(cmd.Context())
	defer stop()
	c.askPromptingFirst(ctx, w.logins...)
	pal, asked := c.listPalette(ctx)
	ctx, unquit := c.quittable(ctx)
	defer unquit()
	d := display{screen: c.screenNow(), stops: c.deps.Screen.TakeStops(), hushed: c.hush()}
	defer func() { _ = d.close() }() // a terminal that won't be put back leaves nothing to try
	d.out = flow.NewRegion(cmd.OutOrStdout(), pal, func() int { return d.screen().Width })
	var p page
	drew, err := c.working(ctx, d, w, func(ctx context.Context, tell progress.Tell) (err error) {
		p, err = gather(ctx, tell)
		return err
	})
	if err != nil {
		_ = d.out.Close() // err is what's told
		return err
	}
	out := d.out
	if !drew {
		out = flow.NewLines(cmd.OutOrStdout(), pal)
	}
	if err := out.Draw(p.rows(d.screen().Width), nil); err != nil {
		return err
	}
	return asked
}
