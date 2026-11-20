package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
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
	// OnStart, where it's set, gets the run's process ids as soon as it
	// has started: what ends the run's group should terrace die before it
	// does. It's called on the goroutine Stream runs on, alongside the
	// writes of the run's output, and must not block: the run is already
	// going, and its interrupt doesn't wait on it.
	OnStart func(Started)
	// OnInterrupt, where it's set, is called as ctx's end has the run
	// interrupted, just before its interrupt is sent: what records that
	// it's sent, so that nothing sends it a second (decision 52). It's
	// called on a goroutine of the run's own, and the interrupt waits on
	// it.
	OnInterrupt func()
}

// Started is a started run's process ids: its leader's, and the group's
// it leads.
type Started struct {
	Pid, Group int
}

// Ending is how a streamed run ended.
type Ending struct {
	// Signals are those sent to the run as its context ended, in order:
	// none, an interrupt, or an interrupt and then a kill.
	Signals []syscall.Signal
	// Left are those sent to what the process cmd started left of its group
	// once it had exited, as a local-exec's child, or OpenTofu where
	// Terragrunt died: none where it left nothing, else a terminate, then
	// a kill where anything's still there after its grace.
	Left []syscall.Signal
}

// Signalled reports whether the run was sent a signal: a run that was is
// never a success, whatever its status, since a tool may exit 0 after one.
func (e Ending) Signalled() bool { return len(e.Signals) > 0 }

// Killed reports whether the run was killed once its grace was over, with
// no chance to say how it ended.
func (e Ending) Killed() bool { return slices.Contains(e.Signals, syscall.SIGKILL) }

// Stream runs cmd in a session and process group of its own, writing its
// output to out as it comes, through pipes, and returns once the run has
// ended and its output is written. When ctx ends, the process cmd started
// gets an interrupt, which it passes on to its own children, as Terragrunt
// does, and its whole group a kill if it hasn't ended within Grace; the
// run's error then holds ctx's. Once that process has exited, what it left
// of its group is ended: killed on a cancelled run, else terminated, then
// killed if anything's still there after Grace. A run that exits non-zero
// is an *ExitError, and one that never started ErrNotStarted.
//
// A pipe dies with its reader: should terrace die first, the child dies at
// its next write, and so does a child of its own writing to it. A run that
// must outlive terrace streams through a file (StreamFile).
func (x Exec) Stream(ctx context.Context, cmd Command, out Output) (Ending, error) {
	return x.run(ctx, cmd, pipes{stdout: out.Stdout, stderr: out.Stderr}, hooks{out.OnStart, out.OnInterrupt}, Grace)
}

// hooks are what a run calls as it goes: Output's OnStart and OnInterrupt.
type hooks struct {
	onStart     func(Started)
	onInterrupt func()
}

// output is how a run's output reaches its caller.
type output interface {
	// wire gives c, before it starts, what it writes its output to.
	wire(c *exec.Cmd)
	// follow hands the caller what the run writes until ended closes, as
	// what's left of the run's group has ended, then what's left of it,
	// and returns once it has.
	follow(ended <-chan struct{}) error
}

// pipes are a run's output through pipes, which os/exec reads itself,
// handing each stream to its writer.
type pipes struct {
	stdout, stderr io.Writer
}

func (p pipes) wire(c *exec.Cmd) {
	c.Stdout, c.Stderr = p.stdout, p.stderr
	c.WaitDelay = outputGrace
}

// follow returns at once: the pipes are read to their end, or given up on
// after outputGrace, before Wait returns.
func (pipes) follow(<-chan struct{}) error { return nil }

// run runs cmd as Stream does, its output as out wires it, h called as it
// goes, and grace the time an interrupted run, and what a run leaves, has
// to end before it's killed.
func (x Exec) run(ctx context.Context, cmd Command, out output, h hooks, grace time.Duration) (Ending, error) {
	if err := startable(ctx, cmd); err != nil {
		return Ending{}, err
	}
	c := exec.Command(cmd.Name, cmd.Args...) //nolint:noctx // ctx ends the run through stop, which exec.CommandContext can't do
	c.Dir = cmd.Dir
	c.Env = cmd.environ()
	out.wire(c)
	// A session of its own makes the process its group's leader too, with
	// no controlling terminal: a group in the background of terrace's
	// terminal would stop the moment a child read it.
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return Ending{}, notStarted(cmd, err)
	}
	group := processGroup(c.Process.Pid)
	done, gone := make(chan struct{}), make(chan struct{})
	var ending Ending
	var followErr error
	var stopping, following sync.WaitGroup
	var lead signaller = leader{c.Process}
	if h.onInterrupt != nil {
		lead = heralded{lead, h.onInterrupt}
	}
	stopping.Go(func() { ending.Signals = stop(ctx, lead, group, done, grace) })
	following.Go(func() { followErr = out.follow(gone) })
	if h.onStart != nil {
		h.onStart(Started{Pid: c.Process.Pid, Group: int(group)})
	}
	err := c.Wait()
	close(done)
	stopping.Wait()
	if ending.Signalled() {
		grace = 0 // a cancelled run has had its grace
	}
	ending.Left = endLeft(group, grace)
	close(gone)
	following.Wait()
	return ending, errors.Join(ended(ctx, cmd, ending, err), followErr)
}

// startable is nil where a run of cmd may start, else the error of one
// whose context has already ended, which never starts.
func startable(ctx context.Context, cmd Command) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%s: %w: %w", cmd.Name, ErrNotStarted, err)
	}
	return nil
}

// notStarted is the error of cmd's process that failed to start with err.
func notStarted(cmd Command, err error) error {
	if errors.Is(err, exec.ErrNotFound) {
		return fmt.Errorf("%s: %w: %w", cmd.Name, ErrNotStarted, ErrNotFound)
	}
	return fmt.Errorf("run %s: %w: %w", cmd.Name, ErrNotStarted, err)
}

// ended is the error of a run of cmd that ended as ending says, with err.
func ended(ctx context.Context, cmd Command, ending Ending, err error) error {
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil // the process exited 0; what it left holding its output is ended by then
	}
	switch {
	case ending.Signalled():
		return fmt.Errorf("%s: %w", cmd.Name, errors.Join(ctx.Err(), err))
	case err == nil:
		return nil
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return &ExitError{Code: exit.ExitCode(), Err: err}
	}
	return fmt.Errorf("run %s: %w", cmd.Name, err)
}

// signaller signals a process, or a group of them.
type signaller interface {
	Signal(sig syscall.Signal) error
}

// leader is the process a run started, signalled through os.Process,
// which refuses a signal once Wait has marked the process done. On darwin
// Go marks it so just after reaping it, so a signal sent in that brief
// window could reach another process given its id since.
type leader struct {
	p *os.Process
}

// Signal sends sig to the leader alone.
func (l leader) Signal(sig syscall.Signal) error {
	return l.p.Signal(sig)
}

// heralded is a run's leader whose interrupt is heralded: onInterrupt is
// called just before one is sent it.
type heralded struct {
	signaller
	onInterrupt func()
}

// Signal sends sig, an interrupt heralded first.
func (h heralded) Signal(sig syscall.Signal) error {
	if sig == syscall.SIGINT {
		h.onInterrupt()
	}
	return h.signaller.Signal(sig)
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
// the group if done hasn't closed within grace, while the leader is
// there: until it's reaped its zombie holds the group's id, so no other
// group can have it. It returns the signals that reached the run: one
// refused by a process already gone was never sent.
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
		if leader.Signal(0) == nil && group.Signal(syscall.SIGKILL) == nil {
			sent = append(sent, syscall.SIGKILL)
		}
		<-done
	}
	return sent
}

// endLeft ends what a run's leader left of its group once it has exited:
// with a terminate, then a kill where anything's still there after grace,
// or with no grace a kill at once. A terminate, not an interrupt: a
// shell's background job, as a local-exec's, ignores interrupts, and
// OpenTofu stops on a terminate as gracefully as on an interrupt. Once
// terminated, what's left has its grace whole: killing OpenTofu mid-apply
// can leave its state's lock held and a resource half made. Each signal
// goes to a group just found there, whose id no other group can have
// while it's there. It returns the signals that reached the group: none
// where nothing's left.
func endLeft(group signaller, grace time.Duration) []syscall.Signal {
	if group.Signal(0) != nil {
		return nil
	}
	var sent []syscall.Signal
	send := func(sig syscall.Signal) {
		if group.Signal(0) == nil && group.Signal(sig) == nil {
			sent = append(sent, sig)
		}
	}
	if grace > 0 {
		send(syscall.SIGTERM)
		if goneWithin(group, grace) {
			return sent
		}
	}
	send(syscall.SIGKILL)
	return sent
}

// goneWithin reports whether nothing's left of group within grace.
func goneWithin(group signaller, grace time.Duration) bool {
	ticker := time.NewTicker(leftPoll)
	defer ticker.Stop()
	timer := time.NewTimer(grace)
	defer timer.Stop()
	for group.Signal(0) == nil {
		select {
		case <-ticker.C:
		case <-timer.C:
			return false
		}
	}
	return true
}
