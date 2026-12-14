package cli

import (
	"io"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/guide"
)

// setupCommand prints the guide an agent follows to set terrace up for an
// estate. It runs anywhere, and reads nothing.
func (c commands) setupCommand() *cobra.Command {
	return printCommand("setup", guide.Setup(),
		"Print the guide an agent follows to set terrace up for an estate",
		"Print the guide an AI agent follows to set terrace up for an estate: what\n"+
			"terrace needs, how to work out the estate's policy with you, every setting of\n"+
			"terrace.hcl, the AWS profiles, how to check the config, and how to wire up\n"+
			"Claude Code. Hand it to your agent:\n\n"+
			"  Run `terrace setup` and follow what it prints.\n\n"+
			"It runs anywhere, and reads nothing.")
}

// agentCommand prints the agent's guide (9.1).
func (c commands) agentCommand() *cobra.Command {
	return printCommand("agent", guide.Agent(),
		"Print the guide an agent reads before it runs terrace",
		"Print the guide an AI agent reads before it runs any terrace command: the\n"+
			"steps of a run, approval, refusals, every exit status and every --json field.\n"+
			"terrace claude writes the same text into the repo as a Claude Code skill.\n\n"+
			"It runs anywhere, and reads nothing.")
}

// printCommand is the command use, which prints text and nothing else.
func printCommand(use, text, short, long string) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		Long:  long,
		Args:  takes(0, 0, "", "takes no arguments"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := io.WriteString(cmd.OutOrStdout(), text)
			return err
		},
	}
}
