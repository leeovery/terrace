//go:build integration

package runner_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/runner"
)

// streaming runs cmd through Exec.Stream on its own goroutine, both its
// streams into one pipe, and gives the pipe's lines and how the run ended.
type streaming struct {
	lines  *bufio.Reader
	ending runner.Ending
	err    error
	wg     sync.WaitGroup
}

func startStream(ctx context.Context, cmd runner.Command) *streaming {
	r, w := io.Pipe()
	s := &streaming{lines: bufio.NewReader(r)}
	s.wg.Go(func() {
		s.ending, s.err = runner.Exec{}.Stream(ctx, cmd, runner.Output{Stdout: w, Stderr: w})
		_ = w.Close() // the reader sees the end of the run's output
	})
	return s
}

func (s *streaming) line(t *testing.T) string {
	t.Helper()
	line, err := s.lines.ReadString('\n')
	if err != nil {
		t.Fatalf("reading the run's output: %v", err)
	}
	return strings.TrimSuffix(line, "\n")
}

// rest reads the output to its end, then waits for the run.
func (s *streaming) rest() {
	_, _ = io.Copy(io.Discard, s.lines) // drained so the run can end
	s.wg.Wait()
}

// The second line is written only once the test has read the first, so a
// run that handed its output over only at the end would hang here.
func TestStreamHandsOverEachLineAsItsWritten(t *testing.T) {
	release := filepath.Join(t.TempDir(), "release")
	cmd := runner.Command{
		Name: "sh",
		Args: []string{"-c", `echo first; while [ ! -e "$1" ]; do sleep 0.01; done; echo second >&2`, "sh", release},
	}

	s := startStream(t.Context(), cmd)
	first := s.line(t)
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	second := s.line(t)
	s.rest()

	if first != "first" || second != "second" {
		t.Errorf("Stream(%s) wrote %q then %q, want first then second", cmd, first, second)
	}
	if s.err != nil || s.ending.Signalled() {
		t.Errorf("Stream(%s) = %v, %v, want a run ended by itself", cmd, s.ending, s.err)
	}
}

func TestStreamReportsTheExitCode(t *testing.T) {
	cmd := runner.Command{Name: "sh", Args: []string{"-c", "exit 3"}}

	_, err := runner.Exec{}.Stream(t.Context(), cmd, runner.Output{Stdout: io.Discard, Stderr: io.Discard})

	if exit, ok := errors.AsType[*runner.ExitError](err); !ok || exit.Code != 3 {
		t.Errorf("Stream(%s) error = %v, want exit status 3", cmd, err)
	}
}

// The child's own child prints its pid and waits, ignoring nothing. Ending
// the context interrupts the whole group, so both die at once, long before
// the kill that would follow the grace.
func TestStreamInterruptsTheWholeGroupAsItsContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := runner.Command{
		Name: "sh",
		Args: []string{"-c", `sh -c 'echo $$; exec sleep 600'`},
	}

	s := startStream(ctx, cmd)
	pid, err := strconv.Atoi(s.line(t))
	if err != nil {
		t.Fatalf("the grandchild's pid: %v", err)
	}
	cancel()
	s.rest()

	if want := []syscall.Signal{syscall.SIGINT}; !slices.Equal(s.ending.Signals, want) {
		t.Errorf("Stream(%s) sent %v as its context ended, want %v", cmd, s.ending.Signals, want)
	}
	if !errors.Is(s.err, context.Canceled) {
		t.Errorf("Stream(%s) error = %v, want context.Canceled: a signalled run is never a success", cmd, s.err)
	}
	if !gone(pid) {
		t.Errorf("Stream(%s) returned with the grandchild %d still running", cmd, pid)
	}
}

// gone reports whether the process pid has ended and been reaped, waiting
// a while for the system to reap it.
func gone(pid int) bool {
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}
