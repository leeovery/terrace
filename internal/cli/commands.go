package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/unit"
)

// jsonFlag is the flag that has a command print one JSON document (3.2.5).
const jsonFlag = "json"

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
// (4.1.6, 3.3.1).
func (c commands) startCommand(verb config.Verb, short string) *cobra.Command {
	var (
		flags seam.Flags
		out   format
	)
	cmd := &cobra.Command{
		Use:   string(verb) + " <target>",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, st, err := c.launch(cmd.Context(), start.Input{Verb: verb, Target: args[0], Flags: flags})
			if err != nil {
				return err
			}
			if out.json {
				return writeJSON(cmd.OutOrStdout(), c.shapes(cmd.Context(), r).full(st))
			}
			r, run, err := c.run(cmd.Context(), string(st.Code))
			if err != nil {
				return err
			}
			return c.view(cmd, r, run)
		},
	}
	cmd.Flags().BoolVar(&flags.WithDeps, "with-deps", false, "take the units the target depends on too")
	cmd.Flags().BoolVar(&flags.Local, "local", false, "take modules from the local checkouts terrace.hcl maps")
	cmd.Flags().BoolVar(&flags.Affected, "affected", false, "take only the units changed between the default branch and this branch")
	out.bind(cmd)
	return cmd
}

// launch starts the run in, from the folder the command runs in, as whoever
// runs the command, and is the repo it started in, where its words are
// written from.
func (c commands) launch(ctx context.Context, in start.Input) (runs.Repo, record.RunState, error) {
	cwd, err := c.deps.Getwd()
	if err != nil {
		return runs.Repo{}, record.RunState{}, fmt.Errorf("read the current folder: %w", err)
	}
	in.Cwd, in.By = cwd, c.deps.Terminals.by()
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
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, run, err := c.run(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			st, err := runs.Wait(cmd.Context(), run)
			if err != nil {
				return within(r, err)
			}
			if err := out.emit(cmd, c.shapes(cmd.Context(), r).full(st), line(st)); err != nil {
				return err
			}
			return exit(endStatus(st))
		},
	}
	out.bind(cmd)
	return cmd
}

// cancelCommand cancels a run and waits for its close (4.8.2, 3.1.15): it
// did what it was asked where the run closes cancelled (3.5.1).
func (c commands) cancelCommand() *cobra.Command {
	var out format
	cmd := &cobra.Command{
		Use:   "cancel <code>",
		Short: "Cancel a run, wait while its running units finish, then print its close",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, run, err := c.run(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			st, err := runs.Cancel(cmd.Context(), run, c.deps.Terminals.by())
			if err != nil {
				return within(r, err)
			}
			if err := out.emit(cmd, c.shapes(cmd.Context(), r).full(st), line(st)); err != nil {
				return err
			}
			if st.State == seam.StateCancelled {
				return nil
			}
			return exit(endStatus(st))
		},
	}
	out.bind(cmd)
	return cmd
}

// showCommand gives a run, a unit's changes, one resource in full, or the
// log (7.6). Of a run whose record it can't read in full, it gives what it
// can, and exits 1, saying why on stderr without --json, where the run
// it gives says why with it.
func (c commands) showCommand() *cobra.Command {
	var (
		out format
		log bool
	)
	cmd := &cobra.Command{
		Use:   "show <code> [unit | address] [address]",
		Short: "Show a run, a unit's changes, one resource in full, or the log",
		Args:  cobra.RangeArgs(1, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			if out.json && log {
				return &stepsError{
					err:  usageError{errors.New("--json never carries the log")},
					next: []stepJSON{{Lead: "the whole log", Command: seam.StepCommand(seam.StepKindLog, seam.RunStarted{Code: seam.Code(args[0])}, "")}},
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
			v, err := c.shown(cmd.Context(), r, st, run, args[1:])
			if err != nil {
				return within(r, err)
			}
			if err := out.emit(cmd, v, line(st)); err != nil {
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

// shown is what show gives of the run in st for args: the run, a unit of
// it, or one resource, in the unit args names first where they name two
// (7.6.7). Of a run whose record it can't read in full, it gives the run
// alone.
func (c commands) shown(ctx context.Context, r runs.Repo, st record.RunState, run *record.Run, args []string) (any, error) {
	sh := c.shapes(ctx, r)
	switch {
	case len(args) == 0:
		return sh.full(st), nil
	case st.Unreadable != nil:
		return nil, st.Unreadable
	}
	u, isUnit := runs.FindUnit(st, args[0])
	switch {
	case len(args) == 1 && isUnit:
		p, err := runs.PlanOf(run, u)
		if err != nil {
			return nil, err
		}
		return sh.unit(st.Code, p), nil
	case len(args) == 1:
		found, err := runs.FindResource(run, st, unit.Path{}, args[0])
		if err != nil {
			return nil, err
		}
		return sh.resource(st.Code, found), nil
	case !isUnit:
		return nil, usageError{fmt.Errorf("%q is no unit of run %s: before an address, only a unit fits", args[0], st.Code)}
	}
	found, err := runs.FindResource(run, st, u.Path, args[1])
	if err != nil {
		return nil, err
	}
	return sh.resource(st.Code, found), nil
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
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, err := c.open(cmd.Context())
			if err != nil {
				return err
			}
			today, err := runs.Today(cmd.Context(), r.Store, c.deps.Now())
			if err != nil {
				return within(r, err)
			}
			sh := c.shapes(cmd.Context(), r)
			doc := runsJSON{Runs: make([]runJSON, len(today))}
			lines := make([]string, len(today))
			for i, st := range today {
				doc.Runs[i], lines[i] = sh.run(st), line(st)
			}
			if !out.json && len(lines) == 0 {
				return nil
			}
			return out.emit(cmd, doc, strings.Join(lines, "\n"))
		},
	}
	out.bind(cmd)
	return cmd
}

// noteCommand attaches the agent's read to a run (9.3).
func (c commands) noteCommand() *cobra.Command {
	return &cobra.Command{
		Use:   `note <code> "<text>"`,
		Short: "Attach the agent's read to a run",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			text := strings.TrimSpace(args[1])
			if text == "" {
				return usageError{errors.New("a note needs its text")}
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
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "terrace: the note is attached, but the record reported a failure beside it: %s\n", message(err, zone))
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "✓ note attached to %s at %s · it shows in watch and at approval\n", run.Code(), entry.Time.In(zone).Format(clockLayout))
			return err
		},
	}
}

// approveCommand, run by the person in a terminal, prints the run's
// summary under its own header and asks its question, then ends on how to
// follow the run once it's approved (5.4.1): a run that isn't waiting for
// the click, or holding a plan's offer, approves nothing (5.4.6). With no
// terminal, it's the agent's, which this terrace doesn't have yet
// (13.2.4). It looks the run up first, so a code no run has is refused as
// such.
func (c commands) approveCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "approve <code>",
		Short: "Approve a run that waits for approval",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, run, err := c.run(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if !c.deps.Terminals.Stdin || !c.deps.Terminals.Stdout || c.deps.Screen == nil {
				return notBuiltError{}
			}
			st, err := runs.State(cmd.Context(), run)
			if err != nil {
				return within(r, err)
			}
			if !asking(st) {
				return within(r, &record.NotWaitingError{Run: st})
			}
			return c.viewAs(cmd, r, run, viewing{from: st.Summary.Round, approving: true, via: seam.ViaApprove})
		},
	}
}

// asking reports whether the run in st puts a question a person can
// answer now: the click, or a plan's offer, with its summary in.
func asking(st record.RunState) bool {
	return (st.State == seam.StateWaiting || st.State == seam.StatePlanned) && st.Answer == nil && st.Held == nil &&
		st.Summary != nil && st.Summary.Round == st.Question.Round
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
		return runs.Repo{}, fmt.Errorf("read the current folder: %w", err)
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
