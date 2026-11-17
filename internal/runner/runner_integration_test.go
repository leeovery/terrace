//go:build integration

package runner_test

import (
	"errors"
	"testing"

	"github.com/leeovery/terrace/internal/runner"
)

func TestExecCapturesBothStreamsAndTheExitCode(t *testing.T) {
	x := runner.Exec{Env: []string{"FROM_RUNNER=base"}}
	cmd := runner.Command{
		Env:  []string{"FROM_COMMAND=own"},
		Name: "sh",
		Args: []string{"-c", `printf '%s %s' "$FROM_RUNNER" "$FROM_COMMAND"; printf oops >&2; exit 3`},
	}

	res, err := x.Run(t.Context(), cmd)

	exit, ok := errors.AsType[*runner.ExitError](err)
	if !ok || exit.Code != 3 {
		t.Fatalf("Run(%s) error = %v, want exit status 3", cmd, err)
	}
	if got, want := string(res.Stdout), "base own"; got != want {
		t.Errorf("Run(%s) stdout = %q, want %q", cmd, got, want)
	}
	if got, want := string(res.Stderr), "oops"; got != want {
		t.Errorf("Run(%s) stderr = %q, want %q", cmd, got, want)
	}
}

func TestExecReportsABinaryOffThePath(t *testing.T) {
	cmd := runner.Command{Name: "terrace-no-such-binary"}

	_, err := runner.Exec{}.Run(t.Context(), cmd)

	if !errors.Is(err, runner.ErrNotFound) {
		t.Errorf("Run(%s) = %v, want ErrNotFound", cmd, err)
	}
}
