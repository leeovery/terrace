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
	code = cli.Execute(ctx, root, args, cli.ShowError(&errOut, func(string) string { return "" }, nil))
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
	const usage = "Plan and apply with your AI agent, over Terragrunt, with your approval where it matters\n" +
		"\n" +
		"Usage:\n" +
		"  terrace [flags]\n" +
		"  terrace [command]\n" +
		"\n" +
		"Available Commands:\n" +
		"  accounts    Show each AWS account: whether you're logged in, its delete sign-in, and whether your everyday login can delete\n" +
		"  agent       Print the guide an agent reads before it runs terrace\n" +
		"  apply       Plan the units under a target folder, then apply them once approved\n" +
		"  approve     Approve a run that waits for approval\n" +
		"  cancel      Cancel a run: it stops once any units already running finish\n" +
		"  claude      Write terrace's ask rules, hook and skill into the repo's Claude Code settings\n" +
		"  destroy     Plan a destroy of the units under a target folder, then destroy them once approved\n" +
		"  help        Help about any command\n" +
		"  hook        Claude Code's PreToolUse hook: Claude Code runs it, people don't\n" +
		"  ls          List the units under a path with their tiers, last applies, drift and the runs that hold them\n" +
		"  note        Add the agent's note to a run, shown at approval\n" +
		"  output      Print each unit's outputs\n" +
		"  plan        Plan the units under a target folder\n" +
		"  runs        List today's runs, newest first\n" +
		"  setup       Print the guide an agent follows to set terrace up for an estate\n" +
		"  show        Print a run as it ended, one unit's plan, one resource's change, or the tools' log\n" +
		"  wait        Wait until a run ends or needs approval\n" +
		"  watch       Watch a run as it happens, or wait for the next one\n" +
		"\n" +
		"Flags:\n" +
		"  -h, --help      help for terrace\n" +
		"  -v, --version   print terrace's version\n" +
		"\n" +
		"Use \"terrace [command] --help\" for more information about a command.\n"
	if code, stdout, stderr := execute(t.Context(), t, "--help"); code != 0 || stdout != usage || stderr != "" {
		t.Errorf("terrace --help = %d, stdout %q, stderr %q; want 0 and the usage", code, stdout, stderr)
	}
}
