// Package cli holds terrace's commands: each parses its command line, calls
// one operation, and writes the result.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/errkind"
)

// Deps is what the commands need, built once by run.
type Deps struct {
	Version string
}

// NewRootCommand builds the command tree.
func NewRootCommand(deps Deps) *cobra.Command {
	root := &cobra.Command{
		Use:               "terrace",
		Short:             "Shared live runs over Terragrunt, with tiered policy and a human approval gate",
		Args:              versionFirst(deps.Version),
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
		// Execute's one renderer prints every error, so cobra prints none,
		// and no usage, which would bury the error under it.
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	root.Flags().BoolP("version", "v", false, "version for terrace")
	root.SetHelpCommand(helpCommand())
	return root
}

// errVersionShown ends a run that printed the version, before any hook runs;
// Execute reads it as success.
var errVersionShown = errors.New("the version is shown")

// versionFirst checks the root's arguments, then prints the version for
// --version and ends the run with errVersionShown. It's terrace's own, not
// cobra's, which prints the version before it checks the arguments; and
// cobra checks arguments before any hook, so a hook that fails can't stop
// it.
func versionFirst(version string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if err := cobra.NoArgs(cmd, args); err != nil {
			return err
		}
		if asked, _ := cmd.Flags().GetBool("version"); !asked {
			return nil
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "terrace %s\n", version); err != nil {
			return err
		}
		return errVersionShown
	}
}

// helpCommand is help for a command, refusing a topic that's none. It
// completes as cobra's own does.
func helpCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "help [command]",
		Short: "Help about any command",
		Long: "Help provides help for any command in the application.\n" +
			"Simply type terrace help [path to command] for full details.",
		ValidArgsFunction: completeCommands,
		RunE: func(c *cobra.Command, args []string) error {
			cmd, rest, err := c.Root().Find(args)
			if err != nil {
				return usageError{err}
			}
			if len(rest) > 0 {
				return usageError{fmt.Errorf("unknown help topic %q", strings.Join(args, " "))}
			}
			cmd.InitDefaultHelpFlag() // cobra adds it only to the command it runs
			return cmd.Help()
		},
	}
}

// completeCommands completes help's argument with the commands below the
// ones already given, as cobra's own help does.
func completeCommands(c *cobra.Command, args []string, toComplete string) ([]cobra.Completion, cobra.ShellCompDirective) {
	cmd, _, err := c.Root().Find(args)
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	var completions []cobra.Completion
	for _, sub := range cmd.Commands() {
		if (sub.IsAvailableCommand() || sub == c) && strings.HasPrefix(sub.Name(), toComplete) {
			completions = append(completions, cobra.CompletionWithDesc(sub.Name(), sub.Short))
		}
	}
	return completions, cobra.ShellCompDirectiveNoFileComp
}

// usageError is a command line terrace can't act on.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

// Kind is errkind.KindUsage.
func (usageError) Kind() errkind.Kind { return errkind.KindUsage }

// markUsage makes every check cobra makes of a command line, in c and every
// command below it, a usageError: its flags, its arguments, its required
// flags and its flag groups. cobra checks the last two after the hooks, and
// a hook that fails would hide them, so each command's Args, which cobra
// calls before any hook, checks them first.
func markUsage(c *cobra.Command) {
	c.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageError{err} })
	args := c.Args
	if args == nil {
		args = cobra.ArbitraryArgs
	}
	c.Args = func(cmd *cobra.Command, a []string) error {
		checks := []func() error{
			func() error { return args(cmd, a) },
			cmd.ValidateRequiredFlags,
			cmd.ValidateFlagGroups,
		}
		for _, check := range checks {
			if err := check(); err != nil {
				return asUsage(err)
			}
		}
		return nil
	}
	for _, sub := range c.Commands() {
		markUsage(sub)
	}
}

// asUsage is err as a usage error, where it has no kind of its own: an
// argument check that knows better keeps its kind.
func asUsage(err error) error {
	if _, ok := errkind.Of(err); ok {
		return err
	}
	return usageError{err}
}

// interruptedStatus is the exit status of a command the person interrupted:
// 128 and SIGINT's number, as a shell reports it.
const interruptedStatus = 130

// Execute runs root on args, shows any error through show, the one renderer
// of errors, and returns the process's exit status: 0 for success, 1 for a
// failure, 2 for an error of kind usage, whatever returned it, and 130 for
// an interrupt.
func Execute(ctx context.Context, root *cobra.Command, args []string, show func(error)) int {
	if args == nil {
		args = []string{} // given nil, cobra parses the process's own arguments
	}
	root.SetArgs(args)
	root.InitDefaultHelpCmd()
	// cobra finds the command before it parses a flag; a command it can't
	// find is the only error finding gives. Checked before markUsage sets
	// every command's Args, which turns cobra's own check off.
	if _, _, err := root.Find(args); err != nil {
		show(usageError{err})
		return 2
	}
	markUsage(root)
	err := root.ExecuteContext(ctx)
	if err == nil || errors.Is(err, errVersionShown) {
		return 0
	}
	show(err)
	if ctx.Err() != nil {
		return interruptedStatus
	}
	if kind, _ := errkind.Of(err); kind == errkind.KindUsage {
		return 2
	}
	return 1
}

// ShowError is the one renderer of errors in text: "terrace: <message>".
func ShowError(w io.Writer) func(error) {
	return func(err error) {
		// A failed write to stderr has nowhere left to go.
		_, _ = fmt.Fprintf(w, "terrace: %s\n", err)
	}
}
