//go:build integration

package runner_test

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/runner"
)

// streamer runs cmd streamed, both its streams as one to w, handing its
// ids to onStart.
type streamer func(ctx context.Context, cmd runner.Command, w io.Writer, onStart func(runner.Started)) (runner.Ending, error)

// eachWay runs test as a subtest of t for each way a run streams its
// output, which ends the run alike: through a pipe, and through a file of
// the subtest's own.
func eachWay(t *testing.T, test func(t *testing.T, stream streamer)) {
	t.Helper()
	t.Run("through a pipe", func(t *testing.T) {
		test(t, func(ctx context.Context, cmd runner.Command, w io.Writer, onStart func(runner.Started)) (runner.Ending, error) {
			return runner.Exec{}.Stream(ctx, cmd, runner.Output{Stdout: w, Stderr: w, OnStart: onStart})
		})
	})
	t.Run("through a file", func(t *testing.T) {
		log := openLog(t, filepath.Join(t.TempDir(), "log"))
		test(t, func(ctx context.Context, cmd runner.Command, w io.Writer, onStart func(runner.Started)) (runner.Ending, error) {
			return runner.Exec{}.StreamFile(ctx, cmd, runner.FileOutput{File: log, Out: w, OnStart: onStart})
		})
	})
}

// openLog opens the file at path to append to, as a run's log is opened,
// making it where it isn't there.
func openLog(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

// streaming runs cmd streamed on its own goroutine, both its streams into
// one pipe, and gives the pipe's lines and how the run ended.
type streaming struct {
	lines  *bufio.Reader
	ending runner.Ending
	err    error
	wg     sync.WaitGroup
}

func startStream(ctx context.Context, stream streamer, cmd runner.Command) *streaming {
	r, w := io.Pipe()
	s := &streaming{lines: bufio.NewReader(r)}
	s.wg.Go(func() {
		s.ending, s.err = stream(ctx, cmd, w, nil)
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
	eachWay(t, func(t *testing.T, stream streamer) {
		release := filepath.Join(t.TempDir(), "release")
		cmd := runner.Command{
			Name: "sh",
			Args: []string{"-c", `echo first; while [ ! -e "$1" ]; do sleep 0.01; done; echo second >&2`, "sh", release},
		}

		s := startStream(t.Context(), stream, cmd)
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
	})
}

func TestStreamReportsTheExitCode(t *testing.T) {
	eachWay(t, func(t *testing.T, stream streamer) {
		cmd := runner.Command{Name: "sh", Args: []string{"-c", "exit 3"}}

		_, err := stream(t.Context(), cmd, io.Discard, nil)

		if exit, ok := errors.AsType[*runner.ExitError](err); !ok || exit.Code != 3 {
			t.Errorf("Stream(%s) error = %v, want exit status 3", cmd, err)
		}
	})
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
			eachWay(t, func(t *testing.T, stream streamer) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				cmd := runner.Command{Name: "sh", Args: []string{"-c", `echo $$; sh -c "$1" & wait`, "sh", tt.grandchild}}

				s := startStream(ctx, stream, cmd)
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
		})
	}
}

// A run that exits by itself, leaving a child of its own still holding its
// output, ends as it exited, and what it left is terminated: a shell's
// background job, as a local-exec's, ignores an interrupt, which would
// leave it running the whole grace.
func TestStreamEndsWhatARunLeavesOnceItExits(t *testing.T) {
	eachWay(t, func(t *testing.T, stream streamer) {
		cmd := runner.Command{Name: "sh", Args: []string{"-c", `sleep 600 & echo $!`}}

		s := startStream(t.Context(), stream, cmd)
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
	})
}

// The caller has the run's ids as soon as it starts: the leader's, and
// the group's it leads, which ends with it.
func TestStreamHandsOverTheRunsIDsAsItStarts(t *testing.T) {
	eachWay(t, func(t *testing.T, stream streamer) {
		cmd := runner.Command{Name: "sh", Args: []string{"-c", `echo $$; ps -o pgid= -p $$`}}
		var ids []runner.Started
		var out strings.Builder

		_, err := stream(t.Context(), cmd, &out, func(s runner.Started) { ids = append(ids, s) })

		if err != nil || len(ids) != 1 {
			t.Fatalf("Stream(%s) = %v, handing over %+v, want its ids handed over once", cmd, err, ids)
		}
		if want := fmt.Sprintf("%d\n%d", ids[0].Pid, ids[0].Group); ids[0].Pid != ids[0].Group || strings.Join(strings.Fields(out.String()), "\n") != want {
			t.Errorf("Stream(%s) said %q, handing over %+v, want its pid and group handed over, one id", cmd, out.String(), ids[0])
		}
	})
}

// An interrupt doesn't wait on OnStart: a run is stopped as its context
// ends, however long the caller holds its ids.
func TestStreamInterruptsARunWhileOnStartHoldsItsIDs(t *testing.T) {
	eachWay(t, func(t *testing.T, stream streamer) {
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

		_, err := stream(ctx, cmd, w, onStart)
		_ = w.Close()

		if !errors.Is(err, context.Canceled) {
			t.Errorf("Stream(%s) = %v, want it interrupted and context.Canceled", cmd, err)
		}
	})
}

// interrupting runs cmd streamed, both its streams as one to w, calling
// onInterrupt as Output's OnInterrupt is called.
type interrupting func(ctx context.Context, cmd runner.Command, w io.Writer, onInterrupt func()) (runner.Ending, error)

// Decision 52: as a run's context ends, its OnInterrupt is called once,
// before the interrupt is sent, streamed through a pipe or a file alike:
// the child, hearing it, finds what the call wrote already there. A run
// that ends by itself never calls it.
func TestStreamCallsOnInterruptBeforeTheChildHearsIt(t *testing.T) {
	ways := []struct {
		name string
		// ready is the way, made ready for its test.
		ready func(t *testing.T) interrupting
	}{
		{"through a pipe", func(t *testing.T) interrupting {
			t.Helper()
			return func(ctx context.Context, cmd runner.Command, w io.Writer, onInterrupt func()) (runner.Ending, error) {
				return runner.Exec{}.Stream(ctx, cmd, runner.Output{Stdout: w, Stderr: w, OnInterrupt: onInterrupt})
			}
		}},
		{"through a file", func(t *testing.T) interrupting {
			t.Helper()
			log := openLog(t, filepath.Join(t.TempDir(), "log"))
			return func(ctx context.Context, cmd runner.Command, w io.Writer, onInterrupt func()) (runner.Ending, error) {
				return runner.Exec{}.StreamFile(ctx, cmd, runner.FileOutput{File: log, Out: w, OnInterrupt: onInterrupt})
			}
		}},
	}
	for _, way := range ways {
		for _, cancelled := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, cancelled %v", way.name, cancelled), func(t *testing.T) {
				stream := way.ready(t)
				mark := filepath.Join(t.TempDir(), "mark")
				then := map[bool]string{true: "wait", false: "exit"}[cancelled]
				cmd := runner.Command{Name: "sh", Args: []string{"-c",
					`trap 'if [ -e "$1" ]; then echo marked; else echo unmarked; fi; exit 0' INT; echo ready; [ "$2" = wait ] || exit 0; while :; do sleep 0.1; done`,
					"sh", mark, then}}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				r, w := io.Pipe()
				lines := make(chan string, 8)
				go func() {
					defer close(lines)
					scanner := bufio.NewScanner(r)
					for scanner.Scan() {
						lines <- scanner.Text()
					}
				}()
				var calls atomic.Int32
				onInterrupt := func() {
					calls.Add(1)
					if err := os.WriteFile(mark, nil, 0o600); err != nil {
						t.Error(err)
					}
				}
				var (
					ending runner.Ending
					err    error
					done   = make(chan struct{})
				)
				go func() {
					defer close(done)
					ending, err = stream(ctx, cmd, w, onInterrupt)
					_ = w.Close()
				}()

				waitForLine(t, lines, "ready")
				if cancelled {
					cancel()
				}
				<-done

				var said []string
				for line := range lines {
					said = append(said, line)
				}
				want := map[bool][]string{true: {"marked"}}[cancelled]
				if wantCalls := map[bool]int32{true: 1}[cancelled]; calls.Load() != wantCalls || !slices.Equal(said, want) || ending.Signalled() != cancelled {
					t.Errorf("Stream(%s) = %v, %v, calling OnInterrupt %d times, the child saying %q; want OnInterrupt called %d times, the child saying %q",
						cmd, ending, err, calls.Load(), said, wantCalls, want)
				}
			})
		}
	}
}

// The file a run streams through keeps what the child wrote, both its
// streams in the order written, after what it held: the caller gets the
// same, to the last line, written as the child exits with no newline.
func TestStreamFileKeepsTheChildsOutputInItsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	const held = "an earlier run's line\n"
	if err := os.WriteFile(path, []byte(held), 0o600); err != nil {
		t.Fatal(err)
	}
	log := openLog(t, path)
	cmd := runner.Command{Name: "sh", Args: []string{"-c",
		`i=0; while [ $i -lt 2000 ]; do echo "out $i"; echo "err $i" >&2; i=$((i+1)); done; printf 'last, no newline'`}}
	var want strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&want, "out %d\nerr %d\n", i, i)
	}
	want.WriteString("last, no newline")
	var out bytes.Buffer

	_, err := runner.Exec{}.StreamFile(t.Context(), cmd, runner.FileOutput{File: log, Out: &out})

	if err != nil || out.String() != want.String() {
		t.Errorf("StreamFile(%s) = %v, handing over %d bytes, want nil and the %d it wrote", cmd, err, out.Len(), want.Len())
	}
	if kept, err := os.ReadFile(path); err != nil || string(kept) != held+want.String() {
		t.Errorf("StreamFile(%s) left its file %d bytes, %v, want what it held then the %d the child wrote", cmd, len(kept), err, want.Len())
	}
}

// What a run leaves behind has its grace once terminated, and what it
// writes then is the run's output too: the file is read to its end only
// once what's left of the group has ended. The leftover has set its trap
// before the run's leader exits, and says bye a while into its grace, so
// only a read once the group has ended has it.
func TestStreamFileReadsWhatALeftoverWritesInItsGrace(t *testing.T) {
	trapped := filepath.Join(t.TempDir(), "trapped")
	cmd := runner.Command{Name: "sh", Args: []string{"-c",
		`sh -c 'trap "sleep 0.3; echo bye; exit 0" TERM; : > "$1"; while :; do sleep 0.01; done 2>/dev/null' sh "$1" & while [ ! -e "$1" ]; do sleep 0.01; done`,
		"sh", trapped}}
	var out bytes.Buffer

	ending, err := runner.Exec{}.StreamFile(t.Context(), cmd, runner.FileOutput{File: openLog(t, filepath.Join(t.TempDir(), "log")), Out: &out})

	if err != nil || out.String() != "bye\n" {
		t.Errorf("StreamFile(%s) = %v, handing over %q, want nil and the leftover's bye", cmd, err, out.String())
	}
	if !slices.Equal(ending.Left, []syscall.Signal{syscall.SIGTERM}) {
		t.Errorf("StreamFile(%s) ended what its leader left with %v, want a terminate alone", cmd, ending.Left)
	}
}

// refusing refuses every write.
type refusing struct{ err error }

func (r refusing) Write([]byte) (int, error) { return 0, r.err }

// A caller's writer that fails is handed no more, and the run's error says
// so beside the child's exit status, never inside it, so a caller never
// reads the run as one the child ended cleanly: the child runs on to its
// end, writing the rest to its file.
func TestStreamFileRunsOnPastAWriterThatFails(t *testing.T) {
	dir := t.TempDir()
	path, done := filepath.Join(dir, "log"), filepath.Join(dir, "done")
	cmd := runner.Command{Name: "sh", Args: []string{"-c", `echo first; sleep 0.2; echo second; : > "$1"; exit 3`, "sh", done}}
	full := errors.New("full")

	_, err := runner.Exec{}.StreamFile(t.Context(), cmd, runner.FileOutput{File: openLog(t, path), Out: refusing{full}})

	exit, exited := errors.AsType[*runner.ExitError](err)
	if !errors.Is(err, full) || !errors.Is(err, runner.ErrFollowFailed) || !exited || exit.Code != 3 || errors.Is(exit.Err, full) {
		t.Errorf("StreamFile(%s) through a writer that fails = %v, want its error, an ErrFollowFailed, beside the child's exit status 3", cmd, err)
	}
	_, doneErr := os.Stat(done)
	if kept, err := os.ReadFile(path); doneErr != nil || err != nil || string(kept) != "first\nsecond\n" {
		t.Errorf("StreamFile(%s) through a writer that fails: finished %v, its file %q, %v; want it finished, every line in its file", cmd, doneErr, kept, err)
	}
}

// streamParent has the test binary play the parent of
// TestStreamFileRunsOnOnceItsReaderHasDied, in the folder it names.
var streamParent = flag.String("runner.stream-parent", "", "play the parent whose run streams on past its death, in this folder")

// A run streamed through a file runs on once the process reading it has
// died, as terrace's can, a crash or a kill: the child writes on, where
// through a pipe it would die at its next write, and finishes. The parent
// dies before the child writes anything but its first line.
func TestStreamFileRunsOnOnceItsReaderHasDied(t *testing.T) {
	if *streamParent != "" {
		streamUntilKilled(t, *streamParent)
		return
	}
	dir := t.TempDir()
	release := filepath.Join(dir, "release")
	t.Cleanup(func() { _ = os.WriteFile(release, nil, 0o600) }) // a run the test gave up on ends by itself
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	parent := exec.CommandContext(t.Context(), exe, "-test.run=^TestStreamFileRunsOnOnceItsReaderHasDied$", "-runner.stream-parent="+dir)
	parent.Env = []string{"HOME=" + dir, "TMPDIR=" + dir, "PATH=/usr/bin:/bin"}
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	var group []byte
	begun := waitFor(func() bool {
		log, logErr := os.ReadFile(filepath.Join(dir, "log"))
		group, err = os.ReadFile(filepath.Join(dir, "group"))
		return logErr == nil && len(log) > 0 && err == nil
	}, 30*time.Second)
	_ = parent.Process.Kill()
	_ = parent.Wait() // killed: its status says nothing
	if !begun {
		t.Fatal("the parent's run never began")
	}
	pgid, err := strconv.Atoi(string(group))
	if err != nil {
		t.Fatalf("the run's group %q: %v", group, err)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	ended := waitFor(func() bool { return errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) }, 30*time.Second)

	var want strings.Builder
	want.WriteString("begun\n")
	for i := range 50 {
		fmt.Fprintf(&want, "line %d\n", i)
	}
	_, doneErr := os.Stat(filepath.Join(dir, "done"))
	if kept, err := os.ReadFile(filepath.Join(dir, "log")); !ended || doneErr != nil || err != nil || string(kept) != want.String() {
		t.Errorf("the run once its parent died: ended %v, finished %v, its file %q, %v; want it finished, every line in its file", ended, doneErr, kept, err)
	}
}

// streamUntilKilled plays the parent: it streams a run through dir/log,
// writing the run's group to dir/group as it starts, and waits for it,
// until the test kills it. The run writes its first line, waits for
// dir/release, then writes its lines and marks dir/done.
func streamUntilKilled(t *testing.T, dir string) {
	t.Helper()
	log := openLog(t, filepath.Join(dir, "log"))
	cmd := runner.Command{Name: "sh", Args: []string{"-c",
		`echo begun; while [ ! -e "$1" ]; do sleep 0.05; done; i=0; while [ $i -lt 50 ]; do echo "line $i"; i=$((i+1)); done; : > "$2"`,
		"sh", filepath.Join(dir, "release"), filepath.Join(dir, "done")}}
	group := func(s runner.Started) {
		written := filepath.Join(dir, "group.tmp")
		if err := os.WriteFile(written, []byte(strconv.Itoa(s.Group)), 0o600); err == nil {
			_ = os.Rename(written, filepath.Join(dir, "group")) // a group file missing fails the test
		}
	}

	_, _ = runner.Exec{}.StreamFile(t.Context(), cmd, runner.FileOutput{File: log, OnStart: group}) // killed before it returns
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
