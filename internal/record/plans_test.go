package record_test

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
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

func TestEachUnitHasAPlanFileOfItsOwn(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api, database))

	if a, b := planFile(t, run, 1, api), planFile(t, run, 1, database); a == b || filepath.Dir(a) != filepath.Dir(b) {
		t.Errorf("PlanFile() of %s and %s = %s and %s, want two files in round 1's folder", api, database, a, b)
	}
}

// 4.5.10: a unit's plan file goes as soon as a later round's replaces it.
func TestALaterRoundsPlanReplacesTheUnitsEarlierOne(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api, etl))
	first, other := planFile(t, run, 1, etl), planFile(t, run, 1, api)
	appendAll(t, run, seam.UnitPlanned{Unit: etl, Round: 1}, seam.UnitPlanned{Unit: api, Round: 1})
	second := planFile(t, run, 2, etl)

	appendAll(t, run, seam.UnitPlanned{Unit: etl, Round: 2})

	if exists(t, first) || !exists(t, second) || !exists(t, other) {
		t.Errorf("after round 2's plan of %s: round 1's there %v, round 2's %v, %s's %v; want only round 1's of %s gone",
			etl, exists(t, first), exists(t, second), api, exists(t, other), etl)
	}
}

// 4.5.9: plan files go once applied.
func TestAUnitsPlanFileGoesOnceItApplies(t *testing.T) {
	run := startRun(t, openStore(t, newClock()), apply(api, database))
	applied, waiting := planFile(t, run, 1, api), planFile(t, run, 1, database)

	appendAll(t, run, seam.UnitApplied{Unit: api, Round: 1})

	if exists(t, applied) || !exists(t, waiting) {
		t.Errorf("after %s applied: its plan file there %v, %s's %v; want only %s's gone",
			api, exists(t, applied), database, exists(t, waiting), api)
	}
}

// 4.5.9, 4.5.10, 4.6.6: a run that ends, however it ends, keeps no plan file.
func TestARunsPlanFilesGoWhenItEnds(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(t *testing.T, run *record.Run, lease *record.Lease)
	}{
		{name: "done", arrange: func(t *testing.T, run *record.Run, _ *record.Lease) { appendAll(t, run, finished(seam.StateDone)) }},
		{name: "failed", arrange: func(t *testing.T, run *record.Run, _ *record.Lease) { appendAll(t, run, finished(seam.StateFailed)) }},
		{name: "rejected", arrange: func(t *testing.T, run *record.Run, _ *record.Lease) {
			if _, err := run.Reject(seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "cancelled", arrange: func(t *testing.T, run *record.Run, _ *record.Lease) {
			if _, err := run.Cancel(seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "expired", arrange: func(t *testing.T, run *record.Run, _ *record.Lease) {
			if _, err := run.Expire(); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "its process gone", arrange: func(t *testing.T, run *record.Run, lease *record.Lease) {
			if err := lease.Close(); err != nil {
				t.Fatal(err)
			}
			stateOf(t, run)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run, lease, err := openStore(t, newClock()).Start(apply(api, database), record.Facts{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = lease.Close() }()
			planFile(t, run, 1, api)
			planFile(t, run, 1, database)
			appendAll(t, run, seam.UnitPlanned{Unit: api, Round: 1}, summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))

			tt.arrange(t, run, lease)

			if plansLeft(t, run) {
				t.Errorf("a run %s kept its plan files, want them deleted", tt.name)
			}
		})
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
