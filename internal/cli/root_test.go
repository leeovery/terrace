package cli_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/spf13/cobra"

	"github.com/leeovery/terrace/internal/cli"
)

func execute(ctx context.Context, t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	return executeOn(ctx, t, cli.NewRootCommand(cli.Deps{Version: "1.2.3"}), args...)
}

func executeOn(ctx context.Context, t *testing.T, root *cobra.Command, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errOut)
	code = cli.Execute(ctx, root, args, cli.ShowError(&errOut))
	return code, out.String(), errOut.String()
}

func TestExecutePrintsTheVersion(t *testing.T) {
	code, stdout, _ := execute(t.Context(), t, "--version")

	if want := "terrace 1.2.3\n"; code != 0 || stdout != want {
		t.Errorf("terrace --version = %d, %q; want 0, %q", code, stdout, want)
	}
}

func TestExecutePrintsUsage(t *testing.T) {
	const usage = "Shared live runs over Terragrunt, with tiered policy and a human approval gate\n" +
		"\n" +
		"Usage:\n" +
		"  terrace [flags]\n" +
		"\n" +
		"Flags:\n" +
		"  -h, --help      help for terrace\n" +
		"  -v, --version   version for terrace\n"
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

// testRoot is the root with commands that check what cobra checks of a
// command line: a required flag, flags that exclude each other, and an
// argument count. Each has a persistent hook of its own, which shadows the
// root's.
func testRoot(runErr error) *cobra.Command {
	root := cli.NewRootCommand(cli.Deps{Version: "1.2.3"})
	hook := func(*cobra.Command, []string) error { return nil }
	run := func(*cobra.Command, []string) error { return runErr }
	approve := &cobra.Command{Use: "approve", Args: cobra.NoArgs, PersistentPreRunE: hook, RunE: run}
	approve.Flags().String("plan", "", "the plan")
	_ = approve.MarkFlagRequired("plan") // the flag is defined above
	show := &cobra.Command{Use: "show", Args: cobra.ExactArgs(1), PersistentPreRunE: hook, RunE: run}
	show.Flags().Bool("json", false, "as JSON")
	show.Flags().Bool("text", false, "as text")
	show.MarkFlagsMutuallyExclusive("json", "text")
	root.AddCommand(approve, show)
	return root
}

// Every usage error exits 2, whichever check of cobra's finds it, and
// before or after the hooks run.
func TestExecuteRefusesUsageErrors(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		stderr string
	}{
		{"an unknown command", []string{"deploy"}, "terrace: unknown command \"deploy\" for \"terrace\"\n"},
		{"an unknown flag", []string{"--force"}, "terrace: unknown flag: --force\n"},
		{"an unknown flag on a command", []string{"approve", "--plan", "p1", "--force"}, "terrace: unknown flag: --force\n"},
		{"a missing required flag", []string{"approve"}, "terrace: required flag(s) \"plan\" not set\n"},
		{"flags that exclude each other", []string{"show", "p1", "--json", "--text"},
			"terrace: if any flags in the group [json text] are set none of the others can be; [json text] were all set\n"},
		{"too many arguments", []string{"show", "p1", "p2"}, "terrace: accepts 1 arg(s), received 2\n"},
		{"an argument where none is taken", []string{"approve", "--plan", "p1", "extra"}, "terrace: unknown command \"extra\" for \"terrace approve\"\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := executeOn(t.Context(), t, testRoot(nil), tt.args...)
			if code != 2 || stdout != "" || stderr != tt.stderr {
				t.Errorf("terrace %q = %d, stdout %q, stderr %q; want 2 and %q", tt.args, code, stdout, stderr, tt.stderr)
			}
		})
	}
}

// A root that leaves its arguments to cobra refuses an unknown command while
// cobra finds the command, before any check runs.
func TestExecuteRefusesAnUnknownCommandCobraFinds(t *testing.T) {
	root := testRoot(nil)
	root.Args = nil

	code, stdout, stderr := executeOn(t.Context(), t, root, "deploy")

	if want := "terrace: unknown command \"deploy\" for \"terrace\"\n"; code != 2 || stdout != "" || stderr != want {
		t.Errorf("terrace deploy = %d, stdout %q, stderr %q; want 2 and %q", code, stdout, stderr, want)
	}
}

func TestExecuteFailsARunsErrorWithOne(t *testing.T) {
	code, stdout, stderr := executeOn(t.Context(), t, testRoot(errors.New("the plan expired")), "approve", "--plan", "p1")

	if want := "terrace: the plan expired\n"; code != 1 || stdout != "" || stderr != want {
		t.Errorf("terrace approve = %d, stdout %q, stderr %q; want 1 and %q", code, stdout, stderr, want)
	}
}
