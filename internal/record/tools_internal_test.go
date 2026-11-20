package record

import (
	"encoding/json/v2"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/seam"
)

// processStart reads a live process's start, the same each time, and says
// no process has a pid none has.
func TestProcessStartReadsALiveProcessAndNoneForAFreePid(t *testing.T) {
	first, alive, err := processStart(os.Getpid())
	if err != nil || !alive {
		t.Fatalf("processStart(this process) = %v, %t, %v, want its start", first, alive, err)
	}
	again, _, _ := processStart(os.Getpid())
	if !again.Equal(first) || time.Since(first) < 0 {
		t.Errorf("processStart(this process) = %v, then %v, want one start in the past", first, again)
	}
	if _, alive, err := processStart(999999); alive || err != nil {
		t.Errorf("processStart(999999) = %t, %v, want no process", alive, err)
	}
}

// The boot sessions of the tools tests' records: this one, the store's,
// and another, as before the machine last booted.
const (
	thisBoot  = "8b3c6a1e-2f4d-4e5a-9c7b-1d2e3f4a5b6c"
	otherBoot = "0f1e2d3c-4b5a-4968-8776-655443322110"
)

// toolsRun is a run of a store of this boot session, its folder made.
func toolsRun(t *testing.T) *Run {
	t.Helper()
	r := &Run{store: &Store{dir: t.TempDir(), host: seam.Host{Boot: thisBoot}}, code: "k7f2", folder: "k7f2"}
	if err := os.MkdirAll(r.path(), 0o700); err != nil {
		t.Fatal(err)
	}
	return r
}

// The tools' group is recorded with the boot session it runs in, as the
// record's host gives it.
func TestToolsStartedRecordsTheBootSession(t *testing.T) {
	r := toolsRun(t)

	if err := r.ToolsStarted(os.Getpid()); err != nil {
		t.Fatal(err)
	}

	b, err := os.ReadFile(filepath.Join(r.path(), toolsFile))
	if err != nil {
		t.Fatal(err)
	}
	var got tools
	if err := json.Unmarshal(b, &got); err != nil || got.Pid != os.Getpid() || got.Boot != thisBoot {
		t.Errorf("the recorded tools = %+v, %v, want this process, in boot session %s", got, err, thisBoot)
	}
}

// group starts a sleep in a group of its own with attr, and is the group,
// gone once the test ends. Start returns only once the sleep is exec'd, its
// group and session set, so it is never caught mid-exec.
func group(t *testing.T, attr *syscall.SysProcAttr) int {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "/bin/sleep", "60")
	cmd.Env, cmd.SysProcAttr = []string{}, attr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { killGroup(t, cmd) })
	return cmd.Process.Pid
}

// sessionLeader is a group leading a session of its own, as Terragrunt's
// does.
func sessionLeader(t *testing.T) int {
	t.Helper()
	return group(t, &syscall.SysProcAttr{Setsid: true})
}

// leaderGone is a group leading a session of its own whose leader has
// exited, a process of it left running, as OpenTofu can outlive Terragrunt.
// The process left is the shell's own fork, blocked reading a pipe: the fork
// is done before the shell exits, and it never execs.
func leaderGone(t *testing.T) int {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.Close(), w.Close() })
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", "read x <&3 &")
	cmd.Env, cmd.SysProcAttr, cmd.ExtraFiles = []string{}, &syscall.SysProcAttr{Setsid: true}, []*os.File{r}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { killGroup(t, cmd) })
	return cmd.Process.Pid
}

// killGroup kills every process of cmd's group, its leader reaped
// alongside, and returns once the group is gone. macOS refuses to signal a
// group whose processes are all exiting, mid-exec, or yet to be reaped,
// with EPERM, so a refusal is tried again. tools_test.go has its twin, in
// a package of its own.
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

// A recorded group is alive only where its leader's pid names a process
// that started when the leader did, whatever boot session it was recorded
// in, the leader probed first; or, its leader gone, the group, recorded in
// this boot session or none recorded, is still the tools': a pid given to
// another process since is never taken for it, nor a group of another
// boot session.
func TestToolsAreAliveOnlyWhereTheirLeaderStartedWhenRecorded(t *testing.T) {
	started, _, err := processStart(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	orphaned := leaderGone(t)
	tests := []struct {
		name  string
		tools tools
		want  bool
	}{
		{"the leader as recorded", tools{Pid: os.Getpid(), Started: started, Boot: thisBoot}, true},
		{"the leader as recorded, of another boot session", tools{Pid: os.Getpid(), Started: started, Boot: otherBoot}, true},
		{"its pid, given to another process since", tools{Pid: os.Getpid(), Started: started.Add(-time.Second), Boot: thisBoot}, false},
		{"a pid no process has", tools{Pid: 999999, Started: started, Boot: thisBoot}, false},
		{"its leader gone, a process of it left", tools{Pid: orphaned, Started: started, Boot: thisBoot}, true},
		{"its leader gone, its boot session unrecorded", tools{Pid: orphaned, Started: started}, true},
		{"its leader gone, recorded in another boot session", tools{Pid: orphaned, Started: started, Boot: otherBoot}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := toolsRun(t)
			b, err := json.Marshal(tt.tools)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(r.path(), toolsFile), b, 0o600); err != nil {
				t.Fatal(err)
			}

			got, err := r.toolsAlive()

			if err != nil || got != tt.want {
				t.Errorf("toolsAlive() of %+v = %t, %v, want %t", tt.tools, got, err, tt.want)
			}
		})
	}
}

// A group is still the tools' only where a process of it is this user's and
// in the session the group leads, as Terragrunt's is: a group in another
// session, as a shell's pipeline is, another user's group, a pgid no group
// has, and those that are no group's aren't.
func TestAGroupIsTheToolsOnlyWhileItLeadsTheSessionAProcessOfItIsIn(t *testing.T) {
	tests := []struct {
		name string
		pgid func(*testing.T) int
		uid  int
		want bool
	}{
		{"a group leading its own session", sessionLeader, os.Getuid(), true},
		{"its leader gone, a process of it left", leaderGone, os.Getuid(), true},
		{"another user's", sessionLeader, os.Getuid() + 1, false},
		{"a group in another session, as a shell's pipeline is", func(t *testing.T) int {
			t.Helper()
			return group(t, &syscall.SysProcAttr{Setpgid: true})
		}, os.Getuid(), false},
		{"a pgid no group has", func(*testing.T) int { return 999999 }, os.Getuid(), false},
		{"0, no group's", func(*testing.T) int { return 0 }, os.Getuid(), false},
		{"1, launchd's", func(*testing.T) int { return 1 }, 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pgid := tt.pgid(t)
			if got, err := groupAlive(pgid, tt.uid); got != tt.want || err != nil {
				t.Errorf("groupAlive(%d, %d) = %t, %v, want %t", pgid, tt.uid, got, err, tt.want)
			}
		})
	}
}

// The leader a cancel interrupts is the one recorded, where its pid still
// names the process that started when it did, and it hasn't been sent its
// interrupt: never a pid given to another process since, one no process
// has, a group whose leader has gone, which leaves OpenTofu alone, never
// signalled, nor a leader sent its interrupt already (decision 52).
func TestOrphanedIsOnlyTheLeaderAsRecordedNotYetInterrupted(t *testing.T) {
	started, _, err := processStart(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	orphaned := leaderGone(t)
	tests := []struct {
		name        string
		tools       tools
		interrupted bool
		want        bool
	}{
		{"the leader as recorded", tools{Pid: os.Getpid(), Started: started, Boot: thisBoot}, false, true},
		{"the leader as recorded, sent its interrupt", tools{Pid: os.Getpid(), Started: started, Boot: thisBoot}, true, false},
		{"its pid, given to another process since", tools{Pid: os.Getpid(), Started: started.Add(-time.Second), Boot: thisBoot}, false, false},
		{"a pid no process has", tools{Pid: 999999, Started: started, Boot: thisBoot}, false, false},
		{"its leader gone, a process of it left", tools{Pid: orphaned, Started: started, Boot: thisBoot}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := toolsRun(t)
			b, err := json.Marshal(tt.tools)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(r.path(), toolsFile), b, 0o600); err != nil {
				t.Fatal(err)
			}
			if tt.interrupted {
				if err := r.ToolsInterrupted(); err != nil {
					t.Fatal(err)
				}
			}

			got, ok, err := r.orphaned()

			if err != nil || ok != tt.want || ok && got.Pid != tt.tools.Pid {
				t.Errorf("orphaned() of %+v = %+v, %t, %v, want %t", tt.tools, got, ok, err, tt.want)
			}
		})
	}
}
