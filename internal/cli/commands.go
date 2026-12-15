package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/unit"
)

// jsonFlag is the flag that has a command print one JSON document (3.2.5).
const jsonFlag = "json"

// cwdError is the folder the command runs in, which couldn't be read.
type cwdError struct {
	err error
}

func (e *cwdError) Error() string { return "couldn't read the folder you're in: " + e.err.Error() }
func (e *cwdError) Unwrap() error { return e.err }

// Kind is errkind.KindState: the system refused it.
func (e *cwdError) Kind() errkind.Kind { return errkind.KindState }

func cwdUnread(e *cwdError, _ voice) said {
	return said{lead: "couldn't read the folder you're in", detail: detailOf(osCause(e.err))}
}

// commands builds terrace's commands over deps.
type commands struct {
	deps Deps
}

// shapes builds the shapes for a command run in r.
func (c commands) shapes(ctx context.Context, r runs.Repo) shapes {
	return shapes{zone: c.deps.Now().Location(), repo: r, login: loginsFrom(ctx, c.deps.Profiles)}
}

// format is how a command writes its result: as one JSON document where
// --json is set, and else as its plain line.
type format struct {
	json bool
}

// bind gives cmd the --json flag that sets f.
func (f *format) bind(cmd *cobra.Command) {
	cmd.Flags().BoolVar(&f.json, jsonFlag, false, "print one JSON document")
}

// emit writes v, or plain, to cmd's stdout.
func (f format) emit(cmd *cobra.Command, v any, plain string) error {
	if f.json {
		return writeJSON(cmd.OutOrStdout(), v)
	}
	_, err := fmt.Fprintln(cmd.OutOrStdout(), plain)
	return err
}

// startCommand is plan, apply or destroy: it starts the run detached, then
// with --json returns it at once, its code given (3.3.4, 4.1.5), and else
// shows it as it happens, live in a terminal and as plain lines elsewhere
// (4.1.6, 3.3.1), its start's checks shown as they go before the run is
// made (decision 85).
func (c commands) startCommand(verb config.Verb, short string) *cobra.Command {
	var (
		flags seam.Flags
		out   format
	)
	cmd := &cobra.Command{
		Use:   string(verb) + " <target>",
		Short: short,
		Args:  takes(1, 1, "needs a target, the folder of units to "+verbPhrase(verb), "takes one target"),
		RunE: func(cmd *cobra.Command, args []string) error {
			in := start.Input{Verb: verb, Target: args[0], Flags: flags, By: c.deps.Terminals.by()}
			if out.json {
				r, st, err := c.launch(cmd.Context(), in)
				if err != nil {
					return err
				}
				return writeJSON(cmd.OutOrStdout(), c.shapes(cmd.Context(), r).full(st))
			}
			if c.onTerminal() {
				c.askPromptingFirst(cmd.Context(), verb)
			}
			return c.onDisplay(cmd.Context(), cmd.OutOrStdout(), func(ctx context.Context, d display) error {
				r, run, err := c.launchShown(ctx, d, in)
				if err != nil {
					_ = d.out.Close() // err is what's told
					return err
				}
				return c.viewOn(ctx, d, r, run, viewing{via: seam.ViaTerminal, warn: cmd.ErrOrStderr()})
			})
		},
	}
	cmd.Flags().BoolVar(&flags.WithDeps, "with-deps", false, "take the units the target depends on too")
	cmd.Flags().BoolVar(&flags.Local, "local", false, "take modules from the local checkouts terrace.hcl maps")
	cmd.Flags().BoolVar(&flags.Affected, "affected", false, "take only the units changed between the default branch and this branch")
	out.bind(cmd)
	return cmd
}

// launchShown starts the run in, as launch does, its start's checks shown
// on d under the run's title as they go, and opens it to be viewed.
func (c commands) launchShown(ctx context.Context, d display, in start.Input) (runs.Repo, *record.Run, error) {
	target := filepath.Clean(in.Target)
	shown := showing{head: func(width int) []ink.Row { return flow.Title(in.Verb, target, width) }, words: startDoing}
	var st record.RunState
	_, err := c.working(ctx, d, shown, func(ctx context.Context, tell progress.Tell) (err error) {
		in.Tell = tell
		_, st, err = c.launch(ctx, in)
		return err
	})
	if err != nil {
		return runs.Repo{}, nil, err
	}
	return c.run(ctx, string(st.Code))
}

// launch starts the run in, from the folder the command runs in, and is
// the repo it started in, where its words are written from.
func (c commands) launch(ctx context.Context, in start.Input) (runs.Repo, record.RunState, error) {
	cwd, err := c.deps.Getwd()
	if err != nil {
		return runs.Repo{}, record.RunState{}, &cwdError{err: err}
	}
	in.Cwd = cwd
	st, err := c.deps.Launcher.Launch(ctx, in)
	r := c.locate(ctx, cwd)
	if err != nil {
		return r, st, within(r, &startError{err: err, in: in})
	}
	return r, st, nil
}

// locate is the repo cwd is in, for a start's words. Where it can't be
// found, its targets are written from the root: the start itself says why,
// where that's what refused it.
func (c commands) locate(ctx context.Context, cwd string) runs.Repo {
	r, err := c.deps.Records.Locate(ctx, cwd)
	if err != nil {
		return runs.Repo{}
	}
	return r
}

// waitCommand blocks until the run ends or waits for a person (9.2).
func (c commands) waitCommand() *cobra.Command {
	var out format
	cmd := &cobra.Command{
		Use:   "wait <code>",
		Short: "Wait until a run ends or needs approval",
		Args:  takes(1, 1, "needs a run's code", "takes one run's code"),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, run, err := c.run(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			st, err := runs.Wait(cmd.Context(), run)
			if err != nil {
				return within(r, err)
			}
			if err := out.emit(cmd, c.shapes(cmd.Context(), r).full(st), line(st, c.deps.Now().Location())); err != nil {
				return err
			}
			return exit(endStatus(st))
		},
	}
	out.bind(cmd)
	return cmd
}

// cancelCommand cancels a run and waits for its close (4.8.2, 3.1.15),
// shown, where a person watches, under the cancel's header as it goes
// (decision 85): it did what it was asked where the run closes cancelled
// (3.5.1).
func (c commands) cancelCommand() *cobra.Command {
	var out format
	cmd := &cobra.Command{
		Use:   "cancel <code>",
		Short: "Cancel a run: it stops once any units already running finish",
		Args:  takes(1, 1, "needs a run's code", "takes one run's code"),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, run, err := c.run(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			var st record.RunState
			err = c.gathered(cmd, out, c.cancelShown(cmd.Context(), out, r, run), func(ctx context.Context, tell progress.Tell) (page, error) {
				closed, cerr := runs.Cancel(ctx, run, c.deps.Terminals.by(), tell)
				if cerr != nil {
					return page{}, within(r, cerr)
				}
				st = closed
				return c.cancelled(ctx, out, r, run, st)
			})
			if err != nil || st.State == seam.StateCancelled {
				return err
			}
			return exit(endStatus(st))
		},
	}
	out.bind(cmd)
	return cmd
}

// cancelShown is how cancel shows a person its wait, where one watches:
// under its header, which names the run as its record stands as the
// cancel begins.
func (c commands) cancelShown(ctx context.Context, out format, r runs.Repo, run *record.Run) showing {
	shown := showing{words: cancelDoing}
	if !c.watchable(out) {
		return shown
	}
	st, _ := runs.State(ctx, run) // a record that can't be read, the cancel refuses
	st.Code = run.Code()
	shown.head = listview.Cancel{State: st, Options: c.cancelOptions(r)}.Head
	return shown
}

// cancelled is the close of run, which st has ended, as cancel prints it:
// its state where --json is set, and else the close as the run's view
// draws it, from its record.
func (c commands) cancelled(ctx context.Context, out format, r runs.Repo, run *record.Run, st record.RunState) (page, error) {
	if out.json {
		return page{json: c.shapes(ctx, r).full(st)}, nil
	}
	entries, err := run.Entries(seam.TypeUnitOutput)
	if err != nil {
		return page{}, within(r, err)
	}
	return page{rows: listview.Cancel{Entries: entries, State: st, When: c.when(), Options: c.cancelOptions(r)}.Rows}, nil
}

// cancelOptions word a cancelled run as its view does, from r.
func (c commands) cancelOptions(r runs.Repo) flow.Options {
	return flow.Options{Zone: c.deps.Now().Location(), Target: r.Target}
}

// showCommand prints a run as its view settled it, a unit's plans, one
// resource's block, or the log (7.6; decision 72); with --json, the run,
// a unit's changes or one resource in full. Of a run whose record it
// can't read in full, it gives what it can, and exits 1, saying why on
// stderr without --json, where the run it gives says why with it.
func (c commands) showCommand() *cobra.Command {
	var (
		out format
		log bool
	)
	cmd := &cobra.Command{
		Use:   "show <code> [unit] [resource]",
		Short: "Print a run as it ended, one unit's plan, one resource's change, or the tools' log",
		Args:  takes(1, 3, "needs a run's code", "takes a run's code, then at most a unit and a resource"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if out.json && log {
				return &stepsError{
					err:  usageError{errors.New("--json can't include the log")},
					next: []stepJSON{{Lead: "read the whole log", Command: seam.StepCommand(seam.StepKindLog, seam.RunStarted{Code: seam.Code(args[0])}, "")}},
				}
			}
			r, run, err := c.run(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if log {
				return within(r, copyLog(cmd.OutOrStdout(), run))
			}
			st, err := runs.State(cmd.Context(), run)
			if err != nil {
				return within(r, err)
			}
			if !out.json && st.Unreadable == nil {
				rows, err := c.showRows(r, st, run, args[1:])
				if err != nil {
					return within(r, err)
				}
				return c.printed(cmd, rows)
			}
			v, err := c.shown(cmd.Context(), r, st, run, args[1:])
			if err != nil {
				return within(r, err)
			}
			if err := out.emit(cmd, v, line(st, c.deps.Now().Location())); err != nil {
				return err
			}
			switch {
			case st.Unreadable == nil:
				return nil
			case out.json:
				return exit(statusFailed)
			}
			return within(r, st.Unreadable)
		},
	}
	out.bind(cmd)
	cmd.Flags().BoolVar(&log, "log", false, "print the tools' own output, verbatim")
	return cmd
}

// showRows are what show prints of the run in st for args, read from its
// record, laid out at a width: the run as its view settled it, a unit's
// plans, or one resource's block (decision 72). The lookup and the rows
// share one read of the record.
func (c commands) showRows(r runs.Repo, st record.RunState, run *record.Run, args []string) (func(width int) []ink.Row, error) {
	entries, err := run.Entries()
	if err != nil {
		return nil, err
	}
	rec := flow.Record{Entries: entries, Options: flow.Options{Zone: c.deps.Now().Location(), Target: r.Target, Now: c.deps.Now}}
	if len(args) == 0 {
		return rec.Rows, nil
	}
	locate := func(in unit.Path, address string) (runs.Resource, error) {
		return runs.LocateResource(entries, st, in, address)
	}
	u, found, err := showArgs(st, args, locate)
	switch {
	case err != nil:
		return nil, err
	case found != nil:
		return func(width int) []ink.Row {
			return rec.ResourceRows(found.Unit.Path, found.Round, found.Change.Address, width)
		}, nil
	}
	return func(width int) []ink.Row { return rec.UnitRows(u.Path, width) }, nil
}

// shown is what show gives with --json of the run in st for args: the
// run, a unit of it, or one resource. Of a run whose record it can't read
// in full, it gives the run alone.
func (c commands) shown(ctx context.Context, r runs.Repo, st record.RunState, run *record.Run, args []string) (any, error) {
	sh := c.shapes(ctx, r)
	switch {
	case len(args) == 0:
		return sh.full(st), nil
	case st.Unreadable != nil:
		return nil, st.Unreadable
	}
	locate := func(in unit.Path, address string) (runs.Resource, error) {
		return runs.FindResource(run, st, in, address)
	}
	u, found, err := showArgs(st, args, locate)
	switch {
	case err != nil:
		return nil, err
	case found != nil:
		return sh.resource(st.Code, *found), nil
	}
	p, err := runs.PlanOf(run, u)
	if err != nil {
		return nil, err
	}
	return sh.unit(st.Code, p), nil
}

// showArgs is what show's arguments after the code name in the run in st
// (7.6.7): a unit; or a resource, nil for none, as locate finds it, in
// the unit they name first where they name two.
func showArgs(st record.RunState, args []string, locate func(in unit.Path, address string) (runs.Resource, error)) (seam.Unit, *runs.Resource, error) {
	u, isUnit := runs.FindUnit(st, args[0])
	var (
		found runs.Resource
		err   error
	)
	switch {
	case len(args) == 1 && isUnit:
		return u, nil, nil
	case len(args) == 1:
		found, err = locate(unit.Path{}, args[0])
	case !isUnit:
		return seam.Unit{}, nil, usageError{fmt.Errorf("%q isn't one of run %s's units: given two names, the first is a unit and the second a resource", args[0], st.Code)}
	default:
		found, err = locate(u.Path, args[1])
	}
	if err != nil {
		return seam.Unit{}, nil, err
	}
	return found.Unit, &found, nil
}

// copyLog writes the run's log to w, verbatim (7.6.4).
func copyLog(w io.Writer, run *record.Run) error {
	f, err := run.ReadLog()
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }() // read only
	_, err = io.Copy(w, f)
	return err
}

// runsCommand lists today's runs, newest first (3.1.12).
func (c commands) runsCommand() *cobra.Command {
	var out format
	cmd := &cobra.Command{
		Use:   "runs",
		Short: "List today's runs, newest first",
		Args:  takes(0, 0, "", "takes no arguments"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, err := c.open(cmd.Context())
			if err != nil {
				return err
			}
			all, err := r.Store.List(cmd.Context())
			if err != nil {
				return within(r, err)
			}
			today := runs.Today(all, c.deps.Now())
			if out.json {
				sh := c.shapes(cmd.Context(), r)
				doc := runsJSON{Runs: make([]runJSON, len(today))}
				for i, st := range today {
					doc.Runs[i] = sh.run(st)
				}
				return writeJSON(cmd.OutOrStdout(), doc)
			}
			return c.printed(cmd, c.runsView(r, all, today).Rows)
		},
	}
	out.bind(cmd)
	return cmd
}

// runsView is today's runs, of all the kept runs, as runs draws them, each
// run under way with the engine's last word on its progress, a target its
// record doesn't give left blank; or where there are none, the repo's last
// run.
func (c commands) runsView(r runs.Repo, all, today []record.RunState) listview.Runs {
	view := listview.Runs{Repo: c.homed(r.Root), Today: make([]listview.Run, len(today)), When: c.when()}
	for i, st := range today {
		view.Today[i] = listview.Run{RunState: st, Progress: progressOf(r.Store, st)}
		if !st.Target.IsZero() {
			view.Today[i].Target = r.Target(st.Target)
		}
	}
	if len(today) == 0 {
		view.Last = lastRun(all, r)
	}
	return view
}

// progressOf is the engine's last word on the progress of st, a run under
// way, from its record: nil for a run that has ended or waits, and for one
// whose record can't be read for it, whose row then says no more than its
// state.
func progressOf(s *record.Store, st record.RunState) *seam.Progress {
	if !slices.Contains([]seam.State{seam.StatePlanning, seam.StateApplying, seam.StateDestroying}, st.State) {
		return nil
	}
	run, err := s.Run(st.Code)
	if err != nil {
		return nil
	}
	entries, err := run.Entries(seam.TypeUnitOutput)
	if err != nil {
		return nil
	}
	for _, e := range slices.Backward(entries) {
		if p, ok := e.Event.(seam.Progress); ok {
			return &p
		}
	}
	return nil
}

// noteCommand attaches the agent's read to a run (9.3).
func (c commands) noteCommand() *cobra.Command {
	return &cobra.Command{
		Use:   `note <code> "<text>"`,
		Short: "Add the agent's note to a run, shown at approval",
		Args:  takes(2, 2, "needs a run's code and the note's text", "takes a run's code and the note's text"),
		RunE: func(cmd *cobra.Command, args []string) error {
			text := strings.TrimSpace(args[1])
			if text == "" {
				return usageError{errors.New(`a note can't be empty: terrace note <code> "<text>"`)}
			}
			r, run, err := c.run(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			entry, _, err := run.Append(cmd.Context(), seam.NoteAttached{Text: text})
			if entry.Event == nil {
				return within(r, err)
			}
			zone := c.deps.Now().Location()
			if err != nil {
				// A failed write to stderr has nowhere left to go.
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "terrace: the note is saved, but something after it failed: %s\n", message(err, zone))
			}
			return c.printed(cmd, listview.Note{Code: run.Code(), At: entry.Time, Zone: zone}.Rows)
		},
	}
}

// processCommand is the run's process, which plan, apply and destroy
// launch (4.1.5): hidden, since people never run it. Its arguments are
// launch's, read by launch alone: a sub-path may read as a flag.
func (c commands) processCommand() *cobra.Command {
	return &cobra.Command{
		Use:                launch.ProcessCommand + " <code> <state folder> <origin> <sub-path> <longest plan expiry>",
		Short:              "Run a launched run",
		Hidden:             true,
		DisableFlagParsing: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			o, err := launch.ParseOpening(args)
			if err != nil {
				return usageError{err}
			}
			return c.deps.Process.Run(cmd.Context(), o, launch.LeaseFD)
		},
	}
}

// open opens the records of the repo the command runs in.
func (c commands) open(ctx context.Context) (runs.Repo, error) {
	cwd, err := c.deps.Getwd()
	if err != nil {
		return runs.Repo{}, &cwdError{err: err}
	}
	return c.deps.Records.Open(ctx, cwd)
}

// run opens the kept run code names, in the repo the command runs in.
func (c commands) run(ctx context.Context, code string) (runs.Repo, *record.Run, error) {
	r, err := c.open(ctx)
	if err != nil {
		return runs.Repo{}, nil, err
	}
	run, err := r.Store.Run(seam.Code(code))
	if err != nil {
		return r, nil, within(r, err)
	}
	return r, run, nil
}
