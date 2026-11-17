package record_test

import (
	"bufio"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// handOff starts cmd holding the run's lease, as the engine hands it to the
// run's detached process, then gives the lease up in this process.
func handOff(t *testing.T, cmd *exec.Cmd, lease *record.Lease) {
	t.Helper()
	cmd.ExtraFiles = []*os.File{lease.File()}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
}

func kill(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait() // it was killed; its exit status says so
}

// 4.6.6, 4.S18: a run whose process stopped while it applied reads as failed,
// with what it was doing, and an apply of its units is no longer refused.
func TestARunWhoseProcessDiedIsClosedAsFailed(t *testing.T) {
	s := openStore(t, newClock())
	run, lease, err := s.Start(apply(api), record.Facts{})
	if err != nil {
		t.Fatal(err)
	}
	planFile(t, run, 1, api)
	appendAll(t, run, seam.UnitPlanned{Unit: api, Round: 1}, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
	if _, err := run.Approve(seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	process := exec.Command("sleep", "60")
	handOff(t, process, lease)
	if got := stateOf(t, run).State; got != seam.StateApplying {
		t.Fatalf("the run with its process alive is %s, want applying", got)
	}

	kill(t, process)

	st := stateOf(t, run)
	if st.State != seam.StateFailed || st.Finished == nil || st.Finished.StoppedWhile != seam.StateApplying {
		t.Errorf("the run once its process died is %s, closed %+v, want failed, its process stopped while applying",
			st.State, st.Finished)
	}
	if plansLeft(t, run) {
		t.Error("the run closed as failed kept its plan files, want them deleted")
	}
	startRun(t, s, apply(api))
}

func TestARunIsClosedAsFailedOnce(t *testing.T) {
	s := openStore(t, newClock())
	run, lease, err := s.Start(apply(api), record.Facts{})
	if err != nil {
		t.Fatal(err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}

	stateOf(t, run)
	stateOf(t, run)
	if _, err := s.List(); err != nil {
		t.Fatal(err)
	}

	entries, err := run.Entries()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Errorf("the record holds %d entries, want the start and one close", len(entries))
	}
}

// A tool the run's process started, left running once the process died,
// can't keep the run looking alive.
func TestAToolLeftRunningCantKeepADeadRunAlive(t *testing.T) {
	s := openStore(t, newClock())
	run, lease, err := s.Start(apply(api), record.Facts{})
	if err != nil {
		t.Fatal(err)
	}
	process := exec.Command(os.Args[0], "-test.run=^$")
	process.Env = append(os.Environ(), holderEnv+"=1")
	stdin, err := process.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin.Close() }()
	stdout, err := process.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	handOff(t, process, lease)
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("reading the tool's pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Kill(pid, syscall.SIGKILL) }()

	kill(t, process)

	if got := stateOf(t, run).State; got != seam.StateFailed {
		t.Errorf("the run once its process died, its tool still running, is %s, want failed", got)
	}
}
