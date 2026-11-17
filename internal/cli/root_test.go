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
