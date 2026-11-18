package record_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

func planFile(t *testing.T, run *record.Run, round int, u unit.Path) string {
	t.Helper()
	p, err := run.PlanFile(round, u)
	if err != nil {
		t.Fatalf("PlanFile(%d, %s) error = %v", round, u, err)
	}
	return p
}

// 7.5.3: plan files hold sensitive values in plain text, so only the user
// can read them.
func TestAPlanFileIsTheUsersAlone(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))

	p := planFile(t, run, 1, api)

	if got := mode(t, p); got != 0o600 {
		t.Errorf("PlanFile() made %s with mode %v, want 0600", p, got)
	}
	if got := mode(t, filepath.Dir(p)); got != 0o700 {
		t.Errorf("PlanFile() made %s with mode %v, want 0700", filepath.Dir(p), got)
	}
}

func TestAUnitsPlanTightensAPlanFileTheToolLeftLoose(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	p := planFile(t, run, 1, api)
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatal(err)
	}

	appendAll(t, run, seam.UnitPlanned{Unit: api, Round: 1})

	if got := mode(t, p); got != 0o600 {
		t.Errorf("plan file %s after its UnitPlanned has mode %v, want 0600", p, got)
	}
}

// Each unit has a plan file of its own, even where its path differs from
// another's only in case, which a folder that ignores case reads as one
// name, or is longer than a name may be.
func TestEachUnitHasAPlanFileOfItsOwn(t *testing.T) {
	upper := path("acme-prod/production/API")
	deep := path(strings.Repeat("nested/", 60) + "api")
	run := startRun(t, openStore(t, newClock()), apply(api, upper, deep))

	files := []string{planFile(t, run, 1, api), planFile(t, run, 1, upper), planFile(t, run, 1, deep)}

	for i, f := range files {
		if filepath.Dir(f) != filepath.Dir(files[0]) || slices.ContainsFunc(files[i+1:], func(g string) bool {
			return strings.EqualFold(f, g)
		}) {
			t.Errorf("PlanFile() of %s, %s and %s = %v, want three files in round 1's folder, apart in any case", api, upper,
				deep, files)
		}
	}
}

// 4.5.10: a unit's plan file goes as soon as a later round's replaces it.
func TestALaterRoundsPlanReplacesTheUnitsEarlierOne(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api, etl))
	first, other := planFile(t, run, 1, etl), planFile(t, run, 1, api)
	appendAll(t, run, seam.UnitPlanned{Unit: etl, Round: 1}, seam.UnitPlanned{Unit: api, Round: 1},
		summary(1, 2, seam.NeedClick, api), asks(1, seam.NeedClick))
	approve(t, run, q1)
	appendAll(t, run, seam.RoundFinished{Round: 1, Waiting: []seam.UnitWait{waits(etl)}})
	second := planFile(t, run, 2, etl)

	appendAll(t, run, seam.UnitPlanned{Unit: etl, Round: 2})

	if exists(t, first) || !exists(t, second) || !exists(t, other) {
		t.Errorf("after round 2's plan of %s: round 1's there %v, round 2's %v, %s's %v; want only round 1's of %s gone",
			etl, exists(t, first), exists(t, second), api, exists(t, other), etl)
	}
}

// 4.5.9: plan files go once applied.
func TestAUnitsPlanFileGoesOnceItApplies(t *testing.T) {
	run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api, database)
	applied, waiting := planFile(t, run, 1, api), planFile(t, run, 1, database)
	approve(t, run, q1)
	appendAll(t, run, seam.ApplyStarted{Round: 1})

	appendAll(t, run, seam.UnitApplied{Unit: api, Round: 1})

	if exists(t, applied) || !exists(t, waiting) {
		t.Errorf("after %s applied: its plan file there %v, %s's %v; want only %s's gone",
			api, exists(t, applied), database, exists(t, waiting), api)
	}
}

// planned starts an apply of api and database on s that waits for the
// click, a plan file saved for each.
func planned(t *testing.T, s *record.Store) (*record.Run, *record.Lease) {
	t.Helper()
	run, lease, err := s.Start(t.Context(), apply(api, database), record.Facts{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	planFile(t, run, 1, api)
	planFile(t, run, 1, database)
	appendAll(t, run, seam.UnitPlanned{Unit: api, Round: 1}, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))
	return run, lease
}

// 4.5.9, 4.5.10: a run that closes, done or failed, keeps no plan file.
func TestAClosedRunKeepsNoPlanFile(t *testing.T) {
	for _, end := range []seam.State{seam.StateDone, seam.StateFailed} {
		t.Run(string(end), func(t *testing.T) {
			run, _ := planned(t, openStore(t, newClock()))
			approve(t, run, q1)

			appendAll(t, run, finished(end))

			if plansLeft(t, run) {
				t.Errorf("a run closed %s kept its plan files, want them deleted", end)
			}
		})
	}
}

// 4.5.9: a run whose question is answered no, cancelled or left to expire
// keeps no plan file.
func TestARunEndedAtItsQuestionKeepsNoPlanFile(t *testing.T) {
	tests := []struct {
		name string
		end  func(run *record.Run) (record.RunState, error)
	}{
		{"rejected", func(run *record.Run) (record.RunState, error) {
			return run.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal)
		}},
		{"cancelled", func(run *record.Run) (record.RunState, error) {
			return run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal)
		}},
		{"expired", func(run *record.Run) (record.RunState, error) { return run.Expire(t.Context(), q1) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run, _ := planned(t, openStore(t, newClock()))

			if _, err := tt.end(run); err != nil {
				t.Fatal(err)
			}

			if plansLeft(t, run) {
				t.Errorf("a run %s kept its plan files, want them deleted", tt.name)
			}
		})
	}
}

// 4.6.6: a run closed as failed, its process gone, keeps no plan file.
func TestADeadRunKeepsNoPlanFile(t *testing.T) {
	run, lease := planned(t, openStore(t, newClock()))
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}

	stateOf(t, run)

	if plansLeft(t, run) {
		t.Error("a dead run kept its plan files, want them deleted")
	}
}

// A run that ended with its plan files left, as where their deletion
// failed, loses them at the next start.
func TestAStartDropsThePlanFilesOfEveryEndedRun(t *testing.T) {
	s := openStore(t, newClock())
	run := startRun(t, s, apply(api))
	appendAll(t, run, finished(seam.StateDone))
	planFile(t, run, 1, api)

	startRun(t, s, apply(etl))

	if plansLeft(t, run) {
		t.Error("an ended run kept its plan files past a start, want them deleted")
	}
}

// stuckPlan saves a plan file for unit in round 1 that can't be deleted.
func stuckPlan(t *testing.T, run *record.Run, u unit.Path) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root deletes a file whatever its folder's mode")
	}
	p := planFile(t, run, 1, u)
	if err := os.Chmod(filepath.Dir(p), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(p), 0o700) })
}

// recordedAs is the *RecordedError in err, failing the test where there's
// none.
func recordedAs(t *testing.T, err error) *record.RecordedError {
	t.Helper()
	got, ok := errors.AsType[*record.RecordedError](err)
	if !ok {
		t.Fatalf("error = %v, want a *RecordedError", err)
	}
	return got
}

// An event is recorded whether or not the plan files it makes needless can
// go: where they can't, the error says it was recorded, with its entry and
// the state it left.
func TestAnEventWhosePlanFilesCantGoIsRecordedAllTheSame(t *testing.T) {
	run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api)
	stuckPlan(t, run, api)
	approve(t, run, q1)
	appendAll(t, run, seam.ApplyStarted{Round: 1})

	e, _, err := run.Append(t.Context(), seam.UnitApplied{Unit: api, Round: 1})

	got := recordedAs(t, err)
	if e.Event == nil || !reflect.DeepEqual(got.Entry, e) || got.Run.Code != run.Code() || got.Run.State != seam.StateApplying {
		t.Errorf("Append() whose plan file can't go = %+v, recorded %+v as %s, want its entry, the run applying", e, got.Entry, got.Run.State)
	}
	if got := count(t, run, seam.TypeUnitApplied); got != 1 {
		t.Errorf("the record holds %d UnitApplied, want it recorded", got)
	}
}

// An answer that lands, whose plan files can't go after, says it landed.
func TestARejectWhosePlanFilesCantGoSaysItLanded(t *testing.T) {
	run := waitingRun(t, openStore(t, newClock()), seam.NeedClick, api)
	stuckPlan(t, run, api)

	st, err := run.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal)

	got := recordedAs(t, err)
	if got.Entry.Event != rejected || got.Run.State != seam.StateRejected || st.State != seam.StateRejected {
		t.Errorf("Reject() = %s, recorded %+v as %s, want the rejection recorded", st.State, got.Entry.Event, got.Run.State)
	}
	if _, refused := errors.AsType[*record.NotWaitingError](err); refused {
		t.Errorf("Reject() error = %v, want no refusal", err)
	}
}

// 7.5.2: the masked plan JSON is kept, so show works once the plan files are
// gone.
func TestTheMaskedPlanJSONOutlivesThePlanFiles(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	masked := []byte(`{"resource_changes":[{"address":"aws_db_instance.main","change":{"after":{"password":"(sensitive)"}}}]}`)
	if err := run.SavePlanJSON(1, api, masked); err != nil {
		t.Fatalf("SavePlanJSON() error = %v", err)
	}

	appendAll(t, run, finished(seam.StateDone))

	got, err := run.PlanJSON(1, api)
	if err != nil || !bytes.Equal(got, masked) {
		t.Errorf("PlanJSON() after the run ended = %s, %v, want %s", got, err, masked)
	}
}

// What the record never kept, it says it doesn't keep.
func TestWhatARecordDoesntKeepIsNotKept(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	if err := os.Remove(filepath.Join(run.Dir(), "facts.json")); err != nil {
		t.Fatal(err)
	}

	_, planErr := run.PlanJSON(1, api)
	_, factsErr := run.Facts()
	_, logErr := run.ReadLog()

	for name, err := range map[string]error{"PlanJSON": planErr, "Facts": factsErr, "ReadLog": logErr} {
		if !errors.Is(err, record.ErrNotKept) {
			t.Errorf("%s() of what isn't kept error = %v, want ErrNotKept", name, err)
		}
	}
}

// 10.2.4: the log keeps the tools' bytes as they wrote them.
func TestTheLogKeepsTheToolsBytes(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))
	written := []byte("\x1b[1mPlan:\x1b[0m 1 to add\r\nbad \xff byte\n")
	log, err := run.LogFile()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := log.Write(written); err != nil {
		t.Fatal(err)
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}

	r, err := run.ReadLog()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	got, err := io.ReadAll(r)
	if err != nil || !bytes.Equal(got, written) {
		t.Errorf("the log reads %q, %v, want %q", got, err, written)
	}
}
