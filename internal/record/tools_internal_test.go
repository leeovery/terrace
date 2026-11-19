package record

import (
	"encoding/json/v2"
	"os"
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

// A recorded group is alive only where its leader's pid names a process
// that started when the leader did: a pid given to another process since
// is never taken for it.
func TestToolsAreAliveOnlyWhereTheirLeaderStartedWhenRecorded(t *testing.T) {
	started, _, err := processStart(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		tools tools
		want  bool
	}{
		{"the leader as recorded", tools{Pid: os.Getpid(), Started: started}, true},
		{"its pid, given to another process since", tools{Pid: os.Getpid(), Started: started.Add(-time.Second)}, false},
		{"a pid no process has", tools{Pid: 999999, Started: started}, false},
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

// A group is alive while any process is in it, as this test's own group
// is; a pgid no group has, and those kill reads as no one group, aren't.
func TestAGroupIsAliveWhileAnyProcessIsInIt(t *testing.T) {
	tests := []struct {
		name string
		pgid int
		want bool
	}{
		{"this test's own group", syscall.Getpgrp(), true},
		{"a pgid no group has", 999999, false},
		{"0, the caller's own group to kill", 0, false},
		{"1, every process to kill", 1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := groupAlive(tt.pgid); got != tt.want || err != nil {
				t.Errorf("groupAlive(%d) = %t, %v, want %t", tt.pgid, got, err, tt.want)
			}
		})
	}
}
