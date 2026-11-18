package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"sync"
	"syscall"
	"time"
)

// Grace is how long a streamed run has to end after the interrupt its
// ended context sends, before its process group is killed: long enough for
// OpenTofu to finish the call it's in and write its state.
const Grace = 60 * time.Second

// outputGrace is how long a streamed run's output is read once its process
// has exited: a process it left behind holding the pipes is no reason to
// wait on.
const outputGrace = 5 * time.Second

// leftPoll is how often a run's group is checked for what's left of it
// while it has its grace to end.
const leftPoll = 100 * time.Millisecond

// Output is where a streamed run's output goes as the child writes it. One
// writer given as both takes both streams through one pipe, in the order
// the child wrote them. Each writer is written from os/exec's own
// goroutine, which nothing else reads the child's output on: a writer that
// blocks holds the child up.
type Output struct {
	Stdout, Stderr io.Writer
}

// Ending is how a streamed run ended.
type Ending struct {
	// Signals are those sent to the run as its context ended, in order:
	// none, an interrupt, or an interrupt and then a kill.
	Signals []syscall.Signal
	// Left are those sent to what the process cmd started left of its group
	// once it had exited, as a local-exec's child, or OpenTofu where
	// Terragrunt died: none where it left nothing.
	Left []syscall.Signal
}

// Signalled reports whether the run was sent a signal: a run that was is
// never a success, whatever its status, since a tool may exit 0 after one.
func (e Ending) Signalled() bool { return len(e.Signals) > 0 }

// Killed reports whether the run was killed once its grace was over, with
// no chance to say how it ended.
func (e Ending) Killed() bool { return slices.Contains(e.Signals, syscall.SIGKILL) }

// Stream runs cmd in a process group of its own, writing its output to out
// as it comes, and returns once the run has ended and its output is
// written. When ctx ends, the process cmd started gets an interrupt, which
// it passes on to its own children, as Terragrunt does, and its whole group
// a kill if it hasn't ended within Grace; the run's error then holds ctx's.
// Once that process has exited, what it left of its group is ended: killed
// on a cancelled run, else interrupted, then killed if anything's still
// there after Grace. A run that exits non-zero is an *ExitError.
func (x Exec) Stream(ctx context.Context, cmd Command, out Output) (Ending, error) {
	if err := ctx.Err(); err != nil {
		return Ending{}, fmt.Errorf("%s: %w", cmd.Name, err)
	}
	c := exec.Command(cmd.Name, cmd.Args...) //nolint:noctx // ctx ends the run through stop, which exec.CommandContext can't do
	c.Dir = cmd.Dir
	c.Env = cmd.environ()
	c.Stdout, c.Stderr = out.Stdout, out.Stderr
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.WaitDelay = outputGrace
	if err := c.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return Ending{}, fmt.Errorf("%s: %w", cmd.Name, ErrNotFound)
		}
		return Ending{}, fmt.Errorf("run %s: %w", cmd.Name, err)
	}
	done := make(chan struct{})
	pid := c.Process.Pid
	var ending Ending
	var wg sync.WaitGroup
	wg.Go(func() { ending.Signals = stop(ctx, process(pid), processGroup(pid), done, Grace) })
	err := c.Wait()
	close(done)
	wg.Wait()
	leftGrace := Grace
	if ending.Signalled() {
		leftGrace = 0 // a cancelled run has had its grace
	}
	ending.Left = endLeft(processGroup(pid), leftGrace)
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // the process exited 0; what it left holding its output is ended above
	}
	switch {
	case ending.Signalled():
		return ending, fmt.Errorf("%s: %w", cmd.Name, errors.Join(ctx.Err(), err))
	case err == nil:
		return ending, nil
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return ending, &ExitError{Code: exit.ExitCode(), Err: err}
	}
	return ending, fmt.Errorf("run %s: %w", cmd.Name, err)
}

// signaller signals a process, or a group of them.
type signaller interface {
	Signal(sig syscall.Signal) error
}

// process is the process whose id it is.
type process int

// Signal sends sig to the process alone.
func (p process) Signal(sig syscall.Signal) error {
	return syscall.Kill(int(p), sig)
}

// processGroup is the process group whose leader's id it is.
type processGroup int

// Signal sends sig to every process in the group.
func (g processGroup) Signal(sig syscall.Signal) error {
	return syscall.Kill(-int(g), sig)
}

// stop waits for done to close, the run's leader having ended and been
// reaped. Should ctx end first, it interrupts the leader alone, since one
// interrupt from it and another from the leader would reach its children
// twice, and OpenTofu takes a second as a call to stop at once. It kills
// the group if done hasn't closed within grace. It returns the signals that
// reached the run: one refused by a process already gone was never sent.
func stop(ctx context.Context, leader, group signaller, done <-chan struct{}, grace time.Duration) []syscall.Signal {
	select {
	case <-done:
		return nil
	case <-ctx.Done():
	}
	var sent []syscall.Signal
	if leader.Signal(syscall.SIGINT) == nil {
		sent = append(sent, syscall.SIGINT)
	}
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		if group.Signal(syscall.SIGKILL) == nil {
			sent = append(sent, syscall.SIGKILL)
		}
		<-done
	}
	return sent
}

// endLeft ends what a run's leader left of its group once it has exited:
// with an interrupt, then a kill where anything's still there after
// grace, or with no grace a kill at once. It returns the signals that
// reached the group: none where nothing's left.
func endLeft(group signaller, grace time.Duration) []syscall.Signal {
	if group.Signal(0) != nil {
		return nil
	}
	var sent []syscall.Signal
	send := func(sig syscall.Signal) {
		if group.Signal(sig) == nil {
			sent = append(sent, sig)
		}
	}
	if grace > 0 {
		send(syscall.SIGINT)
		if goneWithin(group, grace) {
			return sent
		}
	}
	send(syscall.SIGKILL)
	return sent
}

// goneWithin reports whether nothing's left of group within grace.
func goneWithin(group signaller, grace time.Duration) bool {
	deadline := time.Now().Add(grace)
	for group.Signal(0) == nil {
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(leftPoll)
	}
	return true
}
