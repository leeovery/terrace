package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
)

// Lists gathers what the lists print that no run holds, as lists.Lister
// does.
type Lists interface {
	Outputs(ctx context.Context, in start.SurveyInput) (lists.Outputs, error)
	Units(ctx context.Context, in start.SurveyInput) ([]lists.Unit, error)
	Accounts(ctx context.Context, cwd string) ([]lists.Account, error)
}

// emitList writes v, or lines, a line each, to cmd's stdout: nothing where
// there are none.
func (f format) emitList(cmd *cobra.Command, v any, lines []string) error {
	if f.json {
		return writeJSON(cmd.OutOrStdout(), v)
	}
	for _, l := range lines {
		if _, err := fmt.Fprintln(cmd.OutOrStdout(), l); err != nil {
			return err
		}
	}
	return nil
}

// surveyed is what ask gives of target, read from the folder the command
// runs in, where a refusal's words are written from, as a start's are.
func surveyed[T any](ctx context.Context, c commands, target string, ask func(start.SurveyInput) (T, error)) (T, error) {
	cwd, err := c.deps.Getwd()
	if err != nil {
		var none T
		return none, fmt.Errorf("read the current folder: %w", err)
	}
	got, err := ask(start.SurveyInput{Cwd: cwd, Target: target})
	if err != nil {
		return got, within(c.locate(ctx, cwd), err)
	}
	return got, nil
}

// outputCommand prints each unit's outputs (3.1.7): a read, not a run.
func (c commands) outputCommand() *cobra.Command {
	var out format
	cmd := &cobra.Command{
		Use:   "output <target>",
		Short: "Print each unit's outputs",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			o, err := surveyed(cmd.Context(), c, args[0], func(in start.SurveyInput) (lists.Outputs, error) {
				return c.deps.Lists.Outputs(cmd.Context(), in)
			})
			if err != nil {
				return err
			}
			return out.emitList(cmd, c.shapes(runs.Repo{}).outputs(o), outputLines(o))
		},
	}
	out.bind(cmd)
	return cmd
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
			units, err := surveyed(cmd.Context(), c, target, func(in start.SurveyInput) ([]lists.Unit, error) {
				return c.deps.Lists.Units(cmd.Context(), in)
			})
			if err != nil {
				return err
			}
			sh := c.shapes(runs.Repo{})
			return out.emitList(cmd, sh.units(units), sh.unitLines(units))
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
			accounts, err := surveyed(cmd.Context(), c, "", func(in start.SurveyInput) ([]lists.Account, error) {
				return c.deps.Lists.Accounts(cmd.Context(), in.Cwd)
			})
			if err != nil {
				return err
			}
			sh := c.shapes(runs.Repo{})
			return out.emitList(cmd, sh.accounts(accounts), sh.accountLines(accounts))
		},
	}
	out.bind(cmd)
	return cmd
}

// outputLines are o's plain lines, until the lists' views come (13.5.1): a
// line for each output, a sensitive one without its value, and one for
// each unit with none or left out.
func outputLines(o lists.Outputs) []string {
	var lines []string
	for _, u := range o.Units {
		if len(u.Outputs) == 0 {
			lines = append(lines, fmt.Sprintf("%s · no outputs", u.Unit))
		}
		for _, out := range u.Outputs {
			lines = append(lines, fmt.Sprintf("%s · %s", u.Unit, outputWords(out)))
		}
	}
	for _, u := range o.Excluded {
		lines = append(lines, fmt.Sprintf("%s · excluded", u))
	}
	return lines
}

func outputWords(o terragrunt.Output) string {
	if o.Sensitive {
		return o.Name + " (sensitive)"
	}
	v := slices.Clone(o.Value)
	_ = v.Compact() // it's JSON as OpenTofu wrote it; where it can't compact, it prints as written
	return fmt.Sprintf("%s = %s", o.Name, v)
}

// unitLines are units' plain lines: each unit and its tier, then what of
// its last apply, drift, runs and exclusion there is.
func (sh shapes) unitLines(units []lists.Unit) []string {
	lines := make([]string, len(units))
	for i, u := range units {
		parts := []string{u.Path.String(), string(u.Tier)}
		if a := u.LastApply; a != nil {
			parts = append(parts, fmt.Sprintf("applied %s by %s, %s", sh.at(a.At).Format(timeLayout), a.Run, a.State))
		}
		if d := u.Drift; d != nil {
			parts = append(parts, fmt.Sprintf("▲ drift: %s, found by %s", strings.Join(d.Resources, ", "), d.Run))
		}
		for _, h := range u.Holding {
			parts = append(parts, fmt.Sprintf("in %s, %s", h.Run, h.State))
		}
		if u.Excluded {
			parts = append(parts, "excluded")
		}
		lines[i] = strings.Join(parts, " · ")
	}
	return lines
}

// accountLines are accounts' plain lines: each account, its login, its
// delete sign-in, and the write-access check's answer.
func (sh shapes) accountLines(accounts []lists.Account) []string {
	lines := make([]string, len(accounts))
	for i, a := range accounts {
		parts := []string{accountOf(a), sh.loginWords(a.Login)}
		if d := a.DeleteSignin; d != nil {
			parts = append(parts, deleteSigninWords(d))
		}
		if w := writeWords(a.Write); w != "" {
			parts = append(parts, w)
		}
		lines[i] = strings.Join(parts, " · ")
	}
	return lines
}

// accountOf names a: by its name and ID, or without the guard, its profile.
func accountOf(a lists.Account) string {
	name := string(a.Name)
	if name == "" {
		name = string(a.Profile)
	}
	if name == "" {
		name = "the environment's credentials"
	}
	if a.ID != "" {
		name += " " + string(a.ID)
	}
	return name
}

func (sh shapes) loginWords(l lists.Login) string {
	switch {
	case l.SignedIn && !l.Until.IsZero():
		return "signed in until " + sh.at(l.Until).Format(timeLayout)
	case l.SignedIn:
		return "signed in"
	case l.Command != "":
		return "signed out; to sign in: " + l.Command
	}
	return "signed out"
}

func deleteSigninWords(d *lists.DeleteSignin) string {
	if d.SetUp {
		return fmt.Sprintf("delete sign-in %s set up", d.Profile)
	}
	return fmt.Sprintf("delete sign-in %s not set up", d.Profile)
}

// writeWords are the write-access check's answer, none where it wasn't
// asked for want of a gate.
func writeWords(w lists.Write) string {
	switch {
	case w.CanDelete == cloud.CanDeleteYes:
		return "▲ your everyday credentials can delete here, so the agent could delete without your sign-in"
	case w.CanDelete == cloud.CanDeleteNo:
		return "everyday credentials can't delete"
	case w.Unchecked.Reason == lists.UncheckedNoGate:
		return ""
	}
	return "can't check whether your everyday credentials can delete: " + string(w.Unchecked.Reason)
}
