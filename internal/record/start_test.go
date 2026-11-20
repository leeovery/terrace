package record_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// drawing draws codes in the order given, failing the test once they run out.
func drawing(t *testing.T, codes ...seam.Code) func() (seam.Code, error) {
	t.Helper()
	var mu sync.Mutex
	return func() (seam.Code, error) {
		mu.Lock()
		defer mu.Unlock()
		if len(codes) == 0 {
			t.Error("drew more codes than the test gave")
			return "", errors.New("no codes left")
		}
		code := codes[0]
		codes = codes[1:]
		return code, nil
	}
}

func openDrawing(t *testing.T, clk *clock, codes ...seam.Code) *record.Store {
	t.Helper()
	s, err := record.Open(record.Config{Dir: t.TempDir(), Identity: identity, Now: clk.Now, NewCode: drawing(t, codes...), Host: here, LongestPlanExpiry: longest})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func codesOf(t *testing.T, s *record.Store) []seam.Code {
	t.Helper()
	runs, err := s.List(t.Context())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	var codes []seam.Code
	for _, r := range runs {
		codes = append(codes, r.Code)
	}
	return codes
}

func TestStartWritesTheRunsRecordWithItsLeaseHeld(t *testing.T) {
	clk := newClock()
	s := openDrawing(t, clk, "k7f2")
	facts := record.Facts{
		Tools: []record.Tool{{Name: "terragrunt", Version: "0.93.4"}, {Name: "tofu", Version: "1.10.6"}},
		Phases: []record.PhaseFacts{
			{Phase: config.PhasePlan, Profile: "acme-prod", Unset: []string{"AWS_PROFILE", "TF_VAR_region"}},
			{Phase: config.PhaseApply, Unset: []string{"TF_VAR_region"}},
		},
		Root: "/home/acme/infra",
	}
	run, lease, err := s.Start(t.Context(), apply(api), facts, nil)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer func() { _ = lease.Close() }()
	clk.advance(time.Hour)

	st := stateOf(t, run)

	if st.Code != "k7f2" || st.State != seam.StatePlanning || !st.StartedAt.Equal(epoch) {
		t.Errorf("State() = %s %s from %v, want k7f2 planning from %v", st.Code, st.State, st.StartedAt, epoch)
	}
	if st.Host != here {
		t.Errorf("State().Host = %+v, want the store's, %+v", st.Host, here)
	}
	got, err := run.Facts()
	if err != nil || !reflect.DeepEqual(got, facts) {
		t.Errorf("Facts() = %+v, %v, want %+v", got, err, facts)
	}
}

// 4.1.9: the run's process reads what it runs with from the record, which
// keeps it from the run's first event, readable by the user alone.
func TestStartKeepsTheRunsInputFromItsStart(t *testing.T) {
	s := openStore(t, newClock())
	input := []byte(`{"root":"/home/acme/infra"}`)

	run, lease, err := s.Start(t.Context(), apply(api), record.Facts{}, input)
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	defer func() { _ = lease.Close() }()

	got, err := run.Input()
	if err != nil || string(got) != string(input) {
		t.Errorf("Input() = %s, %v, want %s", got, err, input)
	}
	info, err := os.Stat(filepath.Join(run.Dir(), "input"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the input's file = %v, %v, want the user's alone", info, err)
	}
}

func TestInputOfARunStartedWithNoneIsNotKept(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))

	if _, err := run.Input(); !errors.Is(err, record.ErrNotKept) {
		t.Errorf("Input() error = %v, want ErrNotKept", err)
	}
}

// A run's process writes its stderr to a file in its folder, readable by
// the user alone, so a crash leaves its words there.
func TestStderrFileKeepsWhatTheRunsProcessWrites(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	for _, line := range []string{"first\n", "second\n"} {
		f, err := run.StderrFile()
		if err != nil {
			t.Fatalf("StderrFile() error = %v", err)
		}
		if _, err := f.WriteString(line); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}

	path := filepath.Join(run.Dir(), "stderr")
	b, err := os.ReadFile(path)
	if err != nil || string(b) != "first\nsecond\n" {
		t.Errorf("the stderr file = %q, %v, want both lines, in order", b, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the stderr file = %v, %v, want the user's alone", info, err)
	}
}

func TestFactsKeepTheirStoredForm(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	b, err := os.ReadFile(filepath.Join(run.Dir(), "facts.json"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"tools":[],"root":"/home/acme/infra"}`; string(b) != want {
		t.Errorf("facts.json = %s, want %s", b, want)
	}
}

func TestFactsKeepEachPhasesCredentialsInTheirStoredForm(t *testing.T) {
	s := openStore(t, newClock())
	run, lease, err := s.Start(t.Context(), apply(api), record.Facts{
		Phases: []record.PhaseFacts{
			{Phase: config.PhasePlan, Profile: "acme-prod", Unset: []string{"AWS_PROFILE"}},
			{Phase: config.PhaseApply, EnvironmentEmpty: true},
		},
		Root: "/home/acme/infra",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lease.Close() }()
	b, err := os.ReadFile(filepath.Join(run.Dir(), "facts.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"tools":[],"phases":[{"phase":"plan","profile":"acme-prod","unset":["AWS_PROFILE"]},{"phase":"apply","environment_empty":true}],"root":"/home/acme/infra"}`
	if string(b) != want {
		t.Errorf("facts.json = %s, want %s", b, want)
	}
}

// 6.1.3: a phase the start didn't know, as a plan's apply once its offer is
// taken, joins the run's facts after those it knew, once: a phase they hold
// already stays as they say.
func TestAddPhaseAddsAPhaseTheStartDidntKnowOnce(t *testing.T) {
	s := openStore(t, newClock())
	plan := record.PhaseFacts{Phase: config.PhasePlan, Profile: "acme-prod-read", Unset: []string{"AWS_PROFILE"}}
	run, lease, err := s.Start(t.Context(), apply(api), record.Facts{Phases: []record.PhaseFacts{plan}, Root: "/home/acme/infra"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lease.Close() }()
	applying := record.PhaseFacts{Phase: config.PhaseApply, Profile: "acme-prod", Unset: []string{"AWS_PROFILE"}}

	if err := run.AddPhase(applying); err != nil {
		t.Fatalf("AddPhase() error = %v", err)
	}
	if err := run.AddPhase(record.PhaseFacts{Phase: config.PhaseApply, Profile: "acme-staging"}); err != nil {
		t.Fatalf("AddPhase() again error = %v", err)
	}

	got, err := run.Facts()
	if want := []record.PhaseFacts{plan, applying}; err != nil || !reflect.DeepEqual(got.Phases, want) || got.Root != "/home/acme/infra" {
		t.Errorf("Facts() = %+v, %v, want the phases %+v and the root kept", got, err, want)
	}
}

// 4.1.2: a refused run gets no code and no record.
func TestARefusedStartGetsNoCodeAndNoRecord(t *testing.T) {
	s := openDrawing(t, newClock(), "k7f2")
	waitingRun(t, s, seam.NeedClick, api)

	_, _, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)

	if overlap, ok := errors.AsType[*record.OverlapError](err); !ok || overlap.Run.Code != "k7f2" {
		t.Fatalf("Start() error = %v, want an overlap naming k7f2", err)
	}
	dirs, err := os.ReadDir(filepath.Join(s.Dir(), "runs"))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) != 1 {
		t.Errorf("runs folder holds %d records after a refused start, want k7f2's alone", len(dirs))
	}
}

func TestStartsRacingForTheSameUnitsLetExactlyOneThrough(t *testing.T) {
	for round := range 5 {
		dir, clk := t.TempDir(), newClock()
		const racers = 8
		var (
			wg     sync.WaitGroup
			ready  = make(chan struct{})
			runs   = make([]*record.Run, racers)
			errs   = make([]error, racers)
			leases = make([]*record.Lease, racers)
		)
		for i := range racers {
			wg.Go(func() {
				s, err := record.Open(record.Config{Dir: dir, Identity: identity, Now: clk.Now, Host: here, LongestPlanExpiry: longest})
				if err != nil {
					t.Error(err)
					return
				}
				<-ready
				runs[i], leases[i], errs[i] = s.Start(t.Context(), apply(api, database), record.Facts{}, nil)
			})
		}
		close(ready)
		wg.Wait()

		var winners []seam.Code
		for i, err := range errs {
			if err == nil {
				winners = append(winners, runs[i].Code())
				_ = leases[i].Close()
			}
		}
		if len(winners) != 1 {
			t.Fatalf("race %d: %d starts passed (%v), want exactly one", round, len(winners), winners)
		}
		for _, err := range errs {
			if err == nil {
				continue
			}
			if overlap, ok := errors.AsType[*record.OverlapError](err); !ok || overlap.Run.Code != winners[0] {
				t.Errorf("race %d: a losing start's error = %v, want an overlap naming %s", round, err, winners[0])
			}
		}
	}
}

// 4.2.5: a start and the taking of an offer of the same units can't both
// pass: the one second is refused, naming the first.
func TestAStartRacingAnOfferBeingTakenLetsOneThrough(t *testing.T) {
	for round := range 10 {
		stateDir, clk := t.TempDir(), newClock()
		offer := offeredPlan(t, openStoreIn(t, stateDir, clk), api)
		other := openStoreIn(t, stateDir, clk)
		var (
			wg                sync.WaitGroup
			ready             = make(chan struct{})
			takeErr, startErr error
			started           *record.Run
			lease             *record.Lease
		)
		wg.Go(func() {
			<-ready
			_, takeErr = offer.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal)
		})
		wg.Go(func() {
			<-ready
			started, lease, startErr = other.Start(t.Context(), apply(api), record.Facts{}, nil)
		})
		close(ready)
		wg.Wait()
		if startErr == nil {
			_ = lease.Close()
		}

		_, takeOverlap := errors.AsType[*record.OverlapError](takeErr)
		_, startOverlap := errors.AsType[*record.OverlapError](startErr)
		switch {
		case takeErr == nil && startOverlap:
		case startErr == nil && takeOverlap:
			if got := stateOf(t, offer).State; got != seam.StatePlanned {
				t.Errorf("race %d: the offer refused is %s, want it still planned", round, got)
			}
		default:
			t.Errorf("race %d: taking the offer = %v, starting %v = %v; want one through, the other refused as overlapping",
				round, takeErr, started, startErr)
		}
	}
}

func TestACodeIsUniqueAmongKeptRuns(t *testing.T) {
	s := openDrawing(t, newClock(), "k7f2", "k7f2", "h3w8")
	startRun(t, s, apply(api))

	run := startRun(t, s, apply(etl))

	if run.Code() != "h3w8" {
		t.Errorf("a second run's code = %s, want h3w8, k7f2 being kept", run.Code())
	}
}

// 4.S19: a code kept from 20 days ago is never given again.
func TestACodeKeptFrom20DaysAgoIsNeverGiven(t *testing.T) {
	clk := newClock()
	s := openDrawing(t, clk, "k7f2", "k7f2", "m5k3")
	old := startRun(t, s, apply(api))
	appendAll(t, old, finished(seam.StateDone))
	clk.advance(20 * 24 * time.Hour)

	run := startRun(t, s, apply(api))

	if run.Code() != "m5k3" {
		t.Errorf("the new run's code = %s, want m5k3, k7f2 being kept", run.Code())
	}
}

// 10.S4: a record 31 days old is pruned when a run starts, and its code may
// be given again.
func TestARecord31DaysOldIsPrunedAndItsCodeFreed(t *testing.T) {
	clk := newClock()
	s := openDrawing(t, clk, "k7f2", "k7f2")
	old := startRun(t, s, apply(api))
	appendAll(t, old, finished(seam.StateDone))
	clk.advance(31 * 24 * time.Hour)

	run := startRun(t, s, plan(etl))

	entries, err := run.Entries()
	if err != nil {
		t.Fatal(err)
	}
	if run.Code() != "k7f2" {
		t.Errorf("the new run's code = %s, want k7f2, its record pruned", run.Code())
	}
	if len(entries) != 1 || !entries[0].Time.Equal(clk.Now()) {
		t.Errorf("the new k7f2's entries = %v, want its start alone, the old record gone", entries)
	}
}

// A run whose process died 31 days ago is closed and pruned by one sweep.
func TestADeadRun31DaysOldIsClosedAndPrunedInOneSweep(t *testing.T) {
	clk := newClock()
	s := openDrawing(t, clk, "k7f2", "h3w8")
	old := deadRun(t, s)
	clk.advance(31 * 24 * time.Hour)

	startRun(t, s, apply(api))

	if _, err := s.Run(old.Code()); !notFound(err) {
		t.Errorf("Run(%s) of a dead run 31 days old error = %v, want it pruned", old.Code(), err)
	}
}

func TestALiveRunsRecordIsNeverPruned(t *testing.T) {
	clk := newClock()
	s := openDrawing(t, clk, "k7f2", "h3w8")
	old := startRun(t, s, apply(api))
	clk.advance(31 * 24 * time.Hour)

	startRun(t, s, plan(etl))

	if _, err := s.Run(old.Code()); err != nil {
		t.Errorf("Run(%s) of a live run 31 days old error = %v, want it kept", old.Code(), err)
	}
}

// holdLease takes the lease in the run folder dir as another process would,
// until the test ends.
func holdLease(t *testing.T, dir string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(dir, "live.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
}

// noStarts are the records with no start this terrace knows: a folder with
// no events file, and a later terrace's.
var noStarts = []struct{ name, events string }{
	{"no events file", ""},
	{"a later terrace's start", `{"type":"RunBegun","time":"2026-11-17T14:00:00Z","payload":{}}` + "\n"},
}

// noStart makes run z2z2's folder in s, holding events.
func noStart(t *testing.T, s *record.Store, events string) string {
	t.Helper()
	dir := filepath.Join(s.Dir(), "runs", "z2z2")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if events != "" {
		if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte(events), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// aged makes dir last changed age before epoch.
func aged(t *testing.T, dir string, age time.Duration) {
	t.Helper()
	if err := os.Chtimes(dir, epoch.Add(-age), epoch.Add(-age)); err != nil {
		t.Fatal(err)
	}
}

func listed(t *testing.T, s *record.Store, code seam.Code) (record.RunState, bool) {
	t.Helper()
	runs, err := s.List(t.Context())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	i := slices.IndexFunc(runs, func(r record.RunState) bool { return r.Code == code })
	if i < 0 {
		return record.RunState{}, false
	}
	return runs[i], true
}

// 10.3.3: a record with no start this terrace knows, most likely a later
// terrace's, is kept within keeping, aged by its folder's last change as an
// unreadable run is, and listed, holding nothing where its lease is free.
func TestARecordWithNoStartIsKeptWithinKeeping(t *testing.T) {
	for _, tt := range noStarts {
		t.Run(tt.name, func(t *testing.T) {
			s := openDrawing(t, newClock(), "k7f2")
			aged(t, noStart(t, s, tt.events), 20*24*time.Hour)

			startRun(t, s, apply(api))

			st, ok := listed(t, s, "z2z2")
			if kind, _ := errkind.Of(st.Unreadable); !ok || !errors.Is(st.Unreadable, record.ErrNoStart) || kind != errkind.KindVersion {
				t.Errorf("List() has z2z2 %v, as %+v, want it unreadable, with no start this terrace knows, kind version", ok, st)
			}
		})
	}
}

// 10.3.3: a record with no start this terrace knows, its lease free, goes
// once its folder is past keeping.
func TestARecordWithNoStartGoesPastKeeping(t *testing.T) {
	for _, tt := range noStarts {
		t.Run(tt.name, func(t *testing.T) {
			s := openDrawing(t, newClock(), "k7f2")
			dir := noStart(t, s, tt.events)
			aged(t, dir, 31*24*time.Hour)

			startRun(t, s, apply(api))

			if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the record with no start, past keeping, after a start: %v, want it gone", err)
			}
		})
	}
}

// A record with no start this terrace knows whose lease a process holds is
// kept, however old, and holds every unit.
func TestARecordWithNoStartHoldsEveryUnitWhileItsLeaseIsHeld(t *testing.T) {
	for _, tt := range noStarts {
		t.Run(tt.name, func(t *testing.T) {
			s := openDrawing(t, newClock(), "k7f2")
			dir := noStart(t, s, tt.events)
			holdLease(t, dir)
			aged(t, dir, 31*24*time.Hour)

			_, _, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)

			overlap, ok := errors.AsType[*record.OverlapError](err)
			if !ok || overlap.Run.Code != "z2z2" || !errors.Is(overlap.Run.Unreadable, record.ErrNoStart) {
				t.Errorf("Start() error = %v, want an overlap naming z2z2, with no start this terrace knows", err)
			}
			if _, err := os.Stat(dir); err != nil {
				t.Errorf("the record with no start, its lease held, after a start: %v, want it kept", err)
			}
		})
	}
}

// making is the folder of a run a start is still making, as code.
func making(t *testing.T, s *record.Store, code string) string {
	t.Helper()
	dir := filepath.Join(s.Dir(), "runs", ".making-"+code)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// No reader sees a run its start is still making: no list holds it, no
// handle reaches it, it's in no start's way, and its code is no new run's.
func TestNoReaderSeesARunBeingMade(t *testing.T) {
	s := openDrawing(t, newClock(), "k7f2", "b6m3")
	holdLease(t, making(t, s, "k7f2"))

	run := startRun(t, s, apply(api))

	if run.Code() != "b6m3" {
		t.Errorf("Start() gave code %s, want b6m3, k7f2 being made", run.Code())
	}
	if got := codesOf(t, s); !slices.Equal(got, []seam.Code{"b6m3"}) {
		t.Errorf("List() = %v, want b6m3 alone", got)
	}
	if _, err := s.Run("k7f2"); !notFound(err) {
		t.Errorf("Run(k7f2) error = %v, want a *NotFoundError", err)
	}
}

// A start that died before its run was made leaves its folder, which a
// sweep deletes once it's past a minute old and its lease is free.
func TestASweepDropsTheFolderOfAStartThatDied(t *testing.T) {
	tests := []struct {
		name  string
		leave func(t *testing.T, dir string)
	}{
		{"before it took its lease", func(*testing.T, string) {}},
		{"after it took its lease", func(t *testing.T, dir string) {
			t.Helper()
			if err := os.WriteFile(filepath.Join(dir, "live.lock"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openStore(t, newClock())
			dir := making(t, s, "z2z2")
			tt.leave(t, dir)
			aged(t, dir, 2*time.Minute)

			startRun(t, s, apply(api))

			if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the dead start's folder after a sweep: %v, want it gone", err)
			}
		})
	}
}

// A sweep leaves a folder being made while its lease is held, or for its
// first minute.
func TestASweepLeavesAFolderBeingMade(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(t *testing.T, dir string)
	}{
		{"its lease held", func(t *testing.T, dir string) {
			t.Helper()
			holdLease(t, dir)
			aged(t, dir, 2*time.Minute)
		}},
		{"under a minute old", func(t *testing.T, dir string) {
			t.Helper()
			aged(t, dir, 30*time.Second)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openStore(t, newClock())
			dir := making(t, s, "z2z2")
			tt.arrange(t, dir)

			startRun(t, s, apply(api))

			if _, err := os.Stat(dir); err != nil {
				t.Errorf("the folder being made after a sweep: %v, want it kept", err)
			}
		})
	}
}

// A list alongside starts never sees a run half made, nor makes a start
// fail by probing its lease.
func TestAListAlongsideStartsSeesNoRunHalfMade(t *testing.T) {
	s := openStore(t, newClock())
	ctx, stop := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() {
		for ctx.Err() == nil {
			runs, err := s.List(ctx)
			if err != nil && ctx.Err() == nil {
				t.Errorf("List() alongside starts error = %v", err)
				return
			}
			for _, r := range runs {
				if r.Unreadable != nil {
					t.Errorf("List() alongside starts has %s unreadable for %v, want no run half made", r.Code, r.Unreadable)
					return
				}
			}
		}
	})

	for range 60 {
		_, lease, err := s.Start(t.Context(), plan(api), record.Facts{}, nil)
		if err != nil {
			t.Errorf("Start() alongside a list error = %v", err)
			break
		}
		_ = lease.Close()
	}
	stop()
	wg.Wait()
}

// One run a sweep can't tidy never stops a start: it's kept as it stands,
// for the next sweep to try again.
func TestARunASweepCantTidyNeverStopsAStart(t *testing.T) {
	tests := []struct {
		name  string
		spoil func(t *testing.T, run *record.Run)
		age   time.Duration
	}{
		{"its plan files can't go", func(t *testing.T, run *record.Run) {
			t.Helper()
			stuckPlan(t, run, api)
		}, 0},
		{"past keeping, its folder can't go", func(t *testing.T, run *record.Run) {
			t.Helper()
			asUser(t)
			if err := os.Chmod(run.Dir(), 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(run.Dir(), 0o700) })
		}, 31 * 24 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clk := newClock()
			s := openStore(t, clk)
			run := startRun(t, s, apply(api))
			appendAll(t, run, finished(seam.StateDone))
			tt.spoil(t, run)
			clk.advance(tt.age)

			_, lease, err := s.Start(t.Context(), apply(api), record.Facts{}, nil)
			if err != nil {
				t.Fatalf("Start() error = %v, want it to start", err)
			}
			_ = lease.Close()

			if st, ok := listed(t, s, run.Code()); !ok || st.State != seam.StateDone {
				t.Errorf("List() has %s %v, as %s, want it kept as it stands, done", run.Code(), ok, st.State)
			}
		})
	}
}

// A sweep deletes the temporary copies of a run's state file a writer that
// died mid-write left, whatever the state folder is called.
func TestASweepDropsATornCheckpointsLitter(t *testing.T) {
	s := openStoreIn(t, filepath.Join(t.TempDir(), "state[1]"), newClock())
	run := startRun(t, s, apply(api))
	litter := filepath.Join(run.Dir(), ".state.jsonl-123456")
	if err := os.WriteFile(litter, []byte(`{"v":2,"end":`), 0o600); err != nil {
		t.Fatal(err)
	}

	startRun(t, s, apply(etl))

	if _, err := os.Stat(litter); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the torn checkpoint's copy after a start: %v, want it gone", err)
	}
	if _, err := os.Stat(stateFile(run)); err != nil {
		t.Errorf("the run's state file after a start: %v, want it kept", err)
	}
}

// A run's handle reads on from what it last read only where it's the same
// events file: kept past its run's prune and its code drawn again, it's the
// new run's, read afresh, and never puts the old run's state in the new
// one's state file.
func TestAHandleKeptPastItsRunsPruneReadsItsCodesNewRunAfresh(t *testing.T) {
	clk := newClock()
	s := openDrawing(t, clk, "k7f2", "k7f2")
	stateDir := filepath.Dir(s.Dir())
	old := startRun(t, s, apply(api))
	appendAll(t, old, finished(seam.StateDone))
	clk.advance(31 * 24 * time.Hour)
	fresh := startRun(t, s, apply(etl, stream))
	for range 4 {
		appendAll(t, fresh, seam.NoteAttached{Text: "a note long enough to take the new run's record past the old one's"})
	}

	_, got, err := old.Append(t.Context(), seam.NoteAttached{Text: "through the old handle"})
	if err != nil {
		t.Fatal(err)
	}

	want := folded(t, fresh)
	if !reflect.DeepEqual(got, want) || got.Units[0].Path != etl {
		t.Errorf("Append() through the old handle = %+v, want the code's new run, as its events fold, %+v", got, want)
	}
	if read := stateOf(t, reopened(t, stateDir, fresh)); !reflect.DeepEqual(read, want) {
		t.Errorf("State() of the code's new run = %+v, want what its events fold to, %+v", read, want)
	}
}

func TestStartRefusesACodeOfTheWrongForm(t *testing.T) {
	s := openDrawing(t, newClock(), "k1f2")
	if _, _, err := s.Start(t.Context(), apply(api), record.Facts{}, nil); err == nil {
		t.Error("Start() with code k1f2 drawn error = nil, want it refused")
	}
}

func TestStartGivesUpWhenEveryCodeDrawnIsTaken(t *testing.T) {
	codes := []seam.Code{"k7f2"}
	for range 100 {
		codes = append(codes, "k7f2")
	}
	s := openDrawing(t, newClock(), codes...)
	startRun(t, s, apply(api))

	if _, _, err := s.Start(t.Context(), apply(etl), record.Facts{}, nil); err == nil {
		t.Error("Start() with no free code drawn error = nil, want an error")
	}
}

func TestListIsNewestFirst(t *testing.T) {
	clk := newClock()
	s := openDrawing(t, clk, "k7f2", "h3w8", "b6m3")
	startRun(t, s, apply(api))
	clk.advance(time.Minute)
	startRun(t, s, apply(etl))
	clk.advance(time.Minute)
	startRun(t, s, plan(api))

	if got, want := codesOf(t, s), []seam.Code{"b6m3", "h3w8", "k7f2"}; !slices.Equal(got, want) {
		t.Errorf("List() = %v, want %v", got, want)
	}
}

// notFound reports whether err says no kept run has the code.
func notFound(err error) bool {
	_, ok := errors.AsType[*record.NotFoundError](err)
	return ok
}
