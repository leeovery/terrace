package runner_test

import (
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/runner"
)

// The test binary runs again as the parts TestDetachedProcessOutlivesItsParent
// needs: the parent that detaches a process, handing it a file, and that
// process.
var (
	detachPart = flag.String("runner.detach", "", "the part to play: parent or child")
	detachDir  = flag.String("runner.dir", "", "the folder the parts share")
)

// Variables of the parent's environment, which the child must not get, and
// of the one the parent names for it.
const (
	inherited = "TERRACE_DETACH_INHERITED"
	named     = "TERRACE_DETACH_NAMED"
)

// detachedReport is what the detached child says of itself.
type detachedReport struct {
	OwnSession bool   `json:"own_session"`
	NullInOut  bool   `json:"null_in_out"`
	Folder     string `json:"folder"`
	Named      bool   `json:"named"`
	Inherited  bool   `json:"inherited"`
	// Handed is whether its fd 3 is the file its parent handed it.
	Handed bool `json:"handed"`
}

// 4.1.5, 4.8.7: a process detached outlives the command that started it,
// in a session of its own and the folder named for it, with no stream of
// its parent's, its stderr on the file named for it, exactly the
// environment named for it, and the file it was handed as its fd 3.
func TestDetachedProcessOutlivesItsParent(t *testing.T) {
	switch *detachPart {
	case "parent":
		detachAChild(t)
		return
	case "child":
		reportAndHold(t)
		return
	}
	// Physical, as the child's working folder reads: a Mac's temporary
	// folder sits behind the /var link.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mkdir(t, filepath.Join(dir, "work"))
	parent := playAgain(t, "parent", dir)
	parent.Env = append(parent.Env, inherited+"=1")

	// The child holds no stream of the parent's, so this returns once the
	// parent exits, however long the child runs.
	out, err := parent.Output()
	if err != nil {
		t.Fatalf("the parent: %v\n%s", err, out)
	}
	pid := parentSaid(t, out)
	release := filepath.Join(dir, "release")
	t.Cleanup(func() {
		_ = os.WriteFile(release, nil, 0o600) // the child ends, where it's still there
		if !gone(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	report := readReport(t, filepath.Join(dir, "report"))

	want := detachedReport{OwnSession: true, NullInOut: true, Folder: filepath.Join(dir, "work"), Named: true, Handed: true}
	if report != want {
		t.Errorf("the detached child said %+v, want %+v", report, want)
	}
	if stderr, err := os.ReadFile(filepath.Join(dir, "stderr")); err != nil || string(stderr) != "held\n" {
		t.Errorf("the detached child's stderr file holds %q, %v, want its words", stderr, err)
	}
	if err := syscall.Kill(pid, 0); err != nil {
		t.Errorf("the detached child %d, once its parent exited: %v, want it running", pid, err)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !gone(pid) {
		t.Errorf("the detached child %d, released, is still running", pid)
	}
}

// 4.1.6: an fd terrace inherited without close-on-exec, as a harness's pipe
// can be, never reaches the detached process, so the pipe's reader sees its
// end once terrace's copy closes, not once the run ends.
func TestDetachPassesOnNoFdButThoseItsHanded(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }() // read only
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, w.Fd(), syscall.F_SETFD, 0); errno != 0 {
		t.Fatal(errno)
	}
	started, err := runner.Exec{}.Detach(t.Context(), detached(t, runner.Command{Name: "/bin/sleep", Args: []string{"30"}}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(started.Pid, syscall.SIGKILL) })
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}

	_, err = io.ReadAll(r)

	if err != nil {
		t.Errorf("reading a pipe whose write end terrace inherited, once closed: %v, want its end, the detached process holding none", err)
	}
}

func TestDetachRefusesACommandItCantStart(t *testing.T) {
	cmd := runner.Command{Name: "terrace-no-such-binary"}

	_, err := runner.Exec{}.Detach(t.Context(), detached(t, cmd))

	if !errors.Is(err, runner.ErrNotStarted) || !errors.Is(err, runner.ErrNotFound) {
		t.Errorf("Detach(%s) error = %v, want ErrNotStarted and ErrNotFound", cmd, err)
	}
}

// 4.1.5: a detached process is given a folder to run in and a file for its
// stderr, or it doesn't start.
func TestDetachRefusesAProcessWithNoFolderOrStderr(t *testing.T) {
	tests := []struct {
		name string
		edit func(*runner.Detached)
	}{
		{"no folder", func(d *runner.Detached) { d.Command.Dir = "" }},
		{"no stderr", func(d *runner.Detached) { d.Stderr = nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := detached(t, runner.Command{Name: "/bin/sleep", Args: []string{"30"}})
			tt.edit(&d)

			_, err := runner.Exec{}.Detach(t.Context(), d)

			if !errors.Is(err, runner.ErrNotStarted) || !errors.Is(err, runner.ErrIncompleteDetach) {
				t.Errorf("Detach() with %s error = %v, want ErrNotStarted and ErrIncompleteDetach", tt.name, err)
			}
		})
	}
}

// detached is cmd to start detached, in a folder of its own, its stderr on
// a file there.
func detached(t *testing.T, cmd runner.Command) runner.Detached {
	t.Helper()
	cmd.Dir = t.TempDir()
	return runner.Detached{Command: cmd, Stderr: create(t, filepath.Join(cmd.Dir, "stderr"))}
}

// playAgain is a command that runs this test binary again as part, in dir,
// with an environment of a throwaway home alone, which the tests' guard
// needs.
func playAgain(t *testing.T, part, dir string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), exe, partArgs(part, dir)...)
	cmd.Env = partEnv(dir)
	return cmd
}

func partArgs(part, dir string, flags ...string) []string {
	return append([]string{"-test.run=^TestDetachedProcessOutlivesItsParent$", "-runner.detach=" + part, "-runner.dir=" + dir}, flags...)
}

func partEnv(dir string) []string {
	return []string{"HOME=" + dir, "TMPDIR=" + dir}
}

// detachAChild plays the parent: it detaches the child, handing it a file
// of the parts' folder, and says the child's pid.
func detachAChild(t *testing.T) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	handed := create(t, filepath.Join(*detachDir, "handed"))
	stderr := create(t, filepath.Join(*detachDir, "stderr"))
	started, err := runner.Exec{}.Detach(t.Context(), runner.Detached{
		Command: runner.Command{
			Dir:  filepath.Join(*detachDir, "work"),
			Name: exe,
			Args: partArgs("child", *detachDir),
			Env:  append(partEnv(*detachDir), named+"=1"),
		},
		Stderr: stderr,
		Files:  []*os.File{handed},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(handed.Close(), stderr.Close()); err != nil {
		t.Fatal(err)
	}
	fmt.Println(started.Pid)
}

// reportAndHold plays the detached process: it says a word on its stderr,
// reports on itself, and holds on until it's released.
func reportAndHold(t *testing.T) {
	t.Helper()
	if _, err := syscall.Write(2, []byte("held\n")); err != nil {
		t.Fatal(err)
	}
	sid, err := syscall.Getsid(0)
	if err != nil {
		t.Fatal(err)
	}
	folder, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	report := detachedReport{
		OwnSession: sid == os.Getpid(),
		NullInOut:  nullInOut(t),
		Folder:     folder,
		Named:      hasVariable(named),
		Inherited:  hasVariable(inherited),
		Handed:     sameFile(t, 3, filepath.Join(*detachDir, "handed")),
	}
	b, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	written := filepath.Join(*detachDir, "report.tmp")
	if err := os.WriteFile(written, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(written, filepath.Join(*detachDir, "report")); err != nil {
		t.Fatal(err)
	}
	waitFor(func() bool {
		_, err := os.Stat(filepath.Join(*detachDir, "release"))
		return err == nil
	}, time.Minute)
}

// sameFile reports whether fd is open on the file at path.
func sameFile(t *testing.T, fd int, path string) bool {
	t.Helper()
	var open, named syscall.Stat_t
	if err := syscall.Stat(path, &named); err != nil {
		t.Fatal(err)
	}
	return syscall.Fstat(fd, &open) == nil && open.Dev == named.Dev && open.Ino == named.Ino
}

// nullInOut reports whether stdin and stdout are each the null device.
func nullInOut(t *testing.T) bool {
	t.Helper()
	var null syscall.Stat_t
	if err := syscall.Stat(os.DevNull, &null); err != nil {
		t.Fatal(err)
	}
	for fd := range 2 {
		var st syscall.Stat_t
		if err := syscall.Fstat(fd, &st); err != nil || st.Rdev != null.Rdev || st.Mode&syscall.S_IFMT != syscall.S_IFCHR {
			return false
		}
	}
	return true
}

func hasVariable(name string) bool {
	_, ok := syscall.Getenv(name)
	return ok
}

func parentSaid(t *testing.T, out []byte) int {
	t.Helper()
	line, _, _ := strings.Cut(string(out), "\n")
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("the parent said %q, want the child's pid", line)
	}
	return pid
}

func readReport(t *testing.T, path string) detachedReport {
	t.Helper()
	var b []byte
	if !waitFor(func() bool {
		var err error
		b, err = os.ReadFile(path)
		return err == nil
	}, 10*time.Second) {
		t.Fatal("the detached child never reported")
	}
	var r detachedReport
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatalf("the detached child's report %s: %v", b, err)
	}
	return r
}

func create(t *testing.T, path string) *os.File {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() }) // closed already, where the test closed it
	return f
}

func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
}

// gone reports whether the process pid has ended and been reaped, waiting
// a while for the system to reap it.
func gone(pid int) bool {
	return waitFor(func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }, 5*time.Second)
}

// waitFor reports whether cond holds within d, asked every few
// milliseconds: what it waits on is another process, which no bubble's
// clock can drive.
func waitFor(cond func() bool, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
	return true
}
