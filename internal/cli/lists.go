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
// where stdout is no terminal (8.2.3). Of a terminal it asks only its
// background, as listPalette does: it reads no keys and takes no Ctrl-Z.
// A terminal that can't be put back after is the command's error, once
// the rows are printed.
func (c commands) printed(cmd *cobra.Command, rows func(width int) []ink.Row) error {
	ctx, stop := c.terminable(cmd.Context())
	defer stop()
	pal, asked := c.listPalette(ctx)
	width := flow.MostWidth
	if c.deps.Terminals.Stdout && c.deps.Screen != nil {
		width, _ = c.deps.Screen.Size()
	}
	if err := flow.NewLines(cmd.OutOrStdout(), pal).Draw(rows(width), nil); err != nil {
		return err
	}
	return asked
}

// listPalette is the colours a list prints in: in a terminal, its shade
// as its background answers, asked alone where stdin is the terminal too
// and it isn't dumb, the keys read only for the answer; and the error of
// putting the terminal back after, where it was asked. SIGTERM and SIGHUP
// end the wait for its answer as an interrupt does, as they end ctx
// (Deps.Terminated).
func (c commands) listPalette(ctx context.Context) (ink.Palette, error) {
	getenv := c.getenv()
	tty := c.deps.Terminals.Stdout && c.deps.Screen != nil
	pal := ink.Palette{Depth: ink.DepthOf(getenv, tty)}
	if pal.Depth == ink.DepthNone {
		return pal, nil
	}
	var (
		background func() (ink.RGB, bool)
		asked      error
	)
	if tty && c.deps.Terminals.Stdin && getenv("TERM") != "dumb" {
		background = func() (ink.RGB, bool) {
			bg, ok, err := c.deps.Screen.Background(ctx)
			asked = err
			return bg, ok
		}
	}
	pal.Shade = shade(getenv, background)
	return pal, asked
}

// here is the folder the command runs in, where a refusal's words are
// written from, as a start's are, and the repo it's in.
func (c commands) here(ctx context.Context) (string, runs.Repo, error) {
	cwd, err := c.deps.Getwd()
	if err != nil {
		return "", runs.Repo{}, fmt.Errorf("couldn't read the folder you're in: %w", err)
	}
	return cwd, c.locate(ctx, cwd), nil
}

// surveyed is what ask gives of in, a survey from a folder in r. A list
// starts nothing that should outlive terrace, so SIGTERM and SIGHUP end
// ask's ctx as an interrupt does (Deps.Terminated): Terragrunt is
// stopped, and the read cleans up after itself.
func surveyed[T any](ctx context.Context, c commands, r runs.Repo, in start.SurveyInput, ask func(context.Context, start.SurveyInput) (T, error)) (T, error) {
	listCtx, stop := c.terminable(ctx)
	defer stop()
	got, err := ask(listCtx, in)
	if err != nil {
		if listCtx.Err() != nil && ctx.Err() == nil {
			err = &signalledError{err: err}
		}
		return got, within(r, err)
	}
	return got, nil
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
		Args:  takes(1, 1, "needs a target, the folder of units whose outputs to read", "takes one target"),
		RunE: func(cmd *cobra.Command, args []string) error {
			cwd, r, err := c.here(cmd.Context())
			if err != nil {
				return err
			}
			shown := showing{head: listview.Outputs{Target: args[0]}.Head, words: outputDoing, logins: []config.Verb{config.VerbOutput}}
			return c.gathered(cmd, out, shown, func(ctx context.Context, tell progress.Tell) (page, error) {
				read, err := surveyed(ctx, c, r, start.SurveyInput{Cwd: cwd, Target: args[0], Tell: tell}, c.deps.Lists.Outputs)
				if err != nil {
					return page{}, err
				}
				return page{json: c.shapes(ctx, runs.Repo{}).outputs(read.Units), rows: outputsView(args[0], read).Rows}, nil
			})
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
		Args:  takes(0, 1, "", "takes at most a path, the folder of units to list"),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := "."
			if len(args) > 0 {
				target = args[0]
			}
			cwd, r, err := c.here(cmd.Context())
			if err != nil {
				return err
			}
			view := listview.Ls{Repo: c.homed(r.Root), Path: target}
			return c.gathered(cmd, out, showing{head: view.Head, words: lsDoing}, func(ctx context.Context, tell progress.Tell) (page, error) {
				listed, err := surveyed(ctx, c, r, start.SurveyInput{Cwd: cwd, Target: target, Tell: tell}, c.deps.Lists.Units)
				if err != nil {
					return page{}, err
				}
				view.Tree = listview.Tree{From: listed.Target, RootName: listed.RootName, Units: listed.Units, When: c.when()}
				return page{json: c.shapes(ctx, runs.Repo{}).units(listed.Units), rows: view.Rows}, nil
			})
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
		Short: "Show each AWS account: whether you're logged in, its delete sign-in, and whether your everyday login can delete",
		Args:  takes(0, 0, "", "takes no arguments"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			cwd, r, err := c.here(cmd.Context())
			if err != nil {
				return err
			}
			view := listview.Accounts{Repo: c.homed(r.Root)}
			return c.gathered(cmd, out, showing{head: view.Head, words: accountsDoing, logins: everyday}, func(ctx context.Context, tell progress.Tell) (page, error) {
				accounts, err := surveyed(ctx, c, r, start.SurveyInput{Cwd: cwd, Tell: tell}, func(ctx context.Context, in start.SurveyInput) ([]lists.Account, error) {
					return c.deps.Lists.Accounts(ctx, in.Cwd, in.Tell)
				})
				if err != nil {
					return page{}, err
				}
				view.Accounts, view.When = make([]listview.Account, len(accounts)), c.when()
				for i, a := range accounts {
					view.Accounts[i] = listview.Account{Account: a}
				}
				return page{json: c.shapes(ctx, runs.Repo{}).accounts(accounts), rows: view.Rows}, nil
			})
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
func listProfiles(err error, _ voice) (said, bool) {
	r, ok := itself[*lists.RefusedError](err)
	if !ok {
		return said{}, false
	}
	e, ok := errors.AsType[*config.ProfilesError](r.Err)
	if !ok {
		return said{}, false
	}
	if len(e.Conflicts) == 0 {
		return said{lead: "terrace output can't start: " + strings.Join(profileParts(e, "its units"), "; ")}, true
	}
	var needs []config.ProfileNeed
	for _, c := range e.Conflicts {
		needs = append(needs, c.Needs...)
	}
	differ := fmt.Sprintf("terrace output reads all its units under one profile, and these need different ones (%s): read each account's on its own",
		needsWords(needs, "uses"))
	return said{lead: strings.Join(append([]string{differ}, unmadeProfiles(e)...), "; ")}, true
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
				Lead:    aloneLead(config.VerbOutput, n.Account),
				Command: seam.RunCommand(config.VerbOutput, repo.Target(target), seam.Flags{}),
			})
		}
	}
	return out
}
