// Package cli holds terrace's commands: each parses its command line, calls
// one operation, and writes the result.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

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
		Version:           deps.Version,
		Args:              cobra.NoArgs,
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
		// Execute's one renderer prints every error, so cobra prints none,
		// and no usage, which would bury the error under it.
		SilenceErrors: true,
		SilenceUsage:  true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	root.SetVersionTemplate("terrace {{.Version}}\n")
	return root
}

// usageError is a command line terrace can't act on.
type usageError struct{ err error }

func (e usageError) Error() string { return e.err.Error() }
func (e usageError) Unwrap() error { return e.err }

// Kind is errkind.KindUsage.
func (usageError) Kind() errkind.Kind { return errkind.KindUsage }

// markUsage makes every check cobra makes of a command line, in c and every
// command below it, return a usageError: its flags, its arguments, its
// required flags and its flag groups. cobra checks the last two after the
// pre-run hooks, so each command's PreRunE makes them first.
func markUsage(c *cobra.Command) {
	c.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageError{err} })
	if args := c.Args; args != nil {
		c.Args = func(cmd *cobra.Command, a []string) error { return asUsage(args(cmd, a)) }
	}
	preRunE, preRun := c.PreRunE, c.PreRun
	c.PreRunE = func(cmd *cobra.Command, a []string) error {
		if err := cmd.ValidateRequiredFlags(); err != nil {
			return usageError{err}
		}
		if err := cmd.ValidateFlagGroups(); err != nil {
			return usageError{err}
		}
		if preRunE != nil {
			return preRunE(cmd, a)
		}
		if preRun != nil {
			preRun(cmd, a)
		}
		return nil
	}
	for _, sub := range c.Commands() {
		markUsage(sub)
	}
}

func asUsage(err error) error {
	if err == nil {
		return nil
	}
	return usageError{err}
}

// interruptedStatus is the exit status of a command the person interrupted:
// 128 and SIGINT's number, as a shell reports it.
const interruptedStatus = 130

// Execute runs root on args, shows any error through show, the one renderer
// of errors, and returns the process's exit status: 0 for success, 1 for a
// failure, 2 for a usage error and 130 for an interrupt.
func Execute(ctx context.Context, root *cobra.Command, args []string, show func(error)) int {
	if args == nil {
		args = []string{} // given nil, cobra parses the process's own arguments
	}
	root.SetArgs(args)
	root.InitDefaultHelpCmd()
	markUsage(root)
	// cobra finds the command before it parses a flag; a command it can't
	// find is the only error that finding gives.
	if _, _, err := root.Find(args); err != nil {
		show(usageError{err})
		return 2
	}
	err := root.ExecuteContext(ctx)
	if err == nil {
		return 0
	}
	show(err)
	if ctx.Err() != nil {
		return interruptedStatus
	}
	if _, ok := errors.AsType[usageError](err); ok {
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
