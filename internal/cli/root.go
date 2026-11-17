// Package cli holds terrace's commands.
package cli

import (
	"github.com/spf13/cobra"
)

// NewRootCommand builds the terrace command tree, reporting version.
func NewRootCommand(version string) *cobra.Command {
	root := &cobra.Command{
		Use:               "terrace",
		Short:             "Shared live runs over Terragrunt, with tiered policy and a human approval gate",
		Version:           version,
		Args:              cobra.NoArgs,
		CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	root.SetVersionTemplate("terrace {{.Version}}\n")
	return root
}

// Execute runs root and returns the process's exit status.
func Execute(root *cobra.Command) int {
	if err := root.Execute(); err != nil {
		return 1
	}
	return 0
}
