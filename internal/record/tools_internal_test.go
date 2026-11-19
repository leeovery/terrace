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

// The machine booted before this process started, and before now.
func TestBootTimeIsBeforeThisProcessStarted(t *testing.T) {
	started, _, err := processStart(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	booted, err := bootTime()
	if err != nil || booted.IsZero() || !booted.Before(started) {
		t.Errorf("bootTime() = %v, %v, want a time before this process started, %v", booted, err, started)
	}
}

// group starts a process in a group of its own with attr, and is the group,
// whose processes are killed once the test ends.
func group(t *testing.T, script string, attr *syscall.SysProcAttr) int {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", script)
	cmd.Env, cmd.SysProcAttr = []string{}, attr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pgid := cmd.Process.Pid
	t.Cleanup(func() {
		if err := syscall.Kill(-pgid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			t.Error(err)
		}
		_ = cmd.Wait() // it was killed, or had exited; its exit status says so
	})
	return pgid
}

// sessionLeader is a group leading a session of its own, as Terragrunt's
// does.
func sessionLeader(t *testing.T) int {
	t.Helper()
	return group(t, "exec /bin/sleep 60", &syscall.SysProcAttr{Setsid: true})
}

// leaderGone is a group leading a session of its own whose leader has
// exited, a process of it left running, as OpenTofu can outlive Terragrunt.
func leaderGone(t *testing.T) int {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", "/bin/sleep 60 &")
	cmd.Env, cmd.SysProcAttr = []string{}, &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	pgid := cmd.Process.Pid
	t.Cleanup(func() {
		if err := syscall.Kill(-pgid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			t.Error(err)
		}
	})
	return pgid
}

// A recorded group is alive only where it was recorded since the machine
// last booted, and its leader's pid names a process that started when the
// leader did, or its leader gone, the group is still the tools': a pid
// given to another process since is never taken for it.
func TestToolsAreAliveOnlyWhereTheirLeaderStartedWhenRecorded(t *testing.T) {
	started, _, err := processStart(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	booted, err := bootTime()
	if err != nil {
		t.Fatal(err)
	}
	orphaned := leaderGone(t)
	tests := []struct {
		name  string
		tools tools
		want  bool
	}{
		{"the leader as recorded", tools{Pid: os.Getpid(), Started: started}, true},
		{"its pid, given to another process since", tools{Pid: os.Getpid(), Started: started.Add(-time.Second)}, false},
		{"a pid no process has", tools{Pid: 999999, Started: started}, false},
		{"its leader gone, a process of it left", tools{Pid: orphaned, Started: started}, true},
		{"its leader gone, recorded before the machine last booted", tools{Pid: orphaned, Started: booted.Add(-time.Hour)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &Run{store: &Store{dir: t.TempDir()}, code: "k7f2", folder: "k7f2"}
			if err := os.MkdirAll(r.path(), 0o700); err != nil {
				t.Fatal(err)
			}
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
			return group(t, "exec /bin/sleep 60", &syscall.SysProcAttr{Setpgid: true})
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
