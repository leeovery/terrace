package record_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// drawing draws codes in the order given, failing the test once they run out.
func drawing(t *testing.T, codes ...string) func() (string, error) {
	t.Helper()
	var mu sync.Mutex
	return func() (string, error) {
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

func openDrawing(t *testing.T, clk *clock, codes ...string) *record.Store {
	t.Helper()
	s, err := record.Open(record.Config{Dir: t.TempDir(), Identity: identity, Now: clk.Now, NewCode: drawing(t, codes...), Host: here})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func codesOf(t *testing.T, s *record.Store) []string {
	t.Helper()
	runs, err := s.List(t.Context())
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	var codes []string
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
		Unset: []string{"AWS_PROFILE", "TF_VAR_region"},
		Root:  "/home/acme/infra",
	}
	run, lease, err := s.Start(t.Context(), apply(api), facts)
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
	if err != nil || !slices.Equal(got.Tools, facts.Tools) || !slices.Equal(got.Unset, facts.Unset) || got.Root != facts.Root {
		t.Errorf("Facts() = %+v, %v, want %+v", got, err, facts)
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

// 4.1.2: a refused run gets no code and no record.
func TestARefusedStartGetsNoCodeAndNoRecord(t *testing.T) {
	s := openDrawing(t, newClock(), "k7f2")
	waitingRun(t, s, seam.NeedClick, api)

	_, _, err := s.Start(t.Context(), apply(api), record.Facts{})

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
				s, err := record.Open(record.Config{Dir: dir, Identity: identity, Now: clk.Now, Host: here})
				if err != nil {
					t.Error(err)
					return
				}
				<-ready
				runs[i], leases[i], errs[i] = s.Start(t.Context(), apply(api, database), record.Facts{})
			})
		}
		close(ready)
		wg.Wait()

		var winners []string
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
			started, lease, startErr = other.Start(t.Context(), apply(api), record.Facts{})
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

func TestStartClearsARecordAStartLeftHalfMade(t *testing.T) {
	s := openDrawing(t, newClock(), "k7f2")
	half := filepath.Join(s.Dir(), "runs", "z2z2")
	if err := os.Mkdir(half, 0o700); err != nil {
		t.Fatal(err)
	}

	startRun(t, s, apply(api))

	if _, err := os.Stat(half); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("half-made record %s after a start: %v, want it gone", half, err)
	}
}

func TestStartRefusesACodeOfTheWrongForm(t *testing.T) {
	s := openDrawing(t, newClock(), "k1f2")
	if _, _, err := s.Start(t.Context(), apply(api), record.Facts{}); err == nil {
		t.Error("Start() with code k1f2 drawn error = nil, want it refused")
	}
}

func TestStartGivesUpWhenEveryCodeDrawnIsTaken(t *testing.T) {
	codes := []string{"k7f2"}
	for range 100 {
		codes = append(codes, "k7f2")
	}
	s := openDrawing(t, newClock(), codes...)
	startRun(t, s, apply(api))

	if _, _, err := s.Start(t.Context(), apply(etl), record.Facts{}); err == nil {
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

	if got, want := codesOf(t, s), []string{"b6m3", "h3w8", "k7f2"}; !slices.Equal(got, want) {
		t.Errorf("List() = %v, want %v", got, want)
	}
}

// notFound reports whether err says no kept run has the code.
func notFound(err error) bool {
	_, ok := errors.AsType[*record.NotFoundError](err)
	return ok
}
