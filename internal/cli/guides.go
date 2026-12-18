package cli

import (
	"context"
	"io"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/guide"
)

// setupCommand prints the guide an agent follows to set terrace up for an
// estate. It runs anywhere, and reads nothing.
func (c commands) setupCommand() *cobra.Command {
	return printCommand("setup", func(context.Context) string { return guide.Setup() },
		"Print the guide an agent follows to set terrace up for an estate",
		"Print the guide an AI agent follows to set terrace up for an estate: what\n"+
			"terrace needs, how to work out the estate's policy with you, every setting of\n"+
			"terrace.hcl, the AWS profiles, terrace init, and how to check the config. Hand\n"+
			"it to your agent:\n\n"+
			"  Run `terrace setup` and follow what it prints.\n\n"+
			"It runs anywhere, and reads nothing.")
}

// agentCommand prints where the estate the agent runs in stands, then the
// agent's guide (9.1).
func (c commands) agentCommand() *cobra.Command {
	return printCommand("agent", func(ctx context.Context) string { return c.standing(ctx) + "\n" + guide.Agent() },
		"Print the guide an agent reads before it runs terrace",
		"Print the guide an AI agent reads before it runs any terrace command: the\n"+
			"steps of a run, approval, refusals, every exit status and every --json field.\n"+
			"Before it, where the estate it runs in stands: its folder, its tiers, and the\n"+
			"runs going or waiting for you.\n\n"+
			"It runs anywhere. It reads the estate it runs in, its terrace.hcl, git and its\n"+
			"runs, and never AWS.")
}

// printCommand is the command use, which prints the text text gives and
// nothing else.
func printCommand(use string, text func(context.Context) string, short, long string) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Long:  long,
		Args:  takes(0, 0, "", "takes no arguments"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := io.WriteString(cmd.OutOrStdout(), text(cmd.Context()))
			return err
		},
	}
}
