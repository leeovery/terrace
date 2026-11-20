package record_test

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/errkind"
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
	run, lease := applyingRun(t, s, tool)
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	return run
}

// applyingRun starts an apply of api on s, approved and applying, whose
// tools run as tool, started, and is the run and the lease its process
// holds.
func applyingRun(t *testing.T, s *record.Store, tool *exec.Cmd) (*record.Run, *record.Lease) {
	t.Helper()
	run, lease := applying(t, s)
	startTools(t, run, tool)
	return run, lease
}

// applying starts an apply of api on s, approved and applying, its tools
// yet to start, and is the run and the lease its process holds.
func applying(t *testing.T, s *record.Store) (*record.Run, *record.Lease) {
	t.Helper()
	run, lease, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	appendAll(t, run, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
	approve(t, run, q1)
	appendAll(t, run, seam.ApplyStarted{Round: 1})
	return run, lease
}

// startTools starts tool as the run's tools, and records them.
func startTools(t *testing.T, run *record.Run, tool *exec.Cmd) {
	t.Helper()
	if err := tool.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { killGroup(t, tool) })
	if err := run.ToolsStarted(tool.Process.Pid); err != nil {
		t.Fatalf("ToolsStarted(%d) error = %v", tool.Process.Pid, err)
	}
}

// sender is a send of InterruptOrphaned's that sends nothing: it records
// each pid it's given, and fails with err where it's set.
type sender struct {
	pids []int
	err  error
}

func (s *sender) send(pid int) error {
	s.pids = append(s.pids, pid)
	return s.err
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
// Terragrunt, so nothing else does; once its process has gone, its tools'
// leader is sent the interrupt, once only, whoever tries, and never once
// they've gone.
func TestInterruptOrphanedSendsTheInterruptOnceTheRunsProcessHasGone(t *testing.T) {
	tool := terragrunt(t, writes)
	run, lease := applyingRun(t, openStore(t, newClock()), tool)
	var s sender
	if sent, err := run.InterruptOrphaned(t.Context(), s.send); sent || err != nil || s.pids != nil {
		t.Errorf("InterruptOrphaned() while the run's process lives = %t, %v, sending to %v, want nothing sent", sent, err, s.pids)
	}

	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}

	if sent, err := run.InterruptOrphaned(t.Context(), s.send); !sent || err != nil || !slices.Equal(s.pids, []int{tool.Process.Pid}) {
		t.Errorf("InterruptOrphaned() once the run's process has gone = %t, %v, sending to %v, want it sent to %d", sent, err, s.pids, tool.Process.Pid)
	}
	if sent, err := run.InterruptOrphaned(t.Context(), s.send); sent || err != nil || len(s.pids) != 1 {
		t.Errorf("InterruptOrphaned() again = %t, %v, sending to %v, want nothing more sent", sent, err, s.pids)
	}
	killGroup(t, tool)
	if sent, err := run.InterruptOrphaned(t.Context(), s.send); sent || err != nil || len(s.pids) != 1 {
		t.Errorf("InterruptOrphaned() once its tools have gone = %t, %v, sending to %v, want nothing more sent", sent, err, s.pids)
	}
}

// Decision 52: tools the run's process sent their interrupt, as its
// context ended, are never sent a second once it has gone, whether it
// recorded the interrupt once it had recorded their start, or before, as
// the runner may interrupt them first.
func TestAnInterruptTheRunsProcessSentIsNeverSentAgain(t *testing.T) {
	for _, beforeStart := range []bool{false, true} {
		t.Run(fmt.Sprintf("recorded before their start %v", beforeStart), func(t *testing.T) {
			run, lease := applying(t, openStore(t, newClock()))
			interrupted := func() {
				if err := run.ToolsInterrupted(); err != nil {
					t.Fatalf("ToolsInterrupted() error = %v", err)
				}
			}
			if beforeStart {
				interrupted()
			}
			startTools(t, run, terragrunt(t, writes))
			if !beforeStart {
				interrupted()
			}
			if err := lease.Close(); err != nil {
				t.Fatal(err)
			}
			var send sender

			sent, err := run.InterruptOrphaned(t.Context(), send.send)

			if sent || err != nil || send.pids != nil {
				t.Errorf("InterruptOrphaned() of tools sent their interrupt = %t, %v, sending to %v, want nothing sent", sent, err, send.pids)
			}
		})
	}
}

// A record of an earlier tools' interrupt that ToolsExited failed to clear
// is cleared as the next tools start, so a cancel once the run's process
// has gone can still send them theirs.
func TestAnEarlierInterruptIsClearedAsTheNextToolsStart(t *testing.T) {
	tool := terragrunt(t, writes)
	run, lease := applying(t, openStore(t, newClock()))
	if err := run.ToolsInterrupted(); err != nil {
		t.Fatal(err)
	}

	if err := run.ToolsStarting(); err != nil {
		t.Fatalf("ToolsStarting() error = %v", err)
	}

	startTools(t, run, tool)
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	var send sender
	if sent, err := run.InterruptOrphaned(t.Context(), send.send); !sent || err != nil || !slices.Equal(send.pids, []int{tool.Process.Pid}) {
		t.Errorf("InterruptOrphaned() of the next tools = %t, %v, sending to %v, want it sent to %d", sent, err, send.pids, tool.Process.Pid)
	}
}

// An interrupt that fails to send is the state's error, and on record as
// never sent, so a later try sends it.
func TestAnInterruptThatFailsIsTriedAgain(t *testing.T) {
	tool := terragrunt(t, writes)
	run := appliedDeadRun(t, openStore(t, newClock()), tool)
	refused := sender{err: syscall.EPERM}

	sent, err := run.InterruptOrphaned(t.Context(), refused.send)

	if kind, _ := errkind.Of(err); sent || !errors.Is(err, syscall.EPERM) || kind != errkind.KindState {
		t.Errorf("InterruptOrphaned(refused) = %t, %v of kind %q, want it unsent, the refusal, of kind state", sent, err, kind)
	}
	var again sender
	if sent, err := run.InterruptOrphaned(t.Context(), again.send); !sent || err != nil || !slices.Equal(again.pids, []int{tool.Process.Pid}) {
		t.Errorf("InterruptOrphaned() after a refusal = %t, %v, sending to %v, want it sent to %d", sent, err, again.pids, tool.Process.Pid)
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
	if err := run.ToolsInterrupted(); err != nil {
		t.Fatal(err)
	}
	if err := run.ToolsExited(); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{path, filepath.Join(run.Dir(), "interrupted")} {
		if _, err := os.Stat(f); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s once the tools exited: %v, want none", f, err)
		}
	}
	if err := run.ToolsExited(); err != nil {
		t.Errorf("ToolsExited() again error = %v, want none", err)
	}
}
