//go:build integration

package runner_test

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/leeovery/terrace/internal/runner"
)

// terminalChild has the test binary play the child
// TestExecRunsWithNoControllingTerminal starts under a terminal.
var terminalChild = flag.Bool("runner.terminal-child", false, "play the child that runs under a terminal")

// A whole call that reads the terminal, as an ssh passphrase or a git
// credential prompt does, fails at once: it runs in a session of its own,
// with no controlling terminal. In a group of terrace's own session, in
// the background of its terminal, it would stop on SIGTTIN until killed.
func TestExecRunsWithNoControllingTerminal(t *testing.T) {
	if *terminalChild {
		readTheTerminal(t)
		return
	}
	terminal := openTerminal(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestExecRunsWithNoControllingTerminal$", "-runner.terminal-child")
	cmd.Stdin = terminal
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}

	out, err := cmd.CombinedOutput()

	if err != nil {
		t.Errorf("the child under a terminal: %v\n%s", err, out)
	}
}

// readTheTerminal runs a whole call that reads the terminal of the child
// it runs in, and fails unless the call fails at once.
func readTheTerminal(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := runner.Command{Name: "sh", Args: []string{"-c", "read x </dev/tty"}}
	started := time.Now()

	_, err := runner.Exec{}.Run(ctx, cmd)

	if _, exited := errors.AsType[*runner.ExitError](err); !exited || ctx.Err() != nil {
		t.Errorf("Run(%s) under a terminal = %v after %v, want it failing at once, with no terminal to read", cmd, err, time.Since(started))
	}
}

// openTerminal opens a pseudo-terminal, and is its terminal end, to
// become a child's controlling terminal. Its controller stays open as
// long as the test.
func openTerminal(t *testing.T) *os.File {
	t.Helper()
	controller, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = controller.Close() })
	fd := controller.Fd()
	for _, req := range []uintptr{syscall.TIOCPTYGRANT, syscall.TIOCPTYUNLK} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, req, 0); errno != 0 {
			t.Fatal(errno)
		}
	}
	var name [128]byte
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, syscall.TIOCPTYGNAME, uintptr(unsafe.Pointer(&name[0]))); errno != 0 {
		t.Fatal(errno)
	}
	terminal, err := os.OpenFile(string(name[:bytes.IndexByte(name[:], 0)]), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = terminal.Close() })
	return terminal
}
