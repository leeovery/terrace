package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"syscall"
	"time"
)

// Grace is how long a streamed run's process group has to end after the
// interrupt its ended context sends, before it's killed.
const Grace = 30 * time.Second

// Output is where a streamed run's output goes as the child writes it. One
// writer given as both takes both streams through one pipe, in the order
// the child wrote them.
type Output struct {
	Stdout, Stderr io.Writer
}

// Ending is how a streamed run ended.
type Ending struct {
	// Signals are those sent to the run's process group as its context
	// ended, in order: none, an interrupt, or an interrupt and then a kill.
	Signals []syscall.Signal
}

// Signalled reports whether the run was sent a signal: a run that was is
// never a success, whatever its status, since a tool may exit 0 after one.
func (e Ending) Signalled() bool { return len(e.Signals) > 0 }

// Stream runs cmd in a process group of its own, writing its output to out
// as it comes, and returns once the run has ended and its output is
// written. When ctx ends, the group gets an interrupt, then a kill if it
// hasn't ended within Grace; the run's error then holds ctx's. A run that
// exits non-zero is an *ExitError.
func (x Exec) Stream(ctx context.Context, cmd Command, out Output) (Ending, error) {
	if err := ctx.Err(); err != nil {
		return Ending{}, fmt.Errorf("%s: %w", cmd.Name, err)
	}
	c := exec.Command(cmd.Name, cmd.Args...) //nolint:noctx // ctx ends the run through its process group, which exec.CommandContext can't signal
	c.Dir = cmd.Dir
	c.Env = append([]string{}, cmd.Env...)
	c.Stdout, c.Stderr = out.Stdout, out.Stderr
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := c.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return Ending{}, fmt.Errorf("%s: %w", cmd.Name, ErrNotFound)
		}
		return Ending{}, fmt.Errorf("run %s: %w", cmd.Name, err)
	}
	done := make(chan struct{})
	signals := make(chan []syscall.Signal)
	go func() { signals <- stop(ctx, processGroup(c.Process.Pid), done, Grace) }()
	err := c.Wait()
	close(done)
	ending := Ending{Signals: <-signals}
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

// signaller signals a group of processes.
type signaller interface {
	Signal(sig syscall.Signal) error
}

// processGroup is the process group whose leader's id it is.
type processGroup int

// Signal sends sig to every process in the group.
func (g processGroup) Signal(sig syscall.Signal) error {
	return syscall.Kill(-int(g), sig)
}

// stop waits for done to close, the run having ended. Should ctx end first,
// it interrupts g, then kills it if done hasn't closed within grace. It
// returns the signals that reached the group, once done has closed: one a
// group already gone refuses was never sent.
func stop(ctx context.Context, g signaller, done <-chan struct{}, grace time.Duration) []syscall.Signal {
	select {
	case <-done:
		return nil
	case <-ctx.Done():
	}
	var sent []syscall.Signal
	send := func(sig syscall.Signal) {
		if g.Signal(sig) == nil {
			sent = append(sent, sig)
		}
	}
	send(syscall.SIGINT)
	timer := time.NewTimer(grace)
	defer timer.Stop()
	select {
	case <-done:
		return sent
	case <-timer.C:
	}
	send(syscall.SIGKILL)
	<-done
	return sent
}
