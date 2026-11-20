package runs_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// appliedAt is an apply of vpc and database, approved and closed done, its
// events recorded at at: vpc applies, database plans no change.
func appliedAt(t *testing.T, s *record.Store, clk *clock, at time.Time) *record.Run {
	t.Helper()
	clk.set(at)
	sum := planned(seam.NeedClick)
	sum.PlannedAt, sum.ExpiresAt = at, at.Add(time.Hour)
	run := startRun(t, s, started(config.VerbApply), sum, seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: sum.ExpiresAt})
	if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	appendAll(t, run, seam.ApplyStarted{Round: 1}, seam.UnitApplied{Unit: vpc, Round: 1}, finished(seam.StateDone))
	return run
}

// driftAt is a plan of vpc and database, closed, recorded at at, whose
// summary finds drift on vpc's resources at addresses.
func driftAt(t *testing.T, s *record.Store, clk *clock, at time.Time, addresses ...string) *record.Run {
	t.Helper()
	clk.set(at)
	sum := planned(seam.NeedNone)
	for _, a := range addresses {
		sum.Flags = append(sum.Flags, seam.Flag{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDrift, Address: a, Unit: vpc})
	}
	return startRun(t, s, started(config.VerbPlan), sum, finished(seam.StateDone))
}

func histories(t *testing.T, s *record.Store, units ...unit.Path) map[unit.Path]runs.History {
	t.Helper()
	got, err := runs.Histories(t.Context(), s, units)
	if err != nil {
		t.Fatalf("Histories() error = %v", err)
	}
	return got
}

// 3.4.14: a unit's last apply is the newest kept run's that applied it:
// when, by which run, and how that run ended. A unit no kept run applied
// has none.
func TestAUnitsLastApplyIsTheNewest(t *testing.T) {
	clk := &clock{now: epoch}
	s := openStore(t, clk)
	appliedAt(t, s, clk, epoch)
	newest := appliedAt(t, s, clk, epoch.Add(time.Hour))

	got := histories(t, s, vpc, database)

	want := runs.Apply{At: epoch.Add(time.Hour), Run: newest.Code(), Verb: config.VerbApply, State: seam.StateDone}
	if a := got[vpc].LastApply; a == nil || *a != want {
		t.Errorf("vpc's last apply = %+v, want %+v", a, want)
	}
	if a := got[database].LastApply; a != nil {
		t.Errorf("database's last apply = %+v, want none: it planned no change", a)
	}
}

// 7.3.7, 3.4.14: a unit's drift is what its newest plan found changed
// outside its management, gone once an apply of it since puts it back, or
// a newer plan finds none.
func TestAUnitsDriftIsItsNewestPlans(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(*testing.T, *record.Store, *clock) seam.Code
		want    []string
	}{
		{name: "found by its newest plan", arrange: func(t *testing.T, s *record.Store, clk *clock) seam.Code {
			appliedAt(t, s, clk, epoch)
			return driftAt(t, s, clk, epoch.Add(time.Hour), "aws_security_group.db").Code()
		}, want: []string{"aws_security_group.db"}},
		{name: "put back by an apply since", arrange: func(t *testing.T, s *record.Store, clk *clock) seam.Code {
			driftAt(t, s, clk, epoch, "aws_security_group.db")
			appliedAt(t, s, clk, epoch.Add(time.Hour))
			return ""
		}},
		{name: "found no more by a newer plan", arrange: func(t *testing.T, s *record.Store, clk *clock) seam.Code {
			driftAt(t, s, clk, epoch, "aws_security_group.db")
			driftAt(t, s, clk, epoch.Add(time.Hour))
			return ""
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clk := &clock{now: epoch}
			s := openStore(t, clk)
			found := tt.arrange(t, s, clk)

			got := histories(t, s, vpc)[vpc].Drift

			if fmt.Sprint(driftOf(got)) != fmt.Sprint(tt.want) || got != nil && got.Run != found {
				t.Errorf("vpc's drift = %+v, want %v found by %q", got, tt.want, found)
			}
		})
	}
}

func driftOf(d *runs.Drift) []string {
	if d == nil {
		return nil
	}
	return d.Resources
}

// 3.4.14: the runs that hold a unit are those under way over it, each with
// where it stands and the unit's changes in its plan; a run that has ended
// holds nothing.
func TestTheRunsThatHoldAUnitAreThoseUnderWay(t *testing.T) {
	clk := &clock{now: epoch}
	s := openStore(t, clk)
	appliedAt(t, s, clk, epoch)
	w := waiting(t, s, config.VerbApply, seam.NeedClick)

	got := histories(t, s, vpc, database)

	vpcRuns, databaseRuns := got[vpc].Holding, got[database].Holding
	if len(vpcRuns) != 1 || vpcRuns[0].Run != w.Code() || vpcRuns[0].State != seam.StateWaiting || vpcRuns[0].Totals == nil || vpcRuns[0].Totals.Change != 1 {
		t.Errorf("the runs holding vpc = %+v, want %s alone, waiting, changing one resource", vpcRuns, w.Code())
	}
	if !slices.EqualFunc(databaseRuns, []runs.Holding{{Run: w.Code(), Verb: config.VerbApply, State: seam.StateWaiting}}, func(a, b runs.Holding) bool {
		return a.Run == b.Run && a.Verb == b.Verb && a.State == b.State && a.Totals == nil
	}) {
		t.Errorf("the runs holding database = %+v, want %s, waiting, changing nothing", databaseRuns, w.Code())
	}
}
