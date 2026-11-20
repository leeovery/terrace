package record_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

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

func roundDir(t *testing.T, run *record.Run, round int) string {
	t.Helper()
	dir, err := run.RoundDir(round)
	if err != nil {
		t.Fatalf("RoundDir(%d) error = %v", round, err)
	}
	return dir
}

// planFile saves a plan file for u in round's folder, where Terragrunt
// saves one, with the mode OpenTofu gives it: readable by anyone.
func planFile(t *testing.T, run *record.Run, round int, u unit.Path) string {
	t.Helper()
	p := filepath.Join(roundDir(t, run, round), "plans", filepath.FromSlash(u.String()), "tfplan.tfplan")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("a saved plan of "+u.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// 7.5.3: plan files hold sensitive values in plain text, so the folder
// they're saved in is the user's alone, however loose the tool leaves them.
func TestARoundsFolderIsTheUsersAlone(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api))

	got := roundDir(t, run, 1)

	if want := filepath.Join(run.Dir(), "rounds", "1"); got != want || mode(t, got) != 0o700 || mode(t, filepath.Dir(got)) != 0o700 {
		t.Errorf("RoundDir(1) = %s, mode %v, in a folder of mode %v; want %s, 0700 in 0700",
			got, mode(t, got), mode(t, filepath.Dir(got)), want)
	}
}

// 4.5.9, 4.5.10: a round's plan files go once its apply finishes, and a
// later round's plans are saved afresh.
func TestARoundsPlanFilesGoOnceItsApplyFinishes(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api, etl))
	first := []string{planFile(t, run, 1, etl), planFile(t, run, 1, api)}
	appendAll(t, run, seam.UnitPlanned{Unit: etl, Round: 1}, seam.UnitPlanned{Unit: api, Round: 1},
		summary(1, 2, seam.NeedClick, api), asks(1, seam.NeedClick))
	approve(t, run, q1)
	appendAll(t, run, seam.ApplyStarted{Round: 1}, seam.UnitApplied{Unit: api, Round: 1})
	if !exists(t, first[0]) || !exists(t, first[1]) {
		t.Fatalf("round 1's plan files gone before its apply finished, want them kept until it does")
	}

	appendAll(t, run, seam.RoundFinished{Round: 1, Applied: []unit.Path{api}, Waiting: []seam.UnitWait{waits(etl)}})
	second := planFile(t, run, 2, etl)
	appendAll(t, run, seam.UnitPlanned{Unit: etl, Round: 2})

	if exists(t, filepath.Join(run.Dir(), "rounds", "1")) || !exists(t, second) {
		t.Errorf("after round 1 applied and round 2 planned: round 1's folder there %v, round 2's plan of %s %v; "+
			"want round 1's gone, round 2's kept", exists(t, filepath.Join(run.Dir(), "rounds", "1")), etl, exists(t, second))
	}
}

// Each unit's plan JSON is kept apart, one unit's folder holding another
// or the root's holding every one.
func TestEachUnitsPlanJSONIsKeptApart(t *testing.T) {
	units := []unit.Path{path("."), api, database}
	run := startRun(t, openStore(t, newClock()), apply(units...))
	for _, u := range units {
		if err := run.SavePlanJSON(1, u, []byte(`{"unit":"`+u.String()+`"}`)); err != nil {
			t.Fatalf("SavePlanJSON(1, %s) error = %v", u, err)
		}
	}

	for _, u := range units {
		if got, err := run.PlanJSON(1, u); err != nil || string(got) != `{"unit":"`+u.String()+`"}` {
			t.Errorf("PlanJSON(1, %s) = %s, %v, want its own", u, got, err)
		}
	}
}

// planned starts an apply of api and database on s that waits for the
// click, a plan file saved for each.
func planned(t *testing.T, s *record.Store) (*record.Run, *record.Lease) {
	t.Helper()
	run, lease, err := s.Start(t.Context(), apply(api, database), record.Facts{}, nil)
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
		end  func(run *record.Run, clk *clock) (record.RunState, error)
	}{
		{"rejected", func(run *record.Run, _ *clock) (record.RunState, error) {
			return run.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal)
		}},
		{"cancelled", func(run *record.Run, _ *clock) (record.RunState, error) {
			return run.Cancel(t.Context(), seam.ByYou, seam.ViaTerminal)
		}},
		{"expired", func(run *record.Run, clk *clock) (record.RunState, error) {
			clk.advance(2 * time.Hour)
			return run.State(t.Context())
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clk := newClock()
			run, _ := planned(t, openStore(t, clk))

			if st, err := tt.end(run, clk); err != nil || st.State != seam.State(tt.name) {
				t.Fatalf("the run once %s = %s, %v", tt.name, st.State, err)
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
	appendAll(t, run, seam.ApplyStarted{Round: 1}, seam.UnitApplied{Unit: api, Round: 1})

	e, _, err := run.Append(t.Context(), seam.RoundFinished{Round: 1, Applied: []unit.Path{api}})

	got := recordedAs(t, err)
	if e.Event == nil || !reflect.DeepEqual(got.Entry, e) || got.Run.Code != run.Code() || got.Run.State != seam.StateApplying {
		t.Errorf("Append() whose plan file can't go = %+v, recorded %+v as %s, want its entry, the run applying", e, got.Entry, got.Run.State)
	}
	if got := count(t, run, seam.TypeRoundFinished); got != 1 {
		t.Errorf("the record holds %d RoundFinished, want it recorded", got)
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
