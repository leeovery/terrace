package record_test

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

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

// deadRun starts an apply of units on s whose process has gone: its lease
// is given up at once.
func deadRun(t *testing.T, s *record.Store) *record.Run {
	t.Helper()
	run, lease, err := s.Start(apply(api), record.Facts{})
	if err != nil {
		t.Fatal(err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	return run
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
	approve(t, run, q1)
	process := exec.CommandContext(t.Context(), "sleep", "60")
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

// A cancelling run whose process stopped says what it was doing when the
// cancel landed.
func TestADeadCancellingRunSaysWhatItWasDoing(t *testing.T) {
	s := openStore(t, newClock())
	run, lease, err := s.Start(apply(api), record.Facts{})
	if err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
	approve(t, run, q1)
	if _, err := run.Cancel(seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}

	st := stateOf(t, run)

	if st.Finished == nil || st.Finished.StoppedWhile != seam.StateApplying {
		t.Errorf("the dead cancelling run's close = %+v, want it stopped while applying", st.Finished)
	}
}

// The close is dated when the death is noticed, and its time runs to then.
func TestADeadRunsCloseIsDatedWhenItsDeathIsNoticed(t *testing.T) {
	clk := newClock()
	run := deadRun(t, openStore(t, clk))
	clk.advance(45 * time.Minute)

	st := stateOf(t, run)

	noticed := epoch.Add(45 * time.Minute)
	if !st.EndedAt.Equal(noticed) || st.Finished == nil || st.Finished.Duration != 45*time.Minute {
		t.Errorf("the close = ended %v, %+v, want ended %v after 45m", st.EndedAt, st.Finished, noticed)
	}
}

func TestARunIsClosedAsFailedOnce(t *testing.T) {
	s := openStore(t, newClock())
	run := deadRun(t, s)

	stateOf(t, run)
	stateOf(t, run)
	if _, err := s.List(); err != nil {
		t.Fatal(err)
	}

	if got := count(t, run, seam.TypeRunFinished); got != 1 {
		t.Errorf("the record holds %d closes, want one", got)
	}
}

// Readers that find one dead run at once close it once between them.
func TestSeveralReadersCloseADeadRunOnce(t *testing.T) {
	stateDir, clk := t.TempDir(), newClock()
	run := deadRun(t, openStoreIn(t, stateDir, clk))
	const readers = 8
	var wg sync.WaitGroup
	for range readers {
		reader, err := openStoreIn(t, stateDir, clk).Run(run.Code())
		if err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			if _, err := reader.State(); err != nil {
				t.Errorf("State() error = %v", err)
			}
		})
	}
	wg.Wait()

	if got := count(t, run, seam.TypeRunFinished); got != 1 {
		t.Errorf("%d readers closed the run %d times, want once", readers, got)
	}
}

// Probes ask for a shared lock, so one probe never takes another's for the
// run's process: a dead run still reads as dead while another probe looks.
func TestProbesDontCollide(t *testing.T) {
	run := deadRun(t, openStore(t, newClock()))
	probe, err := os.Open(filepath.Join(run.Dir(), "live.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = probe.Close() }()
	if err := syscall.Flock(int(probe.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}

	if got := stateOf(t, run).State; got != seam.StateFailed {
		t.Errorf("a dead run probed while another probe looks is %s, want failed", got)
	}
}

// A tool the run's process started, left running once the process died,
// can't keep the run looking alive.
func TestAToolLeftRunningCantKeepADeadRunAlive(t *testing.T) {
	stateDir := t.TempDir()
	s := openStoreIn(t, stateDir, newClock())
	run, lease, err := s.Start(apply(api), record.Facts{})
	if err != nil {
		t.Fatal(err)
	}
	process := again(t, "hold", "-record.dir="+stateDir, "-record.code="+run.Code())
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
	if got := stateOf(t, run).State; got != seam.StatePlanning {
		t.Fatalf("the run with its process alive is %s, want planning", got)
	}

	kill(t, process)

	if got := stateOf(t, run).State; got != seam.StateFailed {
		t.Errorf("the run once its process died, its tool still running, is %s, want failed", got)
	}
}

func TestAdoptRefusesAnFdThatIsntTheRunsLease(t *testing.T) {
	s := openStore(t, newClock())
	run := startRun(t, s, apply(api))
	other, err := os.Open(filepath.Join(run.Dir(), "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()

	if _, err := s.Adopt(run.Code(), other.Fd()); err == nil {
		t.Error("Adopt() of the events file's fd error = nil, want it refused")
	}
}

// A run's own process never probes its lease: where flock is emulated by
// fcntl's locks, closing the probe's file would drop the lease. Its lease
// unreadable, a probe would fail.
func TestTheRunsOwnProcessNeverProbesItsLease(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file whatever its mode")
	}
	s := openStore(t, newClock())
	run, lease, err := s.Start(apply(api), record.Facts{})
	if err != nil {
		t.Fatal(err)
	}
	leaseFile := filepath.Join(run.Dir(), "live.lock")
	if err := os.Chmod(leaseFile, 0); err != nil {
		t.Fatal(err)
	}

	if _, err := run.State(); err != nil {
		t.Errorf("State() in the run's own process error = %v, want its lease never probed", err)
	}

	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := run.State(); !errors.Is(err, os.ErrPermission) {
		t.Errorf("State() in another process error = %v, want the unreadable lease's", err)
	}
}

// 4.6.6: only a run's own host can tell its process has gone. A run on
// another host reads as live, whatever its lease here says, and refuses an
// overlapping run, naming its host.
func TestARunOnAnotherHostReadsAsLive(t *testing.T) {
	stateDir, clk := t.TempDir(), newClock()
	there, err := record.Open(record.Config{Dir: stateDir, Identity: identity, Now: clk.Now, Host: seam.Host{Name: "build-02"}})
	if err != nil {
		t.Fatal(err)
	}
	run := deadRun(t, there)
	here := openStoreIn(t, stateDir, clk)
	theirs, err := here.Run(run.Code())
	if err != nil {
		t.Fatal(err)
	}

	if got := stateOf(t, theirs).State; got != seam.StatePlanning {
		t.Errorf("another host's run, its lease free here, is %s, want planning", got)
	}
	_, _, err = here.Start(apply(api), record.Facts{})
	overlap, ok := errors.AsType[*record.OverlapError](err)
	if !ok || overlap.Run.Code != run.Code() || overlap.Host != "build-02" {
		t.Errorf("Start() over another host's run error = %v, want an overlap naming %s on build-02", err, run.Code())
	}
}

// A run that started before its host last booted has lost its process,
// whatever its lease says.
func TestARunFromAnEarlierBootIsGone(t *testing.T) {
	stateDir, clk := t.TempDir(), newClock()
	before, err := record.Open(record.Config{
		Dir: stateDir, Identity: identity, Now: clk.Now, Host: seam.Host{Name: "build-01", Boot: "first"},
	})
	if err != nil {
		t.Fatal(err)
	}
	run := startRun(t, before, apply(api))
	after, err := record.Open(record.Config{
		Dir: stateDir, Identity: identity, Now: clk.Now, Host: seam.Host{Name: "build-01", Boot: "second"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rebooted, err := after.Run(run.Code())
	if err != nil {
		t.Fatal(err)
	}

	if got := stateOf(t, rebooted).State; got != seam.StateFailed {
		t.Errorf("a run from before its host booted is %s, want failed", got)
	}
}
