package record_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// writes is the tools' work, as a stand-in does it: a line of output every
// tenth of a second, until it's killed.
const writes = "while :; do echo applying; /bin/sleep 0.1; done"

// terragrunt is a stand-in for Terragrunt as a run's process starts it: the
// leader of a session of its own, and so of a process group, that runs
// script, its output written to a file, with no environment.
func terragrunt(t *testing.T, script string) *exec.Cmd {
	t.Helper()
	out, err := os.Create(filepath.Join(t.TempDir(), "output"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = out.Close() })
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", script)
	cmd.Env, cmd.Stdout = []string{}, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd
}

// killGroup kills every process of cmd's group, its leader reaped
// alongside, and returns once the group is gone. macOS refuses to signal a
// group whose processes are all exiting, mid-exec, or yet to be reaped,
// with EPERM, so a refusal is tried again. tools_internal_test.go has its
// twin, in a package of its own.
func killGroup(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	pgid := cmd.Process.Pid
	reaped := make(chan struct{})
	go func() {
		defer close(reaped)
		_ = cmd.Wait() // it was killed, or had exited; its exit status says so
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := syscall.Kill(-pgid, syscall.SIGKILL)
		switch {
		case errors.Is(err, syscall.ESRCH):
			<-reaped
			return
		case err != nil && !errors.Is(err, syscall.EPERM):
			t.Fatal(err)
		case time.Now().After(deadline):
			t.Fatalf("process group %d outlived its kill: %v", pgid, err)
		}
		time.Sleep(time.Millisecond)
	}
}

// appliedDeadRun starts an apply of api on s, approved and applying, whose
// tools run as tool, started; then its process dies, its lease given up.
func appliedDeadRun(t *testing.T, s *record.Store, tool *exec.Cmd) *record.Run {
	t.Helper()
	run, lease, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
	approve(t, run, q1)
	appendAll(t, run, seam.ApplyStarted{Round: 1})
	if err := tool.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { killGroup(t, tool) })
	if err := run.ToolsStarted(tool.Process.Pid); err != nil {
		t.Fatalf("ToolsStarted(%d) error = %v", tool.Process.Pid, err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	return run
}

// 4.6.6, 4.S18: a run whose process died while its tools still apply stays
// live, holding its units, as Terragrunt outlives it; once the tools have
// gone, it reads as failed, and its units are free.
func TestARunWhoseToolsOutliveItsProcessHoldsItsUnitsUntilTheyGo(t *testing.T) {
	s := openStore(t, newClock())
	tool := terragrunt(t, writes)
	run := appliedDeadRun(t, s, tool)

	if st := stateOf(t, run); st.State != seam.StateApplying || !st.Holds() {
		t.Fatalf("the run with its tools alive is %s, holding its units: %t, want applying and holding them", st.State, st.Holds())
	}
	_, _, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)
	if _, ok := errors.AsType[*record.OverlapError](err); !ok {
		t.Fatalf("an apply of its units while its tools run: error = %v, want an *OverlapError", err)
	}

	killGroup(t, tool)

	st := stateOf(t, run)
	if st.State != seam.StateFailed || st.Finished == nil || st.Finished.StoppedWhile != seam.StateApplying {
		t.Errorf("the run once its tools have gone is %s, closed %+v, want failed, stopped while applying", st.State, st.Finished)
	}
	startRun(t, s, apply(api))
}

// 4.6.6: the tools are their whole group, not only its leader: OpenTofu
// still writing once Terragrunt has gone keeps the run live, holding its
// units, until it goes too.
func TestAToolWritingOnceItsLeaderHasGoneKeepsTheRunLive(t *testing.T) {
	s := openStore(t, newClock())
	tool := terragrunt(t, "("+writes+") & read _ || :")
	leave, err := tool.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	run := appliedDeadRun(t, s, tool)

	if err := leave.Close(); err != nil {
		t.Fatal(err)
	}
	if err := tool.Wait(); err != nil {
		t.Fatalf("the stand-in's leader exited: %v, want it gone cleanly", err)
	}

	if st := stateOf(t, run); st.State != seam.StateApplying || !st.Holds() {
		t.Fatalf("the run with its leader gone and a tool writing is %s, holding its units: %t, want applying and holding them", st.State, st.Holds())
	}
	killGroup(t, tool)
	if got := stateOf(t, run).State; got != seam.StateFailed {
		t.Errorf("the run once its whole group has gone is %s, want failed", got)
	}
}

// Decisions 52, 58: a run whose process lives interrupts its own
// Terragrunt, so the record names no leader for a cancel to; once its
// process has gone, it names the leader its tools run under, until that
// has gone too.
func TestLeaderIsNamedOnlyWhileTheToolsOutliveTheRunsProcess(t *testing.T) {
	s := openStore(t, newClock())
	tool := terragrunt(t, writes)
	run, lease, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
	approve(t, run, q1)
	appendAll(t, run, seam.ApplyStarted{Round: 1})
	if err := tool.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { killGroup(t, tool) })
	if err := run.ToolsStarted(tool.Process.Pid); err != nil {
		t.Fatal(err)
	}
	if pid, ok, err := run.Leader(); ok || err != nil {
		t.Errorf("Leader() while the run's process lives = %d, %t, %v, want none", pid, ok, err)
	}

	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}

	if pid, ok, err := run.Leader(); !ok || err != nil || pid != tool.Process.Pid {
		t.Errorf("Leader() once the run's process has gone = %d, %t, %v, want %d", pid, ok, err, tool.Process.Pid)
	}
	killGroup(t, tool)
	if pid, ok, err := run.Leader(); ok || err != nil {
		t.Errorf("Leader() once its tools have gone = %d, %t, %v, want none", pid, ok, err)
	}
}

// Tools that have exited, their group cleared, keep nothing alive: a tool
// still running that the record no longer names is no reason to hold.
func TestToolsExitedKeepADeadRunAliveNoLonger(t *testing.T) {
	s := openStore(t, newClock())
	run := appliedDeadRun(t, s, terragrunt(t, writes))

	if err := run.ToolsExited(); err != nil {
		t.Fatalf("ToolsExited() error = %v", err)
	}

	if got := stateOf(t, run).State; got != seam.StateFailed {
		t.Errorf("the dead run once its tools exited is %s, want failed", got)
	}
}

// The tools' group is recorded readable by the user alone, and goes once
// they've exited.
func TestTheToolsGroupIsTheUsersAloneUntilItsCleared(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	path := filepath.Join(run.Dir(), "tools")

	if err := run.ToolsStarted(os.Getpid()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("the recorded tools: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("the recorded tools' mode = %v, want 0600", mode)
	}
	if err := run.ToolsExited(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the recorded tools once they exited: %v, want none", err)
	}
	if err := run.ToolsExited(); err != nil {
		t.Errorf("ToolsExited() again error = %v, want none", err)
	}
}
