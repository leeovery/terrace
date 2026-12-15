package cli

import (
	"io"

	"github.com/spf13/cobra"
)

// hookCommand lets every tool call through. terrace 0.3.0 wired it into
// repos' Claude Code settings as `terrace hook || exit 2`, which blocks
// every shell command where the command is missing, so it stays for the
// repos still wired that way. It reads the tool call Claude Code sends,
// and writes nothing: Claude Code reads that as no decision.
func (c commands) hookCommand() *cobra.Command {
	return &cobra.Command{
		Use:    "hook",
		Short:  "Lets every tool call through, for repos still wired to terrace 0.3.0's hook",
		Hidden: true,
		Args:   takes(0, 0, "", "takes no arguments"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Any failure here would block the call, through the wiring's
			// || exit 2, so a stdin that can't be read is let through too.
			_, _ = io.Copy(io.Discard, cmd.InOrStdin())
			return nil
		},
	}
}
