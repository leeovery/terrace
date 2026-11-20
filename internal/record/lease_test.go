package record_test

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// handOff starts cmd holding the run's lease, as the engine hands it to the
// run's detached process, then gives the lease up in this process.
func handOff(t *testing.T, cmd *exec.Cmd, lease *record.Lease) {
	t.Helper()
	cmd.ExtraFiles = []*os.File{lease.File()}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
}

func kill(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait() // it was killed; its exit status says so
}

// deadRun starts an apply of units on s whose process has gone: its lease
// is given up at once.
func deadRun(t *testing.T, s *record.Store) *record.Run {
	t.Helper()
	run, lease, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	return run
}

// 4.8.4: a plan whose offer was taken is an apply, and its crash close's
// next step runs it again as one.
func TestADeadTakenOfferRunsAgainAsAnApply(t *testing.T) {
	s := openStore(t, newClock())
	run, lease, err := s.Start(t.Context(), plan(api), record.Facts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
	approve(t, run, q1)
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}

	st := stateOf(t, run)

	if st.Finished == nil || len(st.Finished.Next) != 2 || st.Finished.Next[1].Command != "terrace apply acme-prod/production" {
		t.Errorf("the dead taken offer's close = %+v, want the apply again", st.Finished)
	}
}

// 3.4.3: a run whose process died once its first round applied, before its
// second planned, closes keeping the need the first round asked at.
func TestADeadRunBetweenRoundsKeepsTheNeedItsLastRoundAskedAt(t *testing.T) {
	run, lease, err := openStore(t, newClock()).Start(t.Context(), apply(api, etl), record.Facts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, summary(1, 2, seam.NeedClick, api), asks(1, seam.NeedClick))
	approve(t, run, q1)
	appendAll(t, run, seam.ApplyStarted{Round: 1}, seam.UnitApplied{Unit: api, Round: 1},
		seam.RoundFinished{Round: 1, Applied: []unit.Path{api}, Waiting: []seam.UnitWait{waits(etl)}})
	if st := stateOf(t, run); st.State != seam.StatePlanning || st.Round != 2 {
		t.Fatalf("the run is %s in round %d, want planning round 2", st.State, st.Round)
	}

	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}

	if st := stateOf(t, run); st.State != seam.StateFailed || st.Needs != seam.NeedClick {
		t.Errorf("the run once its process died is %s, needing %q, want failed, needing the click", st.State, st.Needs)
	}
}

// 4.6.6, 4.S18, 4.6.5: a run whose process stopped while it applied reads
// as failed, with what it was doing and a failure's next steps, and an apply
// of its units is no longer refused.
func TestARunWhoseProcessDiedIsClosedAsFailed(t *testing.T) {
	s := openStore(t, newClock())
	run, lease, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	planFile(t, run, 1, api)
	appendAll(t, run, seam.UnitPlanned{Unit: api, Round: 1}, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
	approve(t, run, q1)
	process := tool(t.Context())
	handOff(t, process, lease)
	if got := stateOf(t, run).State; got != seam.StateApplying {
		t.Fatalf("the run with its process alive is %s, want applying", got)
	}

	kill(t, process)

	st := stateOf(t, run)
	if st.State != seam.StateFailed || st.Finished == nil || st.Finished.StoppedWhile != seam.StateApplying {
		t.Errorf("the run once its process died is %s, closed %+v, want failed, its process stopped while applying",
			st.State, st.Finished)
	}
	want := []seam.Step{
		{Kind: seam.StepKindLog, Command: "terrace show " + string(run.Code()) + " --log"},
		{Kind: seam.StepKindAgain, Command: "terrace apply acme-prod/production"},
	}
	if st.Finished != nil && !slices.Equal(st.Finished.Next, want) {
		t.Errorf("the close's next steps = %+v, want %+v", st.Finished.Next, want)
	}
	if plansLeft(t, run) {
		t.Error("the run closed as failed kept its plan files, want them deleted")
	}
	startRun(t, s, apply(api))
}

// 4.6.6, 4.9.1: a run that ended as it asked, by an answer, an expiry or a
// cancel, whose process went without closing it, is closed as it ended,
// with that end's next steps of the run as it runs again, a taken offer as
// an apply, and its time runs to its end. While its process lives, the
// close is the process's to write.
func TestADeadRunEndedAsItAskedIsClosedAsItEnded(t *testing.T) {
	expire := func(t *testing.T, _ *record.Run, clk *clock) {
		t.Helper()
		clk.advance(time.Hour)
	}
	reject := func(t *testing.T, run *record.Run, _ *clock) {
		t.Helper()
		if _, err := run.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
	}
	cancel := func(t *testing.T, run *record.Run, _ *clock) {
		t.Helper()
		if _, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
			t.Fatal(err)
		}
	}
	takenThen := func(end func(*testing.T, *record.Run, *clock)) func(*testing.T, *record.Run, *clock) {
		return func(t *testing.T, run *record.Run, clk *clock) {
			t.Helper()
			approve(t, run, q1)
			end(t, run, clk)
		}
	}
	const (
		again = "terrace apply acme-prod/production"
		plans = "terrace plan acme-prod/production"
	)
	tests := []struct {
		name string
		ev   seam.RunStarted
		need seam.Need
		end  func(*testing.T, *record.Run, *clock)
		want seam.State
		next []seam.StepKind
		last string
	}{
		{"rejected", apply(api), seam.NeedClick, reject, seam.StateRejected, []seam.StepKind{seam.StepKindAgain}, again},
		{"expired", apply(api), seam.NeedClick, expire, seam.StateExpired, []seam.StepKind{seam.StepKindAgain}, again},
		{"cancelled", apply(api), seam.NeedClick, cancel, seam.StateCancelled, []seam.StepKind{seam.StepKindShow, seam.StepKindAgain}, again},
		{"a plan's offer expired", plan(api), seam.NeedClick, expire, seam.StateExpired, []seam.StepKind{seam.StepKindPlan}, plans},
		{"a taken offer expired before its sign-in", plan(api), seam.NeedClickAndSignin, takenThen(expire),
			seam.StateExpired, []seam.StepKind{seam.StepKindAgain}, again},
		{"a taken offer cancelled before its sign-in", plan(api), seam.NeedClickAndSignin, takenThen(cancel),
			seam.StateCancelled, []seam.StepKind{seam.StepKindShow, seam.StepKindAgain}, again},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clk := newClock()
			run, lease, err := openStore(t, clk).Start(t.Context(), tt.ev, record.Facts{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			appendAll(t, run, summary(1, 1, tt.need, api), asks(1, tt.need))
			tt.end(t, run, clk)
			if st := stateOf(t, run); st.State != tt.want || st.Finished != nil {
				t.Fatalf("the run with its process alive is %s, closed %+v; want %s, unclosed", st.State, st.Finished, tt.want)
			}
			if err := lease.Close(); err != nil {
				t.Fatal(err)
			}
			clk.advance(3 * time.Hour)

			st := stateOf(t, run)

			if st.State != tt.want || st.Finished == nil || st.Finished.End != tt.want || st.Finished.StoppedWhile != "" {
				t.Fatalf("the run once its process went is %s, closed %+v; want closed as %s", st.State, st.Finished, tt.want)
			}
			var kinds []seam.StepKind
			for _, s := range st.Finished.Next {
				kinds = append(kinds, s.Kind)
			}
			if !slices.Equal(kinds, tt.next) || st.Finished.Next[len(kinds)-1].Command != tt.last {
				t.Errorf("the close's next steps = %+v, want %v, the last %q", st.Finished.Next, tt.next, tt.last)
			}
			if want := st.EndedAt.Sub(st.StartedAt); st.Finished.Duration != want {
				t.Errorf("the close's duration = %v, want %v, to the run's end", st.Finished.Duration, want)
			}
		})
	}
}

// 4.6.6: a cancelling run whose process stopped closes failed, as nobody
// knows whether the cancel's interrupt reached Terragrunt, and says what it
// was doing when the cancel landed.
func TestADeadCancellingRunSaysWhatItWasDoing(t *testing.T) {
	s := openStore(t, newClock())
	run, lease, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
	approve(t, run, q1)
	if _, err := run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}

	st := stateOf(t, run)

	if st.Finished == nil || st.Finished.End != seam.StateFailed || st.Finished.StoppedWhile != seam.StateApplying {
		t.Errorf("the dead cancelling run's close = %+v, want failed, stopped while applying", st.Finished)
	}
}

// The close is dated when the death is noticed, and its time runs to then.
func TestADeadRunsCloseIsDatedWhenItsDeathIsNoticed(t *testing.T) {
	clk := newClock()
	run := deadRun(t, openStore(t, clk))
	clk.advance(45 * time.Minute)

	st := stateOf(t, run)

	noticed := epoch.Add(45 * time.Minute)
	if !st.EndedAt.Equal(noticed) || st.Finished == nil || st.Finished.Duration != 45*time.Minute {
		t.Errorf("the close = ended %v, %+v, want ended %v after 45m", st.EndedAt, st.Finished, noticed)
	}
}

func TestARunIsClosedAsFailedOnce(t *testing.T) {
	s := openStore(t, newClock())
	run := deadRun(t, s)

	stateOf(t, run)
	stateOf(t, run)
	if _, err := s.List(t.Context()); err != nil {
		t.Fatal(err)
	}

	if got := count(t, run, seam.TypeRunFinished); got != 1 {
		t.Errorf("the record holds %d closes, want one", got)
	}
}

// Readers that find one dead run at once close it once between them.
func TestSeveralReadersCloseADeadRunOnce(t *testing.T) {
	stateDir, clk := t.TempDir(), newClock()
	run := deadRun(t, openStoreIn(t, stateDir, clk))
	const readers = 8
	var wg sync.WaitGroup
	for range readers {
		reader, err := openStoreIn(t, stateDir, clk).Run(run.Code())
		if err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			if _, err := reader.State(t.Context()); err != nil {
				t.Errorf("State() error = %v", err)
			}
		})
	}
	wg.Wait()

	if got := count(t, run, seam.TypeRunFinished); got != 1 {
		t.Errorf("%d readers closed the run %d times, want once", readers, got)
	}
}

// Probes ask for a shared lock, so one probe never takes another's for the
// run's process: a dead run still reads as dead while another probe looks.
func TestProbesDontCollide(t *testing.T) {
	run := deadRun(t, openStore(t, newClock()))
	probe, err := os.Open(filepath.Join(run.Dir(), "live.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = probe.Close() }()
	if err := syscall.Flock(int(probe.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}

	if got := stateOf(t, run).State; got != seam.StateFailed {
		t.Errorf("a dead run probed while another probe looks is %s, want failed", got)
	}
}

// A tool the run's process started, left running once the process died,
// can't keep the run looking alive.
func TestAToolLeftRunningCantKeepADeadRunAlive(t *testing.T) {
	stateDir := t.TempDir()
	s := openStoreIn(t, stateDir, newClock())
	run, lease, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	process := again(t, "hold", "-record.dir="+stateDir, "-record.code="+string(run.Code()))
	stdout, err := process.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	handOff(t, process, lease)
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("reading the tool's pid: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = syscall.Kill(pid, syscall.SIGKILL) }()
	if got := stateOf(t, run).State; got != seam.StatePlanning {
		t.Fatalf("the run with its process alive is %s, want planning", got)
	}

	kill(t, process)

	if got := stateOf(t, run).State; got != seam.StateFailed {
		t.Errorf("the run once its process died, its tool still running, is %s, want failed", got)
	}
}

// Adopt takes up the run's lease alone, held: an fd on another file, on the
// lease another holds, or on a lease no process holds, is refused.
func TestAdoptRefusesAnFdThatIsntTheRunsLeaseHeld(t *testing.T) {
	tests := []struct {
		name  string
		file  string
		lease func(*testing.T, *record.Store) *record.Run
	}{
		{"the events file", "events.jsonl", func(t *testing.T, s *record.Store) *record.Run {
			t.Helper()
			return startRun(t, s, apply(api))
		}},
		{"the lease another holds", "live.lock", func(t *testing.T, s *record.Store) *record.Run {
			t.Helper()
			return startRun(t, s, apply(api))
		}},
		{"the lease no process holds", "live.lock", deadRun},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openStore(t, newClock())
			run := tt.lease(t, s)
			other, err := os.OpenFile(filepath.Join(run.Dir(), tt.file), os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = other.Close() }()

			if _, err := s.Adopt(run.Code(), other.Fd()); err == nil {
				t.Errorf("Adopt() of an fd on %s error = nil, want it refused", tt.name)
			}
		})
	}
}

// A wait for a run's lock ends when its context does.
func TestAWaitForARunsLockEndsWithItsContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startRun(t, openStore(t, newClock()), apply(api))
		holder, err := os.OpenFile(filepath.Join(run.Dir(), "events.jsonl"), os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = holder.Close() }()
		if err := syscall.Flock(int(holder.Fd()), syscall.LOCK_EX); err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithTimeout(t.Context(), time.Minute)
		defer stop()

		_, _, err = run.Append(ctx, seam.NoteAttached{Text: "waits"})

		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("Append() while another holds the run's lock error = %v, want the context's deadline", err)
		}
	})
}

// A cancel's try to interrupt the tools of a run whose process holds its
// lease, as it tries every second, never waits on the run's lock: it
// probes the lease first.
func TestAnInterruptsTryWhileTheRunsProcessLivesNeverWaitsOnItsLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		run := startRun(t, openStore(t, newClock()), apply(api))
		holder, err := os.OpenFile(filepath.Join(run.Dir(), "events.jsonl"), os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = holder.Close() }()
		if err := syscall.Flock(int(holder.Fd()), syscall.LOCK_EX); err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithTimeout(t.Context(), time.Minute)
		defer stop()

		sent, err := run.InterruptOrphaned(ctx, func(int) error { return nil })

		if sent || err != nil {
			t.Errorf("InterruptOrphaned() while another holds the run's lock = %t, %v, want nothing sent, at once", sent, err)
		}
	})
}

// A run's own process never probes its lease: where flock is emulated by
// fcntl's locks, closing the probe's file would drop the lease. Its lease
// unreadable, a probe would fail.
func TestTheRunsOwnProcessNeverProbesItsLease(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file whatever its mode")
	}
	s := openStore(t, newClock())
	run, lease, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	leaseFile := filepath.Join(run.Dir(), "live.lock")
	if err := os.Chmod(leaseFile, 0); err != nil {
		t.Fatal(err)
	}

	if st, err := run.State(t.Context()); err != nil || st.Unreadable != nil || st.Unsettled != nil {
		t.Errorf("State() in the run's own process = unreadable for %v, unsettled for %v, %v, want its lease never probed",
			st.Unreadable, st.Unsettled, err)
	}

	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := run.State(t.Context())
	if err != nil || !errors.Is(st.Unsettled, os.ErrPermission) || st.Unreadable != nil || !st.Live() || !st.Holds() {
		t.Errorf("State() in another process = %s, unsettled for %v, unreadable for %v, holding %v, %v, "+
			"want it live, holding its units, the lease that can't be probed its Unsettled", st.State, st.Unsettled, st.Unreadable, st.Holds(), err)
	}
}

// 4.6.6: a run is judged by its boot alone, never by the name its machine
// went by, which a network can change under it: in the same boot, a run
// whose lease is held is live, and one whose lease is free is gone.
func TestARunIsJudgedByItsBootNotItsMachinesName(t *testing.T) {
	stateDir, clk := t.TempDir(), newClock()
	renamed := here
	renamed.Name = "build-01.local"
	open := func(host seam.Host) *record.Store {
		s, err := record.Open(record.Config{Dir: stateDir, Identity: identity, Now: clk.Now, Host: host, LongestPlanExpiry: longest})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	live := startRun(t, open(renamed), apply(etl))
	dead := deadRun(t, open(renamed))
	s := open(here)

	tests := []struct {
		name string
		run  *record.Run
		want seam.State
	}{
		{"its lease held", live, seam.StatePlanning},
		{"its lease free", dead, seam.StateFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run, err := s.Run(tt.run.Code())
			if err != nil {
				t.Fatal(err)
			}
			if got := stateOf(t, run).State; got != tt.want {
				t.Errorf("run %s, recorded under another name in this boot, is %s, want %s", run.Code(), got, tt.want)
			}
		})
	}
}

// A run that started before its host last booted has lost its process,
// whatever its lease says.
func TestARunFromAnEarlierBootIsGone(t *testing.T) {
	stateDir, clk := t.TempDir(), newClock()
	before, err := record.Open(record.Config{
		Dir: stateDir, Identity: identity, Now: clk.Now, Host: seam.Host{Name: "build-01", Boot: "first"}, LongestPlanExpiry: longest,
	})
	if err != nil {
		t.Fatal(err)
	}
	run := startRun(t, before, apply(api))
	after, err := record.Open(record.Config{
		Dir: stateDir, Identity: identity, Now: clk.Now, Host: seam.Host{Name: "build-01", Boot: "second"}, LongestPlanExpiry: longest,
	})
	if err != nil {
		t.Fatal(err)
	}
	rebooted, err := after.Run(run.Code())
	if err != nil {
		t.Fatal(err)
	}

	if got := stateOf(t, rebooted).State; got != seam.StateFailed {
		t.Errorf("a run from before its host booted is %s, want failed", got)
	}
}
