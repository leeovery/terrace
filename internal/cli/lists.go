package cli

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// Lists gathers what the lists print that no run holds, as lists.Lister
// does.
type Lists interface {
	Outputs(ctx context.Context, in start.SurveyInput) ([]terragrunt.UnitOutputs, error)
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
// runs in, where a refusal's words are written from, as a start's are. A
// list starts nothing that should outlive terrace, so SIGTERM and SIGHUP
// end ask's ctx as an interrupt does (Deps.Terminated): Terragrunt is
// stopped, and the read cleans up after itself.
func surveyed[T any](ctx context.Context, c commands, target string, ask func(context.Context, start.SurveyInput) (T, error)) (T, error) {
	cwd, err := c.deps.Getwd()
	if err != nil {
		var none T
		return none, fmt.Errorf("read the current folder: %w", err)
	}
	listCtx, stop := c.terminable(ctx)
	defer stop()
	got, err := ask(listCtx, start.SurveyInput{Cwd: cwd, Target: target})
	if err != nil {
		if listCtx.Err() != nil && ctx.Err() == nil {
			err = &signalledError{err: err}
		}
		return got, within(c.locate(ctx, cwd), err)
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
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			reads, err := surveyed(cmd.Context(), c, args[0], c.deps.Lists.Outputs)
			if err != nil {
				return err
			}
			return out.emitList(cmd, c.shapes(cmd.Context(), runs.Repo{}).outputs(reads), outputLines(reads))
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
			units, err := surveyed(cmd.Context(), c, target, c.deps.Lists.Units)
			if err != nil {
				return err
			}
			sh := c.shapes(cmd.Context(), runs.Repo{})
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
			accounts, err := surveyed(cmd.Context(), c, "", func(ctx context.Context, in start.SurveyInput) ([]lists.Account, error) {
				return c.deps.Lists.Accounts(ctx, in.Cwd)
			})
			if err != nil {
				return err
			}
			sh := c.shapes(cmd.Context(), runs.Repo{})
			return out.emitList(cmd, sh.accounts(accounts), sh.accountLines(accounts))
		},
	}
	out.bind(cmd)
	return cmd
}

// outputLines are reads' plain lines, until the lists' views come (13.5.1):
// a line for each output, a sensitive one without its value, and one for
// each unit with none, left out, or whose read failed.
func outputLines(reads []terragrunt.UnitOutputs) []string {
	var lines []string
	for _, r := range reads {
		switch {
		case r.Err != nil:
			lines = append(lines, fmt.Sprintf("%s · %s", r.Unit, unreadableWords(r.Err)))
		case r.Status != terragrunt.StatusSucceeded:
			lines = append(lines, fmt.Sprintf("%s · %s", r.Unit, resultWords(r.Result)))
		case len(r.Outputs) == 0:
			lines = append(lines, fmt.Sprintf("%s · no outputs", r.Unit))
		}
		for _, out := range r.Outputs {
			lines = append(lines, fmt.Sprintf("%s · %s", r.Unit, outputWords(out)))
		}
	}
	return lines
}

// resultWords are a read that didn't succeed: its result, why, and what
// Terragrunt said of it.
func resultWords(r terragrunt.Result) string {
	words := string(r.Status)
	if r.Reason != "" {
		words += ", " + string(r.Reason)
	}
	if said := strings.TrimSpace(r.Cause); said != "" {
		words += ": " + strings.Join(strings.Fields(said), " ")
	}
	return words
}

// unreadableWords are why err, a read that succeeded, holds no outputs.
func unreadableWords(err error) string {
	switch {
	case errors.Is(err, terragrunt.ErrCutOutputs):
		return "its outputs couldn't be read whole: Terragrunt's log cut a character in them"
	case errors.Is(err, terragrunt.ErrNoOutputsPrinted):
		return "its output command printed nothing"
	}
	return "its outputs printed JSON terrace can't read"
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
			parts = append(parts, holdingWords(h))
		}
		if x := u.Excluded; x != nil {
			parts = append(parts, fmt.Sprintf("left out of %s: %s", x.Run, x.Reason))
		}
		lines[i] = strings.Join(parts, " · ")
	}
	return lines
}

// accountLines are accounts' plain lines: each account, then each of its
// profiles' login and write-access check, then its delete sign-ins.
func (sh shapes) accountLines(accounts []lists.Account) []string {
	lines := make([]string, len(accounts))
	for i, a := range accounts {
		parts := []string{accountOf(a)}
		for _, p := range a.Profiles {
			parts = append(parts, sh.profileWords(p))
		}
		for _, d := range a.DeleteSignins {
			parts = append(parts, deleteSigninWords(d))
		}
		lines[i] = strings.Join(parts, " · ")
	}
	return lines
}

// holdingWords are a run that holds a unit: where it stands, or that its
// record can't be read, as line words a run.
func holdingWords(h runs.Holding) string {
	if h.Unreadable != nil {
		return fmt.Sprintf("held by %s, unreadable", h.Run)
	}
	return fmt.Sprintf("held by %s, %s", h.Run, h.State)
}

// accountOf names a: by its name and ID, or without the guard, its ID
// alone, or a word for the environment's credentials.
func accountOf(a lists.Account) string {
	name := string(a.Name)
	if name == "" && len(a.Profiles) == 1 {
		name = profileName(a.Profiles[0].Profile)
	}
	if a.ID != "" {
		name += " " + string(a.ID)
	}
	return name
}

func profileName(p config.ProfileName) string {
	if p == "" {
		return "the environment's credentials"
	}
	return string(p)
}

// profileWords are p's login and write-access check, named by the profile
// and the phases it's for: the check unworded where the login couldn't be
// told, which says why.
func (sh shapes) profileWords(p lists.Profile) string {
	phases := make([]string, len(p.Phases))
	for i, ph := range p.Phases {
		phases[i] = string(ph)
	}
	words := fmt.Sprintf("%s (%s) %s", profileName(p.Profile), strings.Join(phases, ", "), sh.loginWords(p.Login))
	if w := writeWords(p.Write); w != "" && p.Login.Unchecked.Reason == "" {
		words += "; " + w
	}
	return words
}

func (sh shapes) loginWords(l lists.Login) string {
	switch {
	case l.Unchecked.Reason == lists.UncheckedEnvironmentEmpty:
		return "the environment holds no credentials; the estate's config chooses its own"
	case l.Unchecked.Reason != "":
		return uncheckedWords("can't check the login", l.Unchecked)
	case l.SignedIn && l.Reaches != "":
		return "signed in to account " + string(l.Reaches) + ", not this one"
	case l.SignedIn && !l.Until.IsZero():
		return "signed in until " + sh.at(l.Until).Format(timeLayout)
	case l.SignedIn:
		return "signed in"
	case l.Command != "":
		return "signed out; to sign in: " + l.Command
	}
	return "signed out"
}

func deleteSigninWords(d lists.DeleteSignin) string {
	if d.SetUp {
		return fmt.Sprintf("delete sign-in %s set up", d.Profile)
	}
	return fmt.Sprintf("delete sign-in %s not set up", d.Profile)
}

// writeWords are the write-access check's answer, none where it wasn't
// asked for want of a gate, or for credentials whose login says why.
func writeWords(w lists.Write) string {
	switch {
	case w.CanDelete == cloud.CanDeleteYes:
		return "▲ these everyday credentials can delete here, so the agent could delete without your sign-in"
	case w.CanDelete == cloud.CanDeleteNo:
		return "they can't delete"
	case slices.Contains([]lists.UncheckedReason{lists.UncheckedNoGate, lists.UncheckedSignedOut, lists.UncheckedAccountMismatch}, w.Unchecked.Reason):
		return ""
	}
	return uncheckedWords("can't check whether they can delete", w.Unchecked)
}

// uncheckedWords are what couldn't be checked, lead, and why, u.
func uncheckedWords(lead string, u lists.Unchecked) string {
	words := lead + ": " + string(u.Reason)
	if u.Detail != "" {
		words += " (" + u.Detail + ")"
	}
	return words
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
