package terminal

import (
	"bufio"
	"errors"
	"flag"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// child is the part a test binary run by TestCtrlZ… plays: the process on
// a terminal of its own, in its foreground.
var child = flag.String("terminal-child", "", "the part this test binary plays, run on a pseudo-terminal of a test's own")

// TestSuspendChild is the process TestCtrlZStopsTheViewWithTheTerminalPutBack
// stops: it takes Ctrl-Z, opens keys, and says what it finds at each step
// on its terminal, where the parent reads it.
func TestSuspendChild(t *testing.T) {
	if *child != "suspend" {
		t.Skip("the process TestCtrlZStopsTheViewWithTheTerminalPutBack runs")
	}
	tty := os.NewFile(0, "tty")
	say := func(s string) { _, _ = tty.WriteString(s + "\n") } // the parent reads it, or the test fails there
	stops := TakeStops(tty)
	keys, err := OpenKeys(tty, tty, AskNothing)
	if err != nil {
		say("no keys: " + err.Error())
		return
	}
	say("ready")
	<-stops.C()
	if err := stops.Suspend(keys); err != nil {
		say("suspend: " + err.Error())
		return
	}
	if set, err := unix.IoctlGetTermios(0, unix.TIOCGETA); err == nil && set.Lflag&unix.ICANON == 0 {
		say("set again")
	}
	if err := keys.Close(); err != nil {
		say("close: " + err.Error())
	}
	stops.Release()
	say("released")
	_ = unix.Kill(unix.Getpid(), unix.SIGTSTP) // the parent sees whether it stopped
	say("done")
}

// Ctrl-Z, taken by a view, puts the terminal back before the process stops,
// and sets it again once continued in the foreground; once the view is
// gone, Ctrl-Z still stops the process, as it would with no view at all.
func TestCtrlZStopsTheViewWithTheTerminalPutBack(t *testing.T) {
	tty, other := pty(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestSuspendChild$", "-terminal-child=suspend")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	watchdog := time.AfterFunc(20*time.Second, func() { _ = cmd.Process.Kill() }) // a child gone wrong ends
	defer watchdog.Stop()
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		for sc := bufio.NewScanner(other); sc.Scan(); {
			lines <- strings.TrimRight(sc.Text(), "\r")
		}
	}()
	waitFor := func(want string) {
		t.Helper()
		for line := range lines {
			if line == want {
				return
			}
			if strings.Contains(line, ": ") {
				t.Fatalf("the child said %q, want %q", line, want)
			}
		}
		t.Fatalf("the child ended before saying %q", want)
	}
	wait := func() unix.WaitStatus {
		t.Helper()
		var ws unix.WaitStatus
		if _, err := unix.Wait4(pid, &ws, unix.WUNTRACED, nil); err != nil {
			t.Fatal(err)
		}
		return ws
	}

	waitFor("ready")
	if err := unix.Kill(pid, unix.SIGTSTP); err != nil {
		t.Fatal(err)
	}
	if ws := wait(); !stopped(ws) {
		t.Fatalf("after Ctrl-Z the child is %#x, want it stopped", ws)
	}
	if back, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TIOCGETA); err != nil || back.Lflag&unix.ICANON == 0 {
		t.Errorf("stopped, the terminal's lflag is %#x (%v), want it put back, ICANON set", back.Lflag, err)
	}
	if err := unix.Kill(pid, unix.SIGCONT); err != nil {
		t.Fatal(err)
	}
	waitFor("set again")
	waitFor("released")
	if ws := wait(); !stopped(ws) {
		t.Fatalf("after Ctrl-Z with the view gone the child is %#x, want it stopped", ws)
	}
	if err := unix.Kill(pid, unix.SIGCONT); err != nil {
		t.Fatal(err)
	}
	waitFor("done")
	if ws := wait(); !ws.Exited() || ws.ExitStatus() != 0 {
		t.Errorf("the child ended %#x, want it exited cleanly", ws)
	}
}

// stopped reports whether ws is a stopped process's: WaitStatus.Stopped
// leaves out a stop by SIGSTOP on macOS, which is the one Ctrl-Z sends
// here.
func stopped(ws unix.WaitStatus) bool { return ws&0x7f == 0x7f }

// A process not in a terminal's foreground opens no keys: setting the
// terminal from the background would stop it.
func TestKeysAreNotOpenedFromTheBackground(t *testing.T) {
	t.Parallel()
	tty, _ := pty(t)
	if _, err := OpenKeys(tty, tty, AskBackground); !errors.Is(err, ErrBackground) {
		t.Errorf("OpenKeys() from outside the terminal's foreground = %v, want %v", err, ErrBackground)
	}
}
