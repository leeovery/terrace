package cli_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/cli"
)

func execute(ctx context.Context, t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	root := cli.NewRootCommand(cli.Deps{Version: "1.2.3"})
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
	tests := []struct {
		name string
		args []string
	}{
		{"asked for with --help", []string{"--help"}},
		{"given no command", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, _ := execute(t.Context(), t, tt.args...)
			if code != 0 || !strings.Contains(stdout, "Usage:") {
				t.Errorf("terrace %q = %d, %q; want 0 and the usage", tt.args, code, stdout)
			}
		})
	}
}

func TestExecuteRefusesAnUnknownCommandAsAUsageError(t *testing.T) {
	code, stdout, stderr := execute(t.Context(), t, "deploy")

	if code != 2 || !strings.Contains(stderr, "deploy") || stdout != "" {
		t.Errorf("terrace deploy = %d, stdout %q, stderr %q; want 2 and an error naming deploy", code, stdout, stderr)
	}
}

func TestExecuteRefusesAnUnknownFlagAsAUsageError(t *testing.T) {
	if code, _, stderr := execute(t.Context(), t, "--force"); code != 2 {
		t.Errorf("terrace --force = %d, stderr %q; want 2", code, stderr)
	}
}
