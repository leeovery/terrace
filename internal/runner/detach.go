package runner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// Detach starts cmd to outlive terrace, as a run's own process does
// (spec 4.1.5, 4.8.7), and returns once it has started, never waiting for
// it to end. It runs in a session of its own, so no hangup or signal sent
// to terrace's terminal or group reaches it, with stdin, stdout and stderr
// on the null device and exactly its command's environment, PWD aside.
// files are passed to it after stderr, as fds 3, 4 and on, in order: the
// caller closes its own copies once Detach returns. Should it end while
// terrace still runs, it's reaped, so it leaves no zombie. A start that
// fails is ErrNotStarted, and nothing ran.
func (x Exec) Detach(ctx context.Context, cmd Command, files []*os.File) (Started, error) {
	if err := ctx.Err(); err != nil {
		return Started{}, fmt.Errorf("%s: %w: %w", cmd.Name, ErrNotStarted, err)
	}
	c := exec.Command(cmd.Name, cmd.Args...) //nolint:noctx // the process outlives ctx, which only refuses a start
	c.Dir = cmd.Dir
	c.Env = cmd.environ()
	c.ExtraFiles = files
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return Started{}, notStarted(cmd, err)
	}
	go func() { _ = c.Wait() }() // its status is no one's to read: it reaps the process alone
	return Started{Pid: c.Process.Pid, Group: c.Process.Pid}, nil
}
