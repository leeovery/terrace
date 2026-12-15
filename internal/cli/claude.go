package cli

import (
	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/errkind"
)

// claudeCommand refuses terrace 0.3.0's terrace claude, which terrace init
// replaced, pointing whoever types it from habit to init. Its flags and
// arguments are 0.3.0's, so it takes any.
func (c commands) claudeCommand() *cobra.Command {
	return &cobra.Command{
		Use:                "claude",
		Short:              "Gone: terrace init sets a repo up",
		Hidden:             true,
		DisableFlagParsing: true,
		RunE: func(*cobra.Command, []string) error {
			return &claudeGoneError{}
		},
	}
}

// claudeGoneError refuses terrace claude: terrace init replaced it.
type claudeGoneError struct{}

func (*claudeGoneError) Error() string { return "terrace claude is gone" }

// Kind is errkind.KindUsage: the command is no longer one of terrace's.
func (*claudeGoneError) Kind() errkind.Kind { return errkind.KindUsage }

func claudeGone(*claudeGoneError) string {
	return "terrace claude is gone: terrace init sets the repo up, and removes the ask rules, hook and skill terrace claude wrote"
}
