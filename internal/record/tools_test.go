package record_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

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
	t.Cleanup(func() {
		_ = tool.Process.Kill()
		_ = tool.Wait()
	})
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
	terragrunt := tool(t.Context())
	run := appliedDeadRun(t, s, terragrunt)

	if st := stateOf(t, run); st.State != seam.StateApplying || !st.Holds() {
		t.Fatalf("the run with its tools alive is %s, holding its units: %t, want applying and holding them", st.State, st.Holds())
	}
	_, _, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)
	if _, ok := errors.AsType[*record.OverlapError](err); !ok {
		t.Fatalf("an apply of its units while its tools run: error = %v, want an *OverlapError", err)
	}

	kill(t, terragrunt)

	st := stateOf(t, run)
	if st.State != seam.StateFailed || st.Finished == nil || st.Finished.StoppedWhile != seam.StateApplying {
		t.Errorf("the run once its tools have gone is %s, closed %+v, want failed, stopped while applying", st.State, st.Finished)
	}
	startRun(t, s, apply(api))
}

// Tools that have exited, their group cleared, keep nothing alive: a tool
// still running that the record no longer names is no reason to hold.
func TestToolsExitedKeepADeadRunAliveNoLonger(t *testing.T) {
	s := openStore(t, newClock())
	run := appliedDeadRun(t, s, tool(t.Context()))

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
