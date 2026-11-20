package runner_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/runner"
)

// Decision 52: Interrupt sends the process one interrupt, which a
// Terragrunt stand-in, leading a session of its own, takes and says so.
func TestInterruptInterruptsTheProcess(t *testing.T) {
	said := filepath.Join(t.TempDir(), "said")
	leader := exec.CommandContext(t.Context(), "/bin/sh", "-c", `trap 'echo interrupted > "$1"; exit 0' INT; echo ready > "$1.ready"; while :; do /bin/sleep 0.1; done`, "sh", said)
	leader.Env, leader.SysProcAttr = []string{}, &syscall.SysProcAttr{Setsid: true}
	if err := leader.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-leader.Process.Pid, syscall.SIGKILL) // one gone already is what's wanted
		_ = leader.Wait()
	})
	if !waitFor(func() bool { _, err := os.Stat(said + ".ready"); return err == nil }, 10*time.Second) {
		t.Fatal("the stand-in never set its trap")
	}

	if err := runner.Interrupt(leader.Process.Pid); err != nil {
		t.Fatalf("Interrupt() error = %v", err)
	}

	if !waitFor(func() bool { b, err := os.ReadFile(said); return err == nil && string(b) == "interrupted\n" }, 10*time.Second) {
		t.Error("the stand-in was never interrupted")
	}
}

// A process already gone has nothing left to interrupt, which is no error;
// a pid no run's process can have is refused unsignalled.
func TestInterruptOfNoProcess(t *testing.T) {
	exited := exec.CommandContext(t.Context(), "/usr/bin/true")
	exited.Env = []string{}
	if err := exited.Run(); err != nil {
		t.Fatal(err)
	}
	if err := runner.Interrupt(exited.Process.Pid); err != nil {
		t.Errorf("Interrupt(a process gone) error = %v, want none", err)
	}
	if err := runner.Interrupt(1); !errors.Is(err, runner.ErrNoSuchProcess) {
		t.Errorf("Interrupt(1) error = %v, want ErrNoSuchProcess: it's launchd's", err)
	}
}
