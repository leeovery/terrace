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
	"github.com/leeovery/terrace/internal/shellword"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/unit"
)

// jsonFlag is the flag that has a command print one JSON document (3.2.5).
const jsonFlag = "json"

// commands builds terrace's commands over deps.
type commands struct {
	deps Deps
}

func (c commands) shapes() shapes { return shapes{zone: c.deps.Now().Location()} }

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

// startCommand is plan, apply or destroy: it starts the run detached and
// returns it at once, its code given (3.3.4, 4.1.5).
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
			st, err := c.launch(cmd.Context(), start.Input{Verb: verb, Target: args[0], Flags: flags})
			if err != nil {
				return err
			}
			return out.emit(cmd, c.shapes().full(st), line(st))
		},
	}
	cmd.Flags().BoolVar(&flags.WithDeps, "with-deps", false, "take the units the target depends on too")
	cmd.Flags().BoolVar(&flags.Local, "local", false, "take modules from the local checkouts terrace.hcl maps")
	cmd.Flags().BoolVar(&flags.Affected, "affected", false, "take only the units changed between main and this branch")
	out.bind(cmd)
	return cmd
}

// launch starts the run in, from the folder the command runs in, as whoever
// runs the command.
func (c commands) launch(ctx context.Context, in start.Input) (record.RunState, error) {
	cwd, err := c.deps.Getwd()
	if err != nil {
		return record.RunState{}, fmt.Errorf("read the current folder: %w", err)
	}
	in.Cwd, in.By = cwd, c.deps.Terminals.by()
	st, err := c.deps.Launcher.Launch(ctx, in)
	if err != nil {
		return record.RunState{}, &startError{err: err, in: in}
	}
	return st, nil
}

// waitCommand blocks until the run ends or waits for a person (9.2).
func (c commands) waitCommand() *cobra.Command {
	var out format
	cmd := &cobra.Command{
		Use:   "wait <code>",
		Short: "Wait until a run ends or needs approval",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			run, err := c.run(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			st, err := runs.Wait(cmd.Context(), run)
			if err != nil {
				return err
			}
			if err := out.emit(cmd, c.shapes().full(st), line(st)); err != nil {
				return err
			}
			return exit(endStatus(st))
		},
	}
	out.bind(cmd)
	return cmd
}

// cancelCommand cancels a run and waits for its close (4.8.2, 3.1.15).
func (c commands) cancelCommand() *cobra.Command {
	var out format
	cmd := &cobra.Command{
		Use:   "cancel <code>",
		Short: "Cancel a run, wait while its running units finish, then print its close",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			run, err := c.run(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			st, err := runs.Cancel(cmd.Context(), run, c.deps.Terminals.by())
			if err != nil {
				return err
			}
			if err := out.emit(cmd, c.shapes().full(st), line(st)); err != nil {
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
// log (7.6).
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
					next: []stepJSON{{Lead: "the whole log", Command: shellword.Join("terrace", "show", args[0], "--log")}},
				}
			}
			run, err := c.run(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if log {
				return copyLog(cmd.OutOrStdout(), run)
			}
			st, err := run.State(cmd.Context())
			if err != nil {
				return err
			}
			v, err := c.shown(st, run, args[1:])
			if err != nil {
				return err
			}
			return out.emit(cmd, v, line(st))
		},
	}
	out.bind(cmd)
	cmd.Flags().BoolVar(&log, "log", false, "print the tools' own output, verbatim")
	return cmd
}

// shown is what show gives of the run in st for args: the run, a unit of
// it, or one resource, in the unit args names first where they name two
// (7.6.7).
func (c commands) shown(st record.RunState, run *record.Run, args []string) (any, error) {
	sh := c.shapes()
	if len(args) == 0 {
		return sh.full(st), nil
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
		r, err := runs.FindResource(run, st, unit.Path{}, args[0])
		if err != nil {
			return nil, err
		}
		return sh.resource(st.Code, r), nil
	case !isUnit:
		return nil, &runs.NoSuchError{Code: st.Code, Address: args[0]}
	}
	r, err := runs.FindResource(run, st, u.Path, args[1])
	if err != nil {
		return nil, err
	}
	return sh.resource(st.Code, r), nil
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
			store, err := c.store(cmd.Context())
			if err != nil {
				return err
			}
			today, err := runs.Today(cmd.Context(), store, c.deps.Now())
			if err != nil {
				return err
			}
			sh := c.shapes()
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
			run, err := c.run(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			entry, _, err := run.Append(cmd.Context(), seam.NoteAttached{Text: text})
			if err != nil {
				return err
			}
			at := entry.Time.In(c.deps.Now().Location()).Format("15:04")
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "✓ note attached to %s at %s · it shows in watch and at approval\n", run.Code(), at)
			return err
		},
	}
}

// approveCommand approves nothing until the terminal question and the
// agent's hook come (13.2.4): with no terminal, it's 5.4.5's refusal.
func (c commands) approveCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "approve <code>",
		Short: "Approve a run that waits for approval",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := c.run(cmd.Context(), args[0]); err != nil {
				return err
			}
			if c.deps.Terminals.canAsk() {
				return usageError{errors.New("this terrace can't ask its question yet: nothing is approved")}
			}
			return &stepsError{
				err:  setupError{},
				next: []stepJSON{{Lead: "set this repo up for the agent", Command: "terrace setup"}},
			}
		},
	}
}

// processCommand is the run's process, which plan, apply and destroy
// launch (4.1.5): hidden, since people never run it.
func (c commands) processCommand() *cobra.Command {
	return &cobra.Command{
		Use:    launch.ProcessCommand + " <code> <state folder> <origin> <sub-path> <longest plan expiry>",
		Short:  "Run a launched run",
		Hidden: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			o, err := launch.ParseOpening(args)
			if err != nil {
				return usageError{err}
			}
			return c.deps.Process.Run(cmd.Context(), o, launch.LeaseFD)
		},
	}
}

// store opens the records of the repo the command runs in.
func (c commands) store(ctx context.Context) (*record.Store, error) {
	cwd, err := c.deps.Getwd()
	if err != nil {
		return nil, fmt.Errorf("read the current folder: %w", err)
	}
	return c.deps.Records.Store(ctx, cwd)
}

// run opens the kept run code names, in the repo the command runs in.
func (c commands) run(ctx context.Context, code string) (*record.Run, error) {
	store, err := c.store(ctx)
	if err != nil {
		return nil, err
	}
	return store.Run(seam.Code(code))
}
