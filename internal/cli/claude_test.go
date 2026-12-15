package cli_test

import (
	"strings"
	"testing"
)

// terrace claude, terrace 0.3.0's, is refused as a usage error that points
// to terrace init, whatever 0.3.0 flags it's given, and help lists it
// nowhere.
func TestClaudeIsRefusedPointingToInit(t *testing.T) {
	for _, args := range [][]string{{"claude"}, {"claude", "--check"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			w := newWorld(t)

			code, stdout, stderr := w.terrace(args...)

			want := "terrace: terrace claude is gone: terrace init sets the repo up, and removes the ask rules, hook and skill terrace claude wrote\n" +
				"\nnext\n  set the repo up for any agent\n    terrace init\n"
			if code != 2 || stdout != "" || stderr != want {
				t.Errorf("terrace %s = %d, %q, %q; want 2 and\n%s", strings.Join(args, " "), code, stdout, stderr, want)
			}
		})
	}
	w := newWorld(t)
	if _, help, _ := w.terrace("--help"); strings.Contains(help, "claude") {
		t.Errorf("terrace --help lists claude:\n%s", help)
	}
}
