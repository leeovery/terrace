package cli_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/guide"
)

// 3.1.20, 9.1.2: setup prints the guide the binary holds, anywhere: in a
// folder with no repo, given nothing to read with. Agent's guide prints
// anywhere too, after where the estate stands (TestAgentSaysWhereTheEstateStands).
func TestTheSetupGuidePrintsAnywhere(t *testing.T) {
	t.Chdir(t.TempDir())

	code, stdout, stderr := execute(t.Context(), t, "setup")

	if code != 0 || stdout != guide.Setup() || stderr != "" {
		t.Errorf("terrace setup = %d, stdout %.60q, stderr %q; want 0 and the guide", code, stdout, stderr)
	}
}

// Decision 84: agent took guide's place, which is gone.
func TestGuideIsNoCommand(t *testing.T) {
	code, stdout, stderr := execute(t.Context(), t, "guide")

	if want := "terrace: there's no command \"guide\"\n\nnext\n  see the commands\n    terrace --help\n"; code != 2 || stdout != "" || stderr != want {
		t.Errorf("terrace guide = %d, stdout %q, stderr %q; want 2 and %q", code, stdout, stderr, want)
	}
}

// 3.1.18, 3.1.20, 3.1.23: each command's help says what it does; setup's
// says to hand it to the agent.
func TestTheSetupCommandsSayWhatTheyDo(t *testing.T) {
	tests := []struct {
		command, help string
	}{
		{"setup", "Print the guide an AI agent follows to set terrace up for an estate: what\n" +
			"terrace needs, how to work out the estate's policy with you, every setting of\n" +
			"terrace.hcl, the AWS profiles, terrace init, and how to check the config. Hand\n" +
			"it to your agent:\n\n" +
			"  Run `terrace setup` and follow what it prints.\n\n" +
			"It runs anywhere, and reads nothing.\n"},
		{"agent", "Print the guide an AI agent reads before it runs any terrace command: the\n" +
			"steps of a run, approval, refusals, every exit status and every --json field.\n" +
			"Before it, where the estate it runs in stands: its folder, its tiers, and the\n" +
			"runs going or waiting for you.\n\n" +
			"It runs anywhere. It reads the estate it runs in, its terrace.hcl, git and its\n" +
			"runs, and never AWS.\n"},
	}
	for _, tt := range tests {
		t.Run(tt.command, func(t *testing.T) {
			want := tt.help + "\nUsage:\n  terrace " + tt.command + " [flags]\n\nFlags:\n  -h, --help   help for " + tt.command + "\n"

			code, stdout, stderr := execute(t.Context(), t, tt.command, "--help")

			if code != 0 || stdout != want || stderr != "" {
				t.Errorf("terrace %s --help = %d, stdout %q, stderr %q; want 0 and %q", tt.command, code, stdout, stderr, want)
			}
		})
	}
}
