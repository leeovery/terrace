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
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(said + ".ready"); err == nil {
			return cmd
		}
		if time.Now().After(deadline) {
			t.Fatal("the stand-in never set its trap")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// 4.8.9, decisions 52, 58, 59: a cancel of an applying run whose process
// has gone, its Terragrunt running on, sends that Terragrunt one interrupt
// itself, as the run's process would have, and waits for the run's close,
// which is failed, saying what it was doing, as nobody knows how far the
// interrupt got. A cancel of a run whose process lives leaves the
// interrupt to it.
func TestCancelInterruptsTheTerragruntOfARunWhoseProcessHasGone(t *testing.T) {
	tests := []struct {
		name string
		// gone is whether the run's process has gone, and wait how long the
		// cancel is given.
		gone bool
		wait time.Duration
		said string
	}{
		{"its process gone", true, 30 * time.Second, "interrupted\n"},
		{"its process alive", false, 2 * time.Second, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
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
			said := filepath.Join(t.TempDir(), "said")
			tg := leader(t, said)
			if err := run.ToolsStarted(tg.Process.Pid); err != nil {
				t.Fatal(err)
			}
			if tt.gone {
				if err := lease.Close(); err != nil {
					t.Fatal(err)
				}
			}
			ctx, stop := context.WithTimeout(t.Context(), tt.wait)
			defer stop()

			st, err := runs.Cancel(ctx, run, seam.ByAgent)

			if !tt.gone {
				if b, _ := os.ReadFile(said); err == nil || len(b) != 0 {
					t.Errorf("Cancel() of a run whose process lives = %s, %v, its Terragrunt said %q; want it left to that process, uninterrupted", st.State, err, b)
				}
				return
			}
			if err != nil || st.State != seam.StateFailed || st.Finished == nil || st.Finished.StoppedWhile != seam.StateApplying {
				t.Fatalf("Cancel() = %s, %+v, %v; want failed, stopped while applying", st.State, st.Finished, err)
			}
			if b, err := os.ReadFile(said); err != nil || string(b) != tt.said {
				t.Errorf("the run's Terragrunt said %q, %v; want %q", b, err, tt.said)
			}
		})
	}
}
