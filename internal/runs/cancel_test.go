package runs_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
)

// leader is a stand-in for a run's Terragrunt, leading a session of its
// own, as the run's process starts it: once ready, it writes "interrupted"
// to said and exits at its first interrupt, or "ran on" once ten seconds
// pass without one. It's reaped as it exits, as launchd reaps a Terragrunt
// whose run's process has gone.
func leader(t *testing.T, said string) *exec.Cmd {
	t.Helper()
	script := `trap 'echo interrupted > "$1"; exit 0' INT
echo ready > "$1.ready"
i=0
while [ $i -lt 100 ]; do /bin/sleep 0.1; i=$((i + 1)); done
echo ran on > "$1"`
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", script, "sh", said)
	cmd.Env, cmd.SysProcAttr = []string{}, &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	reaped := make(chan struct{})
	go func() {
		defer close(reaped)
		_ = cmd.Wait() // interrupted, killed or run out; its exit status says which
	}()
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // one gone already is what's wanted
		<-reaped
	})
	if !eventually(func() bool { _, err := os.Stat(said + ".ready"); return err == nil }) {
		t.Fatal("the stand-in never set its trap")
	}
	return cmd
}

// eventually reports whether cond holds within ten seconds, asked every
// few milliseconds: what it waits on is another process, or a cancel in
// the background.
func eventually(cond func() bool) bool {
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
	return true
}

// applyingWithTools is an apply, approved and applying, its tools run as a
// leader stand-in that writes what it hears to said, and the lease its
// process holds until the test ends, where nothing gives it up first.
func applyingWithTools(t *testing.T, said string) (*record.Run, *record.Lease) {
	t.Helper()
	run, lease, err := openStore(t, &clock{now: epoch}).Start(t.Context(), started(config.VerbApply), record.Facts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	appendAll(t, run, planned(seam.NeedClick), asks(seam.NeedClick))
	if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, seam.ApplyStarted{Round: 1})
	if err := run.ToolsStarted(leader(t, said).Process.Pid); err != nil {
		t.Fatal(err)
	}
	return run, lease
}

// step is something that happens to an applying run, or its process,
// which holds lease.
type step func(t *testing.T, run *record.Run, lease *record.Lease)

// dies is the run's process dying, giving up its lease.
func dies(t *testing.T, _ *record.Run, lease *record.Lease) {
	t.Helper()
	if err := lease.Close(); err != nil {
		t.Errorf("give up the lease: %v", err)
	}
}

// diesCancelled is the run's process dying once a cancel landed on the run,
// before it passed the interrupt on.
func diesCancelled(t *testing.T, run *record.Run, lease *record.Lease) {
	t.Helper()
	if _, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	dies(t, run, lease)
}

// diesInterrupting is the run's process dying once it sent its Terragrunt
// the interrupt, as its context ended.
func diesInterrupting(t *testing.T, run *record.Run, lease *record.Lease) {
	t.Helper()
	if err := run.ToolsInterrupted(); err != nil {
		t.Fatal(err)
	}
	dies(t, run, lease)
}

// 4.8.9, decisions 52, 58, 59: a cancel of an applying run whose process
// has gone, its Terragrunt running on, sends that Terragrunt one interrupt
// itself, as the run's process would have, and waits for the run's close,
// which is failed, saying what it was doing, as nobody knows how far the
// interrupt got. It does so whether the process died before the cancel
// landed, as it follows the cancel, or before a cancel already landed was
// passed on. A run whose process lives interrupts its own Terragrunt, and
// one whose process sent the interrupt before it died is never sent a
// second.
func TestCancelInterruptsTheTerragruntOfARunWhoseProcessHasGone(t *testing.T) {
	tests := []struct {
		name string
		// before is what happens before the cancel; during, as it follows
		// the run, once it has landed.
		before, during step
		interrupted    bool
	}{
		{"its process gone", dies, nil, true},
		{"its process gone once the cancel landed", nil, dies, true},
		{"its process gone once an earlier cancel landed", diesCancelled, nil, true},
		{"its process alive", nil, nil, false},
		{"its process gone, having sent the interrupt", diesInterrupting, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			said := filepath.Join(t.TempDir(), "said")
			run, lease := applyingWithTools(t, said)
			if tt.before != nil {
				tt.before(t, run, lease)
			}
			if tt.during != nil {
				landed := make(chan struct{})
				go func() {
					defer close(landed)
					if eventually(func() bool { st, err := run.State(t.Context()); return err == nil && st.Cancel != nil }) {
						tt.during(t, run, lease)
					}
				}()
				t.Cleanup(func() { <-landed })
			}
			wait := 30 * time.Second
			if !tt.interrupted {
				wait = 2 * time.Second
			}
			ctx, stop := context.WithTimeout(t.Context(), wait)
			defer stop()

			st, err := runs.Cancel(ctx, run, seam.ByAgent, nil)

			heard, _ := os.ReadFile(said)
			if !tt.interrupted {
				if err == nil || len(heard) != 0 {
					t.Errorf("Cancel() = %s, %v, its Terragrunt hearing %q; want it uninterrupted, the cancel still waiting", st.State, err, heard)
				}
				return
			}
			if err != nil || st.State != seam.StateFailed || st.Finished == nil || st.Finished.StoppedWhile != seam.StateApplying {
				t.Fatalf("Cancel() = %s, %+v, %v; want failed, stopped while applying", st.State, st.Finished, err)
			}
			if string(heard) != "interrupted\n" {
				t.Errorf("the run's Terragrunt heard %q; want one interrupt", heard)
			}
		})
	}
}
