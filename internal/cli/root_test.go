package cli_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/cli"
)

func run(t *testing.T, version string, args ...string) (string, int) {
	t.Helper()
	root := cli.NewRootCommand(version)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	code := cli.Execute(root)
	return out.String(), code
}

func TestVersion(t *testing.T) {
	out, code := run(t, "1.2.3", "--version")
	if want := "terrace 1.2.3\n"; out != want || code != 0 {
		t.Errorf("terrace --version = %q, exit %d; want %q, exit 0", out, code, want)
	}
}

func TestHelp(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {}} {
		out, code := run(t, "dev", args...)
		if code != 0 || !strings.Contains(out, "Usage:") || !strings.Contains(out, "terrace") {
			t.Errorf("terrace %s = %q, exit %d; want its usage, exit 0", strings.Join(args, " "), out, code)
		}
	}
}
