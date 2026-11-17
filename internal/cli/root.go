// Package cli holds terrace's commands: each parses its command line, calls
// one operation, and writes the result.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"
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
	// cobra checks the command, flags and argument count before the root's
	// persistent hook runs, so an error before it is the caller's typing.
	parsed := false
	root.PersistentPreRunE = func(*cobra.Command, []string) error {
		parsed = true
		return nil
	}
	err := root.ExecuteContext(ctx)
	if err == nil {
		return 0
	}
	if !parsed {
		err = usageError{err}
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
