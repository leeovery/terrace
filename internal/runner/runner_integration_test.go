//go:build integration

package runner_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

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

// A run in a folder has PWD naming it, whatever its environment said: env
// prints the environment as given, as no shell would.
func TestExecGivesARunInAFolderItsPWD(t *testing.T) {
	dir := t.TempDir()
	run := func(ctx context.Context, cmd runner.Command) ([]byte, error) {
		res, err := runner.Exec{}.Run(ctx, cmd)
		return res.Stdout, err
	}
	stream := func(ctx context.Context, cmd runner.Command) ([]byte, error) {
		var out bytes.Buffer
		_, err := runner.Exec{}.Stream(ctx, cmd, runner.Output{Stdout: &out, Stderr: &out})
		return out.Bytes(), err
	}
	for name, exec := range map[string]func(context.Context, runner.Command) ([]byte, error){"Run": run, "Stream": stream} {
		t.Run(name, func(t *testing.T) {
			cmd := runner.Command{Dir: dir, Env: []string{"PWD=/elsewhere"}, Name: "/usr/bin/env"}

			out, err := exec(t.Context(), cmd)

			if want := "PWD=" + dir + "\n"; err != nil || string(out) != want {
				t.Errorf("%s(%s) in %s printed %q, %v, want %q", name, cmd, dir, out, err, want)
			}
		})
	}
}

// A run whose context ends is interrupted, so it can end as it chooses,
// not killed outright.
func TestExecInterruptsARunAsItsContextEnds(t *testing.T) {
	ready := filepath.Join(t.TempDir(), "ready")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := runner.Command{
		Name: "sh",
		Args: []string{"-c", `trap 'echo interrupted; exit 7' INT; : > "$1"; while :; do sleep 0.1; done`, "sh", ready},
	}
	go func() {
		for {
			if _, err := os.Stat(ready); err == nil {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	res, err := runner.Exec{}.Run(ctx, cmd)

	if string(res.Stdout) != "interrupted\n" || !errors.Is(err, context.Canceled) {
		t.Errorf("Run(%s) cancelled = %q, %v, want it interrupted and context.Canceled", cmd, res.Stdout, err)
	}
}

// A whole run is in a process group of its own, as a streamed one is:
// what it leaves running once it exits is ended, and doesn't hold the run
// up. A shell's background job, which ignores an interrupt, ends at its
// terminate, well within the grace.
func TestExecEndsWhatAWholeRunLeaves(t *testing.T) {
	cmd := runner.Command{Name: "sh", Args: []string{"-c", `sleep 600 >/dev/null 2>&1 & echo $!`}}
	started := time.Now()

	res, err := runner.Exec{}.Run(t.Context(), cmd)

	left, convErr := strconv.Atoi(strings.TrimSpace(string(res.Stdout)))
	if err != nil || convErr != nil {
		t.Fatalf("Run(%s) = %q, %v, want what it left's pid", cmd, res.Stdout, err)
	}
	if took := time.Since(started); took >= 2*time.Second || !gone(left) {
		t.Errorf("Run(%s) took %v, with what it left, %d, gone %v: want it ended at once", cmd, took, left, gone(left))
	}
}

// A run whose context has already ended never starts.
func TestExecStartsNoRunWhoseContextHasEnded(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	ran := filepath.Join(t.TempDir(), "ran")
	cmd := runner.Command{Name: "sh", Args: []string{"-c", `: > "$1"`, "sh", ran}}

	_, err := runner.Exec{}.Run(ctx, cmd)

	if _, statErr := os.Stat(ran); !errors.Is(err, runner.ErrNotStarted) || !errors.Is(err, context.Canceled) || statErr == nil {
		t.Errorf("Run(%s) of an ended context = %v, its mark %v, want ErrNotStarted and context.Canceled, nothing run", cmd, err, statErr)
	}
}

func TestExecReportsABinaryOffThePath(t *testing.T) {
	cmd := runner.Command{Name: "terrace-no-such-binary"}

	_, err := runner.Exec{}.Run(t.Context(), cmd)

	if !errors.Is(err, runner.ErrNotFound) || !errors.Is(err, runner.ErrNotStarted) {
		t.Errorf("Run(%s) = %v, want ErrNotFound, a run never started", cmd, err)
	}
}

// A run that can't start ran nothing, whatever stopped it.
func TestExecReportsARunThatNeverStarted(t *testing.T) {
	tests := []struct {
		name string
		cmd  runner.Command
	}{
		{"in a folder that isn't there", runner.Command{Name: "sh", Args: []string{"-c", "true"}, Dir: filepath.Join(t.TempDir(), "gone")}},
		{"with arguments past the system's limit", runner.Command{Name: "sh", Args: []string{"-c", "true", strings.Repeat("x", 4<<20)}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := runner.Exec{}.Run(t.Context(), tt.cmd)

			if !errors.Is(err, runner.ErrNotStarted) || errors.Is(err, runner.ErrNotFound) {
				t.Errorf("Run(%s) = %v, want ErrNotStarted alone", tt.name, err)
			}
		})
	}
}
