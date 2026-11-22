package terminal

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// child is the part a test binary run by the Ctrl-Z tests plays on a
// pseudo-terminal of the test's own: the view, or the shell that runs it.
var child = flag.String("terminal-child", "", "the part this test binary plays, run on a pseudo-terminal of a test's own")

// The parts a child plays.
const (
	partView  = "view"
	partShell = "shell"
)

// TestTerminalChild is the process a Ctrl-Z test runs, playing the part
// child names.
func TestTerminalChild(t *testing.T) {
	switch *child {
	case partView:
		playView()
	case partShell:
		playShell()
	default:
		t.Skip("the process the Ctrl-Z tests run")
	}
}

// playView is a view on the terminal at fd 0, saying on it what it finds
// at each step, where the test reads it: it takes Ctrl-Z, opens keys,
// answers a Ctrl-Z, puts them back and hands Ctrl-Z back, then waits on a
// line typed.
func playView() {
	tty := os.NewFile(0, "tty")
	say := func(s string) { _, _ = tty.WriteString(s + "\n") } // the test reads it, or fails there
	stops := TakeStops(tty)
	keys, err := OpenKeys(tty, tty, AskAttributes)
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
	say("went on")
	if set, err := unix.IoctlGetTermios(0, unix.TIOCGETA); err == nil && set.Lflag&unix.ICANON == 0 {
		say("set")
	}
	if err := keys.Close(); err != nil {
		say("close: " + err.Error())
	}
	stops.Release()
	say("released")
	if _, err := bufio.NewReader(tty).ReadString('\n'); err != nil {
		say("read: " + err.Error())
		return
	}
	say("done")
}

// playShell is a shell with job control on the terminal at fd 0: it runs
// the view in a group of its own in the terminal's foreground, so the
// view's group isn't orphaned, and says on stdout the view's pid, each
// time it stops, and how it ends.
func playShell() {
	out := os.NewFile(1, "stdout")
	exe, err := os.Executable()
	if err != nil {
		_, _ = fmt.Fprintln(out, "shell:", err)
		return
	}
	cmd := exec.Command(exe, "-test.run=^TestTerminalChild$", "-terminal-child="+partView) //nolint:noctx // the test that runs the shell kills it, and the view with it
	tty := os.NewFile(0, "tty")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	cmd.SysProcAttr = &syscall.SysProcAttr{Foreground: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		_, _ = fmt.Fprintln(out, "shell:", err)
		return
	}
	pid := cmd.Process.Pid
	_, _ = fmt.Fprintln(out, "pid", pid)
	for {
		var ws unix.WaitStatus
		if _, err := unix.Wait4(pid, &ws, unix.WUNTRACED, nil); err != nil {
			_, _ = fmt.Fprintln(out, "shell:", err)
			return
		}
		if stopped(ws) {
			_, _ = fmt.Fprintln(out, "stopped")
			continue
		}
		_, _ = fmt.Fprintln(out, "exited", ws.ExitStatus())
		return
	}
}

// stopped reports whether ws is a stopped process's: WaitStatus.Stopped
// leaves out a stop by SIGSTOP on macOS, which is the one Ctrl-Z sends
// here.
func stopped(ws unix.WaitStatus) bool { return ws&0x7f == 0x7f }

// lines are the lines r gives, a channel of them, closed as r ends. Each
// switch of bracketed paste comes as a line of its own before what
// follows it, "paste on" or "paste off".
func lines(r io.Reader) <-chan string {
	c := make(chan string, 64)
	go func() {
		defer close(c)
		for sc := bufio.NewScanner(r); sc.Scan(); {
			for _, line := range switches(strings.TrimRight(sc.Text(), "\r")) {
				c <- line
			}
		}
	}()
	return c
}

// switches is line with each switch of bracketed paste taken out as a
// line of its own, in order.
func switches(line string) []string {
	var out []string
	for {
		on, off := strings.Index(line, string(pasteOn)), strings.Index(line, string(pasteOff))
		switch {
		case on < 0 && off < 0:
			return append(out, line)
		case off < 0 || on >= 0 && on < off:
			out, line = append(out, "paste on"), line[:on]+line[on+len(pasteOn):]
		default:
			out, line = append(out, "paste off"), line[:off]+line[off+len(pasteOff):]
		}
	}
}

// expect waits for a line of c starting want, and is it; a child that
// says something else gone wrong, ends, or says nothing in 10 seconds
// fails the test.
func expect(t *testing.T, c <-chan string, want string) string {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case line, ok := <-c:
			switch {
			case !ok:
				t.Fatalf("the child ended before saying %q", want)
			case strings.HasPrefix(line, want):
				return line
			case strings.Contains(line, ": "):
				t.Fatalf("the child said %q, want %q", line, want)
			}
		case <-timeout:
			t.Fatalf("the child said no %q within 10 seconds", want)
		}
	}
}

// typeIn types s at the terminal, as the person would.
func typeIn(t *testing.T, other *os.File, s string) {
	t.Helper()
	if _, err := other.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

// childProcess is a child a Ctrl-Z test runs: its command, the view it
// runs in turn where it's the shell, and whether the test has reaped it.
type childProcess struct {
	cmd    *exec.Cmd
	view   int
	reaped bool
}

// kill ends the child and its view where the test hasn't reaped them, so
// none is left stopped.
func (c *childProcess) kill() {
	if c.reaped {
		return
	}
	_ = c.cmd.Process.Kill() // a child gone wrong ends
	if c.view > 0 {
		_ = unix.Kill(c.view, unix.SIGKILL)
	}
}

// start runs this test binary as part, the pseudo-terminal tty its
// controlling terminal in a session of its own, and stdout where given,
// else the terminal. A watchdog kills it past 20 seconds, and the test's
// end does where the test didn't reap it.
func start(t *testing.T, tty *os.File, part string, stdout io.Writer) *childProcess {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestTerminalChild$", "-terminal-child="+part) //nolint:noctx // the watchdog kills it, and its view: a context would kill the shell alone
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	if stdout != nil {
		cmd.Stdout = stdout
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := &childProcess{cmd: cmd}
	watchdog := time.AfterFunc(20*time.Second, c.kill)
	t.Cleanup(func() {
		watchdog.Stop()
		c.kill()
	})
	return c
}

// Ctrl-Z typed at the terminal, taken by a view in a shell's job, puts the
// terminal back before the view stops, bracketed paste off, and sets it
// again once continued in the foreground, paste on; once the view is gone,
// Ctrl-Z still stops the process, as it would with no view at all.
func TestCtrlZStopsTheViewWithTheTerminalPutBack(t *testing.T) {
	tty, other := pty(t)
	pipe, shellOut := io.Pipe()
	shell := start(t, tty, partShell, shellOut)
	fromShell, fromTerminal := lines(pipe), lines(other)
	defer func() { _ = shellOut.Close() }() // ends the reading of it

	view, err := strconv.Atoi(strings.TrimPrefix(expect(t, fromShell, "pid "), "pid "))
	if err != nil {
		t.Fatal(err)
	}
	shell.view = view
	expect(t, fromTerminal, "paste on")
	expect(t, fromTerminal, "ready")
	typeIn(t, other, "\x1a")
	expect(t, fromShell, "stopped")
	if back, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TIOCGETA); err != nil || back.Lflag&unix.ICANON == 0 {
		t.Errorf("stopped, the terminal's lflag is %#x (%v), want it put back, ICANON set", back.Lflag, err)
	}
	if err := unix.Kill(view, unix.SIGCONT); err != nil {
		t.Fatal(err)
	}
	expect(t, fromTerminal, "paste off")
	expect(t, fromTerminal, "paste on")
	expect(t, fromTerminal, "went on")
	expect(t, fromTerminal, "set")
	expect(t, fromTerminal, "paste off")
	expect(t, fromTerminal, "released")
	typeIn(t, other, "\x1a")
	expect(t, fromShell, "stopped")
	if err := unix.Kill(view, unix.SIGCONT); err != nil {
		t.Fatal(err)
	}
	typeIn(t, other, "go\n")
	expect(t, fromTerminal, "done")
	expect(t, fromShell, "exited 0")
	err = shell.cmd.Wait()
	shell.reaped = true
	if err != nil {
		t.Errorf("the shell ended: %v", err)
	}
}

// A view whose group is orphaned, as a tmux pane's or an ssh session's
// first process is, drops Ctrl-Z as the system would, since nothing could
// continue it, and goes on; once the view is gone, Ctrl-Z is dropped still.
func TestCtrlZInAnOrphanedGroupIsDropped(t *testing.T) {
	tty, other := pty(t)
	view := start(t, tty, partView, nil)
	fromTerminal := lines(other)

	expect(t, fromTerminal, "ready")
	typeIn(t, other, "\x1a")
	expect(t, fromTerminal, "went on")
	expect(t, fromTerminal, "set")
	expect(t, fromTerminal, "released")
	typeIn(t, other, "\x1a")
	typeIn(t, other, "go\n")
	expect(t, fromTerminal, "done")
	var ws unix.WaitStatus
	if _, err := unix.Wait4(view.cmd.Process.Pid, &ws, unix.WUNTRACED, nil); err != nil {
		t.Fatal(err)
	}
	view.reaped = ws.Exited()
	if !ws.Exited() || ws.ExitStatus() != 0 {
		t.Errorf("the view ended %#x, want it exited cleanly, never stopped", ws)
	}
}

// A process not in a terminal's foreground opens no keys: setting the
// terminal from the background would stop it.
func TestKeysAreNotOpenedFromTheBackground(t *testing.T) {
	t.Parallel()
	tty, _ := pty(t)
	if _, err := OpenKeys(tty, tty, AskBackground); !errors.Is(err, ErrBackground) {
		t.Errorf("OpenKeys() from outside the terminal's foreground = %v, want %v", err, ErrBackground)
	}
}
