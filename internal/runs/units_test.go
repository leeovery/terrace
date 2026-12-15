package runs_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
// events recorded at at: vpc applies, database plans no change, which its
// close says.
func appliedAt(t *testing.T, s *record.Store, clk *clock, at time.Time) *record.Run {
	t.Helper()
	clk.set(at)
	sum := planned(seam.NeedClick)
	sum.PlannedAt, sum.ExpiresAt = at, at.Add(time.Hour)
	run := startRun(t, s, started(config.VerbApply), sum, seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: sum.ExpiresAt})
	if _, err := run.Approve(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}
	closed := finished(seam.StateDone)
	closed.Results = []seam.Result{{Unit: vpc, Outcome: seam.OutcomeApplied}}
	closed.Unchanged = []unit.Path{database}
	appendAll(t, run, seam.ApplyStarted{Round: 1}, seam.UnitApplied{Unit: vpc, Round: 1}, closed)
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

// 3.4.14, 4.3.3: a unit's last apply is the newest kept run's that applied
// it, or found it unchanged as it applied: when, by which run, and how that
// run ended. A unit no kept run applied has none.
func TestAUnitsLastApplyIsTheNewest(t *testing.T) {
	clk := &clock{now: epoch}
	s := openStore(t, clk)
	appliedAt(t, s, clk, epoch)
	newest := appliedAt(t, s, clk, epoch.Add(time.Hour))
	other := path("acme-prod/production/web/cdn")

	got := histories(t, s, vpc, database, other)

	for _, u := range []unit.Path{vpc, database} {
		if a := got[u].LastApply; a == nil || a.Run != newest.Code() || a.State != seam.StateDone || a.Verb != config.VerbApply {
			t.Errorf("%s's last apply = %+v, want %s's, done", u, a, newest.Code())
		}
	}
	if a := got[vpc].LastApply; a == nil || !a.At.Equal(epoch.Add(time.Hour)) {
		t.Errorf("vpc's last apply = %+v, want at %s", a, epoch.Add(time.Hour))
	}
	if a := got[other].LastApply; a != nil {
		t.Errorf("cdn's last apply = %+v, want none: no run applied it", a)
	}
}

// 4.3.3, 3.4.14: a unit a run found unchanged counts as applied only where
// the run began to apply: a plan's close, or a rejected apply's, names the
// units it found unchanged, and applied none.
func TestOnlyAnApplyAppliesTheUnitsItFoundUnchanged(t *testing.T) {
	tests := []struct {
		name    string
		arrange func(*testing.T, *record.Store) *record.Run
		applied bool
	}{
		{"a plan", func(t *testing.T, s *record.Store) *record.Run {
			t.Helper()
			return startRun(t, s, started(config.VerbPlan), planned(seam.NeedNone), unchangedClose(seam.StateDone))
		}, false},
		{"an apply rejected", func(t *testing.T, s *record.Store) *record.Run {
			t.Helper()
			run := waiting(t, s, config.VerbApply, seam.NeedClick)
			if _, err := run.Reject(t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
				t.Fatal(err)
			}
			appendAll(t, run, unchangedClose(seam.StateRejected))
			return run
		}, false},
		{"an apply that applied", func(t *testing.T, s *record.Store) *record.Run {
			t.Helper()
			run := applying(t, s)
			appendAll(t, run, unchangedClose(seam.StateDone))
			return run
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openStore(t, &clock{now: epoch})
			run := tt.arrange(t, s)

			got := histories(t, s, database)[database].LastApply

			if applied := got != nil && got.Run == run.Code(); applied != tt.applied || !tt.applied && got != nil {
				t.Errorf("database's last apply = %+v, want applied by %s: %t", got, run.Code(), tt.applied)
			}
		})
	}
}

// unchangedClose is a run's close, ending end, that names database
// unchanged.
func unchangedClose(end seam.State) seam.RunFinished {
	closed := finished(end)
	closed.Unchanged = []unit.Path{database}
	return closed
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

// excludedAt is a plan of vpc and database, closed, recorded at at, whose
// summary says Terragrunt left vpc out by its exclude block.
func excludedAt(t *testing.T, s *record.Store, clk *clock, at time.Time) *record.Run {
	t.Helper()
	clk.set(at)
	sum := planned(seam.NeedNone)
	sum.Units = nil
	sum.Excluded = []seam.UnitExcluded{{Unit: vpc, Reason: "exclude block"}}
	return startRun(t, s, started(config.VerbPlan), sum, finished(seam.StateDone))
}

// planAt is a run recorded at at, as driftAt or excludedAt records it.
type planAt func(t *testing.T, s *record.Store, clk *clock, at time.Time) *record.Run

// takenAt is a plan of vpc and database, closed, recorded at at, that
// planned them both.
func takenAt(t *testing.T, s *record.Store, clk *clock, at time.Time) *record.Run {
	t.Helper()
	clk.set(at)
	return startRun(t, s, started(config.VerbPlan),
		seam.UnitPlanned{Unit: vpc, Round: 1}, seam.UnitPlanned{Unit: database, Round: 1}, planned(seam.NeedNone), finished(seam.StateDone))
}

// excludedEventAt is a plan of vpc and database, recorded at at, still
// planning, whose event says Terragrunt left vpc out by its exclude block.
func excludedEventAt(t *testing.T, s *record.Store, clk *clock, at time.Time) *record.Run {
	t.Helper()
	clk.set(at)
	return startRun(t, s, started(config.VerbPlan), seam.UnitExcluded{Unit: vpc, Reason: "exclude block"})
}

// failedPlanAt is a plan of vpc and database, recorded at at, whose report
// gave vpc failed.
func failedPlanAt(t *testing.T, s *record.Store, clk *clock, at time.Time) *record.Run {
	t.Helper()
	clk.set(at)
	sum := planned(seam.NeedNone)
	sum.Units, sum.ExpiresAt = nil, time.Time{}
	sum.Flags = []seam.Flag{{Level: seam.FlagLevelError, Kind: seam.FlagKindError, Unit: vpc, Diagnostic: []string{"Error: boom"}}}
	return startRun(t, s, started(config.VerbPlan),
		seam.UnitFailed{Unit: vpc, Phase: seam.PhasePlan, Round: 1, Diagnostic: []string{"Error: boom"}},
		sum, finished(seam.StateFailed))
}

// notReachedAt is an apply of vpc and database, recorded at at, that
// failed before Terragrunt reported on either: its close gives each not
// reached.
func notReachedAt(t *testing.T, s *record.Store, clk *clock, at time.Time) *record.Run {
	t.Helper()
	clk.set(at)
	closed := finished(seam.StateFailed)
	closed.Results = []seam.Result{
		{Unit: vpc, Outcome: seam.OutcomeNotReached, Round: 1, Unreached: seam.StateFailed},
		{Unit: database, Outcome: seam.OutcomeNotReached, Round: 1, Unreached: seam.StateFailed},
	}
	return startRun(t, s, started(config.VerbApply), closed)
}

// 3.4.14: whether a unit is excluded is what Terragrunt's report said in
// the newest kept run whose report spoke of it, planning, applying,
// failing, skipping, finding unchanged or leaving it out, with its reason
// and that run: a run still planning, or one that failed before its
// report, its close giving the unit not reached, says nothing of it. Where no kept run's report spoke of it, there's nothing
// to say.
func TestAUnitIsExcludedAsTheNewestRunOverItSaid(t *testing.T) {
	tests := []struct {
		name         string
		older, newer planAt
		// by is the run whose report left vpc out: older, newer, or none.
		by string
	}{
		{"left out by the newest run", takenAt, excludedAt, "newer"},
		{"taken by the newest run since one left it out", excludedAt, takenAt, ""},
		{"beneath a run still planning", excludedAt, stillPlanningAt, "older"},
		{"beneath a run that failed before its report", excludedAt, failedAt, "older"},
		{"beneath a run whose close gives it not reached", excludedAt, notReachedAt, "older"},
		{"taken by the newest run, which failed it", excludedAt, failedPlanAt, ""},
		{"left out by the newest run's own event", takenAt, excludedEventAt, "newer"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clk := &clock{now: epoch}
			s := openStore(t, clk)
			older := tt.older(t, s, clk, epoch)
			newer := tt.newer(t, s, clk, epoch.Add(time.Hour))

			got := histories(t, s, vpc)[vpc].Excluded

			var want *runs.Excluded
			switch tt.by {
			case "older":
				want = &runs.Excluded{Reason: "exclude block", Run: older.Code()}
			case "newer":
				want = &runs.Excluded{Reason: "exclude block", Run: newer.Code()}
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("vpc's exclusion = %+v, want %+v", got, want)
			}
		})
	}

	t.Run("no run over it", func(t *testing.T) {
		if got := histories(t, openStore(t, &clock{now: epoch}), vpc)[vpc].Excluded; got != nil {
			t.Errorf("vpc's exclusion with no run = %+v, want none", got)
		}
	})
}

// stillPlanningAt is a plan of vpc and database, started at at, that hasn't
// planned yet.
func stillPlanningAt(t *testing.T, s *record.Store, clk *clock, at time.Time) *record.Run {
	t.Helper()
	clk.set(at)
	return startRun(t, s, started(config.VerbPlan))
}

// failedAt is a plan of vpc and database, started at at, that failed before
// Terragrunt reported on any unit.
func failedAt(t *testing.T, s *record.Store, clk *clock, at time.Time) *record.Run {
	t.Helper()
	clk.set(at)
	return startRun(t, s, started(config.VerbPlan), finished(seam.StateFailed))
}

// 4.2.3, 4.2.5: the runs that hold a unit are those the record says hold
// it, each with where it stands and the unit's changes in its plan: an
// apply from its start, never a plan or its open offer, nor a run that has
// ended.
func TestTheRunsThatHoldAUnitAreThoseTheRecordSays(t *testing.T) {
	clk := &clock{now: epoch}
	s := openStore(t, clk)
	appliedAt(t, s, clk, epoch)
	startRun(t, s, started(config.VerbPlan))
	waiting(t, s, config.VerbPlan, seam.NeedClick)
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

// 5.1.6: a run that holds a unit says its question can't be approved where
// the delete sign-in its tier names wasn't set up.
func TestARunThatHoldsAUnitSaysWhereItCantBeApproved(t *testing.T) {
	s := openStore(t, &clock{now: epoch})
	ask := asks(seam.NeedClickAndSignin)
	ask.SignInMissing = true
	startRun(t, s, started(config.VerbApply), planned(seam.NeedClickAndSignin), ask)

	got := histories(t, s, vpc)

	if hd := got[vpc].Holding; len(hd) != 1 || !hd[0].SignInMissing {
		t.Errorf("the runs holding vpc = %+v, want the one that can't be approved, saying so", hd)
	}
}

// 4.2.3: a run whose record can't be read whole, its lease held, still
// holds the units it's known to hold, and says nothing more of them.
func TestARunThatCantBeReadHoldsWhatItsKnownTo(t *testing.T) {
	clk := &clock{now: epoch}
	s := openStore(t, clk)
	w := waiting(t, s, config.VerbApply, seam.NeedClick)
	later := `{"type":"CancelRequested","time":"2026-11-17T14:01:00Z","payload":{"by":"someone","via":"terminal"}}` + "\n"
	f, err := os.OpenFile(filepath.Join(w.Dir(), "events.jsonl"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteString(later)
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}

	got := histories(t, s, vpc)[vpc]

	if len(got.Holding) != 1 || got.Holding[0].Run != w.Code() || got.Holding[0].Unreadable == nil || got.LastApply != nil {
		t.Errorf("vpc's history beside an unreadable run = %+v, want it held by %s alone, saying why it can't be read", got, w.Code())
	}
}
