package launch_test

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
)

// The test binary runs again as the run's process
// TestALaunchedRunsProcessHoldsItsLease detaches, through a script standing
// in for terrace's own binary, which hands it launch's arguments after
// "--".
var (
	leasePart = flag.String("launch.part", "", "the part to play: process")
	leaseDir  = flag.String("launch.dir", "", "the folder the test and the process share")
)

// 4.1.5, 4.6.6: the run's process Launch detaches for real takes up the
// lease it's handed on LeaseFD, so the run lives while it does, the
// command that launched it keeping no copy, and is closed as failed once
// it has gone.
func TestALaunchedRunsProcessHoldsItsLease(t *testing.T) {
	if *leasePart == "process" {
		holdTheLease(t)
		return
	}
	w := newWorld(t)
	shared := filepath.Join(filepath.Dir(w.root), "shared")
	mkdir(t, shared)
	l := w.launcher()
	l.Detacher, l.Self = runner.Exec{}, standIn(t, shared)
	w.tg.SetDiscovery(discovered(prodVPC), nil)

	st, err := l.Launch(t.Context(), start.Input{Verb: config.VerbApply, Target: prodVPC.String(), Cwd: w.root, By: seam.ByAgent})
	if err != nil {
		t.Fatalf("Launch() error = %v", err)
	}
	pid := heldBy(t, shared)
	release := filepath.Join(shared, "release")
	t.Cleanup(func() {
		_ = os.WriteFile(release, nil, 0o600) // the process ends, where it's still there
		if !processGone(pid) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	run := w.run(st.Code)

	if held, err := run.State(t.Context()); err != nil || held.State != seam.StatePlanning {
		t.Fatalf("State() while the run's process holds the lease = %s, %v, want planning", held.State, err)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if !processGone(pid) {
		t.Fatalf("the run's process %d, released, is still running", pid)
	}
	gone, err := run.State(t.Context())
	if err != nil || gone.State != seam.StateFailed || gone.Finished == nil || gone.Finished.StoppedWhile != seam.StatePlanning {
		t.Errorf("State() once the run's process has gone = %s, %v, want failed, stopped while planning", gone.State, err)
	}
}

// standIn is a script standing in for terrace's own binary: it runs this
// test binary again as the run's process, sharing the folder shared, with
// the arguments Launch gives terrace after "--".
func standIn(t *testing.T, shared string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(shared, "terrace")
	body := fmt.Sprintf("#!/bin/sh\nexec %s -test.run='^TestALaunchedRunsProcessHoldsItsLease$' -launch.part=process -launch.dir=%s -- \"$@\"\n",
		strconv.Quote(exe), strconv.Quote(shared))
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return script
}

// holdTheLease plays the run's process: it reads its opening from the
// arguments Launch gave it, takes up the lease on LeaseFD, says its pid,
// and holds the lease until it's released.
func holdTheLease(t *testing.T) {
	t.Helper()
	args := flag.Args()
	if len(args) == 0 || args[0] != launch.ProcessCommand {
		t.Fatalf("the run's process was given %q, want %s and its opening", args, launch.ProcessCommand)
	}
	o, err := launch.ParseOpening(args[1:])
	if err != nil {
		t.Fatal(err)
	}
	s, err := record.Open(record.Config{Dir: o.Dir, Identity: o.Identity, Host: here, LongestPlanExpiry: o.LongestPlanExpiry})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Adopt(o.Code, launch.LeaseFD); err != nil {
		t.Fatal(err)
	}
	said := filepath.Join(*leaseDir, "pid.tmp")
	if err := os.WriteFile(said, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(said, filepath.Join(*leaseDir, "pid")); err != nil {
		t.Fatal(err)
	}
	until(func() bool {
		_, err := os.Stat(filepath.Join(*leaseDir, "release"))
		return err == nil
	}, time.Minute)
}

// heldBy is the pid of the run's process once it holds the lease, as it
// says in shared.
func heldBy(t *testing.T, shared string) int {
	t.Helper()
	var said []byte
	if !until(func() bool {
		var err error
		said, err = os.ReadFile(filepath.Join(shared, "pid"))
		return err == nil
	}, 10*time.Second) {
		t.Fatal("the run's process never took up its lease")
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(said)))
	if err != nil {
		t.Fatalf("the run's process said %q, want its pid", said)
	}
	return pid
}

// processGone reports whether the process pid has ended and been reaped,
// waiting a while for it to.
func processGone(pid int) bool {
	return until(func() bool { return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }, 5*time.Second)
}

// until reports whether cond holds within d, asked every few
// milliseconds: what it waits on is another process.
func until(cond func() bool, d time.Duration) bool {
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
	return true
}
