//go:build integration

package runner_test

import (
	"errors"
	"testing"

	"github.com/leeovery/terrace/internal/runner"
)

func TestExecCapturesBothStreamsAndTheExitCode(t *testing.T) {
	cmd := runner.Command{
		Name: "sh",
		Args: []string{"-c", `printf out; printf oops >&2; exit 3`},
	}

	res, err := runner.Exec{}.Run(t.Context(), cmd)

	exit, ok := errors.AsType[*runner.ExitError](err)
	if !ok || exit.Code != 3 {
		t.Fatalf("Run(%s) error = %v, want exit status 3", cmd, err)
	}
	if got, want := string(res.Stdout), "out"; got != want {
		t.Errorf("Run(%s) stdout = %q, want %q", cmd, got, want)
	}
	if got, want := string(res.Stderr), "oops"; got != want {
		t.Errorf("Run(%s) stderr = %q, want %q", cmd, got, want)
	}
}

// The child gets its command's environment and nothing of terrace's own:
// the test binary runs with a HOME, and the child doesn't see it.
func TestExecGivesExactlyTheCommandsEnvironment(t *testing.T) {
	cmd := runner.Command{
		Env:  []string{"ONLY=this"},
		Name: "sh",
		Args: []string{"-c", `printf '%s|%s' "$ONLY" "${HOME-unset}"`},
	}

	res, err := runner.Exec{}.Run(t.Context(), cmd)

	if got, want := string(res.Stdout), "this|unset"; err != nil || got != want {
		t.Errorf("Run(%s) = %q, %v, want %q", cmd, got, err, want)
	}
}

func TestExecReportsABinaryOffThePath(t *testing.T) {
	cmd := runner.Command{Name: "terrace-no-such-binary"}

	_, err := runner.Exec{}.Run(t.Context(), cmd)

	if !errors.Is(err, runner.ErrNotFound) {
		t.Errorf("Run(%s) = %v, want ErrNotFound", cmd, err)
	}
}
