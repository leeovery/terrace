package cli_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/cli"
)

func execute(ctx context.Context, t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	return executeOn(ctx, t, cli.NewRootCommand(cli.Deps{Version: "1.2.3"}), args...) //nolint:contextcheck // each command's context is cmd.Context(), which Execute sets from ctx
}

func executeOn(ctx context.Context, t *testing.T, root *cobra.Command, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	code = cli.Execute(ctx, root, args, cli.ShowError(&errOut, nil))
	return code, out.String(), errOut.String()
}

func TestExecutePrintsTheVersion(t *testing.T) {
	code, stdout, _ := execute(t.Context(), t, "--version")

	if want := "terrace 1.2.3\n"; code != 0 || stdout != want {
		t.Errorf("terrace --version = %d, %q; want 0, %q", code, stdout, want)
	}
}

// The usage lists every command but the run's process, which people never
// run.
func TestExecutePrintsUsage(t *testing.T) {
	const usage = "Shared live runs over Terragrunt, with tiered policy and a human approval gate\n" +
		"\n" +
		"Usage:\n" +
		"  terrace [flags]\n" +
		"  terrace [command]\n" +
		"\n" +
		"Available Commands:\n" +
		"  accounts    List each account's login, delete sign-in and write-access warning\n" +
		"  apply       Plan a target's units, then apply them once approved\n" +
		"  approve     Approve a run that waits for approval\n" +
		"  cancel      Cancel a run, wait while its running units finish, then print its close\n" +
		"  destroy     Plan a destroy of a target's units, then destroy them once approved\n" +
		"  guide       Print the agent's guide to terrace\n" +
		"  help        Help about any command\n" +
		"  hook        Claude Code's PreToolUse hook: Claude Code runs it, people don't\n" +
		"  ls          List the units under a path with their tiers, last applies, drift and the runs that hold them\n" +
		"  note        Attach the agent's read to a run\n" +
		"  output      Print each unit's outputs\n" +
		"  plan        Plan a target's units\n" +
		"  runs        List today's runs, newest first\n" +
		"  setup       Write terrace's ask rules, hook and guide into the repo's Claude Code settings\n" +
		"  show        Print a run as its view settled it, a unit's plans, one resource's block, or the log\n" +
		"  wait        Wait until a run ends or needs approval\n" +
		"  watch       Follow a run as it happens, or wait for the next one\n" +
		"\n" +
		"Flags:\n" +
		"  -h, --help      help for terrace\n" +
		"  -v, --version   version for terrace\n" +
		"\n" +
		"Use \"terrace [command] --help\" for more information about a command.\n"
	tests := []struct {
		name string
		args []string
	}{
		{"asked for with --help", []string{"--help"}},
		{"given no command", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := execute(t.Context(), t, tt.args...)
			if code != 0 || stdout != usage || stderr != "" {
				t.Errorf("terrace %q = %d, stdout %q, stderr %q; want 0 and the usage", tt.args, code, stdout, stderr)
			}
		})
	}
}
