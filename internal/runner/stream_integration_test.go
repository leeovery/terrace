//go:build integration

package runner_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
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

// The child forks a child of its own, which prints its pid and waits, then
// waits for it: a shell's background job ignores the interrupt, as a child
// that traps it does. Ending the context interrupts the child alone, which
// ends; what it left of its group is killed once it has, long before the
// grace is over.
func TestStreamEndsTheWholeGroupAsItsContextEnds(t *testing.T) {
	tests := []struct {
		name       string
		grandchild string
	}{
		{"a background job", `echo $$; exec sleep 600`},
		{"one trapping the interrupt", `trap "" INT; echo $$; exec sleep 600`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cmd := runner.Command{Name: "sh", Args: []string{"-c", `echo $$; sh -c "$1" & wait`, "sh", tt.grandchild}}

			s := startStream(ctx, cmd)
			child, grandchild := s.pid(t), s.pid(t)
			if child == grandchild {
				t.Fatalf("Stream(%s): the child and its child are both %d, want two processes", cmd, child)
			}
			started := time.Now()
			cancel()
			s.rest()

			if took := time.Since(started); took >= runner.Grace/2 {
				t.Errorf("Stream(%s) took %v to end, want it ended without waiting out the grace", cmd, took)
			}
			if want := []syscall.Signal{syscall.SIGINT}; !slices.Equal(s.ending.Signals, want) {
				t.Errorf("Stream(%s) sent %v as its context ended, want %v", cmd, s.ending.Signals, want)
			}
			if !errors.Is(s.err, context.Canceled) {
				t.Errorf("Stream(%s) error = %v, want context.Canceled: a signalled run is never a success", cmd, s.err)
			}
			if want := []syscall.Signal{syscall.SIGKILL}; !slices.Equal(s.ending.Left, want) {
				t.Errorf("Stream(%s) sent %v to what the child left, want %v", cmd, s.ending.Left, want)
			}
			if !gone(child) || !gone(grandchild) {
				t.Errorf("Stream(%s) returned with the child %d or its child %d still running", cmd, child, grandchild)
			}
		})
	}
}

// A run that exits by itself, leaving a child of its own still holding its
// output, ends as it exited, and what it left is terminated: a shell's
// background job, as a local-exec's, ignores an interrupt, which would
// leave it running the whole grace.
func TestStreamEndsWhatARunLeavesOnceItExits(t *testing.T) {
	cmd := runner.Command{Name: "sh", Args: []string{"-c", `sleep 600 & echo $!`}}

	s := startStream(t.Context(), cmd)
	left := s.pid(t)
	started := time.Now()
	s.rest()

	if s.err != nil || s.ending.Signalled() {
		t.Errorf("Stream(%s) = %v, %v, want a run ended by itself", cmd, s.ending, s.err)
	}
	if want := []syscall.Signal{syscall.SIGTERM}; !slices.Equal(s.ending.Left, want) {
		t.Errorf("Stream(%s) sent %v to what the run left, want %v", cmd, s.ending.Left, want)
	}
	if took := time.Since(started); took >= runner.Grace/2 || !gone(left) {
		t.Errorf("Stream(%s) took %v, with what it left, %d, gone %v: want it ended at its terminate", cmd, took, left, gone(left))
	}
}

// The caller has the run's ids as soon as it starts: the leader's, and
// the group's it leads, which ends with it.
func TestStreamHandsOverTheRunsIDsAsItStarts(t *testing.T) {
	cmd := runner.Command{Name: "sh", Args: []string{"-c", `echo $$; ps -o pgid= -p $$`}}
	var ids []runner.Started
	var out strings.Builder

	_, err := runner.Exec{}.Stream(t.Context(), cmd, runner.Output{Stdout: &out, Stderr: &out, OnStart: func(s runner.Started) { ids = append(ids, s) }})

	if err != nil || len(ids) != 1 {
		t.Fatalf("Stream(%s) = %v, handing over %+v, want its ids handed over once", cmd, err, ids)
	}
	if want := fmt.Sprintf("%d\n%d", ids[0].Pid, ids[0].Group); ids[0].Pid != ids[0].Group || strings.Join(strings.Fields(out.String()), "\n") != want {
		t.Errorf("Stream(%s) said %q, handing over %+v, want its pid and group handed over, one id", cmd, out.String(), ids[0])
	}
}

// An interrupt doesn't wait on OnStart: a run is stopped as its context
// ends, however long the caller holds its ids.
func TestStreamInterruptsARunWhileOnStartHoldsItsIDs(t *testing.T) {
	cmd := runner.Command{Name: "sh", Args: []string{"-c", `trap 'echo interrupted; exit 7' INT; echo ready; while :; do sleep 0.1; done`}}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, w := io.Pipe()
	lines := make(chan string, 8)
	go func() {
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()
	onStart := func(runner.Started) {
		waitForLine(t, lines, "ready")
		cancel()
		waitForLine(t, lines, "interrupted")
	}

	_, err := runner.Exec{}.Stream(ctx, cmd, runner.Output{Stdout: w, Stderr: w, OnStart: onStart})
	_ = w.Close()

	if !errors.Is(err, context.Canceled) {
		t.Errorf("Stream(%s) = %v, want it interrupted and context.Canceled", cmd, err)
	}
}

// waitForLine waits a while for want among lines.
func waitForLine(t *testing.T, lines <-chan string, want string) {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case line := <-lines:
			if line == want {
				return
			}
		case <-timeout:
			t.Errorf("no line %q within 10s", want)
			return
		}
	}
}

// pid reads a line of the run's output as a process id.
func (s *streaming) pid(t *testing.T) int {
	t.Helper()
	pid, err := strconv.Atoi(s.line(t))
	if err != nil {
		t.Fatalf("a pid: %v", err)
	}
	return pid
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
