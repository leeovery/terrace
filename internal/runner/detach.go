package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

// Detached is a process to start detached.
type Detached struct {
	// Command is what runs. Its Dir is needed, so the process never keeps
	// terrace's own folder, which may be a worktree removed while it runs.
	Command Command
	// Stderr is the file the process writes its errors to, so a crash
	// leaves its words. It's needed.
	Stderr *os.File
	// Files are handed to the process after stderr, as fds 3, 4 and on, in
	// order.
	Files []*os.File
}

// ErrIncompleteDetach is returned, wrapped, for a Detached with no folder
// to run in or no file for its stderr.
var ErrIncompleteDetach = errors.New("a detached process needs a folder to run in and a file for its stderr")

// Detach starts d's process to outlive terrace, as a run's own process does
// (spec 4.1.5, 4.8.7), and returns once it has started, never waiting for
// it to end. It runs in a session of its own, so no hangup or signal sent
// to terrace's terminal or group reaches it, with stdin and stdout on the
// null device, stderr on d.Stderr, exactly its command's environment, PWD
// aside, and no fd of terrace's but d.Files: the caller closes its own
// copies of those once Detach returns. Should it end while terrace still
// runs, it's reaped, so it leaves no zombie. A start that fails is
// ErrNotStarted, and nothing ran.
func (x Exec) Detach(ctx context.Context, d Detached) (Started, error) {
	cmd := d.Command
	if cmd.Dir == "" || d.Stderr == nil {
		return Started{}, fmt.Errorf("%s: %w: %w", cmd.Name, ErrNotStarted, ErrIncompleteDetach)
	}
	if err := ctx.Err(); err != nil {
		return Started{}, fmt.Errorf("%s: %w: %w", cmd.Name, ErrNotStarted, err)
	}
	c := exec.Command(cmd.Name, cmd.Args...) //nolint:noctx // the process outlives ctx, which only refuses a start
	c.Dir = cmd.Dir
	c.Env = cmd.environ()
	c.Stderr = d.Stderr
	c.ExtraFiles = d.Files
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := closeOnExec(append([]*os.File{d.Stderr}, d.Files...)); err != nil {
		return Started{}, fmt.Errorf("%s: %w: %w", cmd.Name, ErrNotStarted, err)
	}
	if err := c.Start(); err != nil {
		return Started{}, notStarted(cmd, err)
	}
	go func() { _ = c.Wait() }() // its status is no one's to read: it reaps the process alone
	return Started{Pid: c.Process.Pid, Group: c.Process.Pid}, nil
}

// closeOnExec marks every fd this process holds from 3 up, but those of
// keep, to close as a process it starts runs. Go opens its own so, but an
// fd terrace inherited unmarked, as a harness's pipe can be, would reach a
// detached process and stay open as long as it runs: a reader waiting for
// the pipe's end would wait for the run's.
func closeOnExec(keep []*os.File) error {
	kept := map[int]bool{}
	for _, f := range keep {
		kept[int(f.Fd())] = true
	}
	syscall.ForkLock.Lock()
	defer syscall.ForkLock.Unlock()
	entries, err := os.ReadDir("/dev/fd")
	if err != nil {
		return fmt.Errorf("list the open files: %w", err)
	}
	for _, e := range entries {
		if fd, err := strconv.Atoi(e.Name()); err == nil && fd > 2 && !kept[fd] {
			syscall.CloseOnExec(fd)
		}
	}
	return nil
}
