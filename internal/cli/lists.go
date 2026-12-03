package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// Lists gathers what the lists print that no run holds, as lists.Lister
// does.
type Lists interface {
	Outputs(ctx context.Context, in start.SurveyInput) (lists.Listing[terragrunt.UnitOutputs], error)
	Units(ctx context.Context, in start.SurveyInput) (lists.Listing[lists.Unit], error)
	Accounts(ctx context.Context, cwd string, tell progress.Tell) ([]lists.Account, error)
	Estate(ctx context.Context, cwd string) (lists.Estate, error)
	Logins(ctx context.Context, e lists.Estate, tell progress.Tell) ([]lists.Account, error)
}

// emitList writes v where --json is set, and else the list's rows, as
// printed does.
func (c commands) emitList(cmd *cobra.Command, f format, v any, rows func(width int) []ink.Row) error {
	if f.json {
		return writeJSON(cmd.OutOrStdout(), v)
	}
	return c.printed(cmd, rows)
}

// printed prints rows to cmd's stdout once, laid out for where it prints:
// at a terminal's width, in colour, or as plain text at the flow's widest
// where stdout is no terminal (8.2.3). A list prints and exits, so of a
// terminal it asks only its background, for its shade, once its rows are
// gathered, where stdin is the terminal too and it isn't dumb: it reads no
// keys and takes no Ctrl-Z. SIGTERM and SIGHUP end the wait for its answer
// as an interrupt does (Deps.Terminated), the terminal put back. A terminal
// that can't be put back after is the command's error, once the rows are
// printed.
func (c commands) printed(cmd *cobra.Command, rows func(width int) []ink.Row) error {
	ctx, stop := c.terminable(cmd.Context())
	defer stop()
	getenv := c.getenv()
	screen := c.deps.Screen
	tty := c.deps.Terminals.Stdout && screen != nil
	pal := ink.Palette{Depth: ink.DepthOf(getenv, tty)}
	width := flow.MostWidth
	if tty {
		width, _ = screen.Size()
	}
	var asked error
	if pal.Depth != ink.DepthNone {
		var background func() (ink.RGB, bool)
		if tty && c.deps.Terminals.Stdin && getenv("TERM") != "dumb" {
			background = func() (ink.RGB, bool) {
				bg, ok, err := screen.Background(ctx)
				asked = err
				return bg, ok
			}
		}
		pal.Shade = shade(getenv, background)
	}
	if err := flow.NewLines(cmd.OutOrStdout(), pal).Draw(rows(width), nil); err != nil {
		return err
	}
	return asked
}

// surveyed is what ask gives of target, read from the folder the command
// runs in, where a refusal's words are written from, as a start's are,
// and the repo the folder is in. A list starts nothing that should outlive
// terrace, so SIGTERM and SIGHUP end ask's ctx as an interrupt does
// (Deps.Terminated): Terragrunt is stopped, and the read cleans up after
// itself.
func surveyed[T any](ctx context.Context, c commands, target string, ask func(context.Context, start.SurveyInput) (T, error)) (T, runs.Repo, error) {
	cwd, err := c.deps.Getwd()
	if err != nil {
		var none T
		return none, runs.Repo{}, fmt.Errorf("read the current folder: %w", err)
	}
	listCtx, stop := c.terminable(ctx)
	defer stop()
	got, err := ask(listCtx, start.SurveyInput{Cwd: cwd, Target: target})
	r := c.locate(ctx, cwd)
	if err != nil {
		if listCtx.Err() != nil && ctx.Err() == nil {
			err = &signalledError{err: err}
		}
		return got, r, within(r, err)
	}
	return got, r, nil
}

// terminable is ctx, ended too as Deps.Terminated ends it, where it's set.
func (c commands) terminable(ctx context.Context) (context.Context, context.CancelFunc) {
	if c.deps.Terminated == nil {
		return context.WithCancel(ctx)
	}
	return c.deps.Terminated(ctx)
}

// outputCommand prints each unit's outputs (3.1.7): a read, not a run.
func (c commands) outputCommand() *cobra.Command {
	var out format
	cmd := &cobra.Command{
		Use:   "output <target>",
		Short: "Print each unit's outputs",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			read, _, err := surveyed(cmd.Context(), c, args[0], c.deps.Lists.Outputs)
			if err != nil {
				return err
			}
			return c.emitList(cmd, out, c.shapes(cmd.Context(), runs.Repo{}).outputs(read.Units), outputsView(args[0], read).Rows)
		},
	}
	out.bind(cmd)
	return cmd
}

// outputsView is read as output draws it, target as it was given: each
// unit named from the target the read found, as a run's views name its
// units, the folders they all share at the same depth named once on the
// header's right.
func outputsView(target string, read lists.Listing[terragrunt.UnitOutputs]) listview.Outputs {
	paths := make([]unit.Path, len(read.Units))
	for i, u := range read.Units {
		paths[i] = u.Unit
	}
	naming := unit.Names(read.RootName, read.Target, paths)
	view := listview.Outputs{Target: target, Region: strings.Join(naming.Header, "/"), Units: make([]listview.UnitOutputs, len(read.Units))}
	for i, u := range read.Units {
		view.Units[i] = listview.UnitOutputs{Name: naming.Names[i], UnitOutputs: u}
	}
	return view
}

// lsCommand lists the units under a path, the current folder where none is
// given (3.1.17).
func (c commands) lsCommand() *cobra.Command {
	var out format
	cmd := &cobra.Command{
		Use:   "ls [path]",
		Short: "List the units under a path with their tiers, last applies, drift and the runs that hold them",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := "."
			if len(args) > 0 {
				target = args[0]
			}
			listed, r, err := surveyed(cmd.Context(), c, target, c.deps.Lists.Units)
			if err != nil {
				return err
			}
			sh := c.shapes(cmd.Context(), runs.Repo{})
			view := listview.Ls{Repo: c.homed(r.Root), Path: target,
				Tree: listview.Tree{From: listed.Target, RootName: listed.RootName, Units: listed.Units, When: c.when()}}
			return c.emitList(cmd, out, sh.units(listed.Units), view.Rows)
		},
	}
	out.bind(cmd)
	return cmd
}

// accountsCommand lists the repo's accounts with their logins, delete
// sign-ins and write access (3.1.16).
func (c commands) accountsCommand() *cobra.Command {
	var out format
	cmd := &cobra.Command{
		Use:   "accounts",
		Short: "List each account's login, delete sign-in and write-access warning",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			accounts, r, err := surveyed(cmd.Context(), c, "", func(ctx context.Context, in start.SurveyInput) ([]lists.Account, error) {
				return c.deps.Lists.Accounts(ctx, in.Cwd, nil)
			})
			if err != nil {
				return err
			}
			view := listview.Accounts{Repo: c.homed(r.Root), Accounts: make([]listview.Account, len(accounts)), When: c.when()}
			for i, a := range accounts {
				view.Accounts[i] = listview.Account{Account: a}
			}
			return c.emitList(cmd, out, c.shapes(cmd.Context(), runs.Repo{}).accounts(accounts), view.Rows)
		},
	}
	out.bind(cmd)
	return cmd
}

// when is now, as the lists word their times.
func (c commands) when() listview.When {
	now := c.deps.Now()
	return listview.When{Now: now, Zone: now.Location()}
}

// listProfiles words profiles that refuse a list, err, as a read's: output
// reads its units in one Terragrunt call, which can't give them profiles
// that differ.
func listProfiles(err error) (string, bool) {
	r, ok := itself[*lists.RefusedError](err)
	if !ok {
		return "", false
	}
	e, ok := errors.AsType[*config.ProfilesError](r.Err)
	if !ok {
		return "", false
	}
	if len(e.Conflicts) > 0 {
		return "this read takes one Terragrunt call, which can't give its units different profiles: " + strings.Join(profileParts(e), "; "), true
	}
	return "this read can't start: " + strings.Join(profileParts(e), "; "), true
}

// readApart are the reads that read each account's units of a read
// refused, r, for profiles that differ on their own: one of each account's
// folder, but where the account's own units need more than one profile, as
// they do the shared folder of each need's units, as apart's do, and the
// shared folder of the units with no account.
func readApart(e *config.ProfilesError, r *lists.RefusedError, repo runs.Repo) []stepJSON {
	folders := map[account.Name]unit.Path{}
	for _, a := range r.Accounts {
		folders[a.Name] = a.Dir
	}
	var out []stepJSON
	seen := map[unit.Path]bool{}
	for _, c := range e.Conflicts {
		needs := map[account.Name]int{}
		for _, n := range c.Needs {
			needs[n.Account]++
		}
		for _, n := range c.Needs {
			target, ok := folders[n.Account]
			if !ok || n.Account == "" || needs[n.Account] > 1 {
				target = unit.Shared(n.Units)
			}
			if seen[target] {
				continue
			}
			seen[target] = true
			out = append(out, stepJSON{
				Lead:    fmt.Sprintf("%s's units on their own", accountName(n.Account)),
				Command: seam.RunCommand(config.VerbOutput, repo.Target(target), seam.Flags{}),
			})
		}
	}
	return out
}
