package engine_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
	"github.com/leeovery/terrace/internal/unit"
)

// errExit is Terragrunt exiting 1, as it does where a unit failed.
var errExit = &runner.ExitError{Code: 1, Err: errors.New("exit status 1")}

// 4.S20, 4.3.3: an apply in a tier that allows it runs Terragrunt's apply
// with no plan phase and no question; each unit's counts are OpenTofu's
// own, and a unit with no changes settles as an apply of nothing, which
// the close folds into the unchanged.
func TestAnApplyInATierThatAllowsItRunsWithNoPlanOrQuestion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache)}, allowed)
		w.tg.QueueApply(terragrunttest.Run{
			Events: []terragrunt.Event{
				tofuSaid(database, "apply", "Plan: 1 to add, 1 to change, 0 to destroy."),
				tofuSaid(database, "apply", "aws_db_parameter_group.main: Creation complete after 1s [id=acme-prod]"),
				tofuSaid(database, "apply", "aws_db_instance.main: Modifications complete after 40s [id=acme-prod]"),
				tofuSaid(database, "apply", "Apply complete! Resources: 1 added, 1 changed, 0 destroyed."),
				tofuSaid(cache, "apply", "Apply complete! Resources: 0 added, 0 changed, 0 destroyed."),
			},
			Results: succeeded(database, cache),
		})

		close := w.finish(w.start())

		applied := w.tg.Applied()
		if len(w.tg.Planned()) != 0 || len(applied) != 1 || applied[0].Plans != "" || applied[0].Verb != config.VerbApply {
			t.Fatalf("planned %d times, applied %+v, want one apply with no plan phase", len(w.tg.Planned()), applied)
		}
		want := []seam.Type{seam.TypeRunStarted, seam.TypeApplyStarted, seam.TypeUnitApplied, seam.TypeUnitApplied, seam.TypeRoundFinished, seam.TypeRunFinished}
		if got := w.types(); !slices.Equal(got, want) {
			t.Errorf("the run's steps = %v, want %v", got, want)
		}
		if close.Totals != (seam.Totals{Add: 1, Change: 1}) || !slices.Equal(close.Unchanged, []unit.Path{cache}) || len(close.Results) != 1 {
			t.Errorf("the close's totals = %+v, unchanged %v, results %+v, want 1 added, 1 changed, api/cache unchanged and no result of its own",
				close.Totals, close.Unchanged, close.Results)
		}
		changes := []seam.Change{{Kind: seam.ChangeKindAdd, Address: "aws_db_parameter_group.main"}, {Kind: seam.ChangeKindChange, Address: "aws_db_instance.main"}}
		got := events[seam.UnitApplied](w)
		if len(got) != 2 || !reflect.DeepEqual(got[0].Changes, changes) || got[1].Unit != cache || len(got[1].Changes) != 0 {
			t.Errorf("the units applied = %+v, want api/database's two changes, then api/cache's none", got)
		}
		if close.End != seam.StateDone {
			t.Errorf("the close = %s, want done", close.End)
		}
	})
}

// A unit of a run with no plan phase that fails says what applied of what
// OpenTofu planned, as its own lines say: where no plan's line says, what
// applied is all that's known to have been planned.
func TestAFailedUnitOfARunWithNoPlanSaysWhatItsLinesSay(t *testing.T) {
	tests := []struct {
		name                 string
		lines                []string
		wantApplied, wantFor int
	}{
		{"its plan's line", []string{"Plan: 2 to add, 1 to change, 0 to destroy.", "aws_db_parameter_group.main: Creation complete after 1s [id=acme-prod]"}, 1, 3},
		{"no plan's line", []string{"aws_db_parameter_group.main: Creation complete after 1s [id=acme-prod]"}, 1, 1},
		{"no line", nil, 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, allowed)
				w.tg.QueueApply(terragrunttest.Run{
					Events:  append(said(database, tt.lines), tofuErr(database, "apply", "Error: creating RDS DB Instance")),
					Results: []terragrunt.Result{{Unit: database, Status: terragrunt.StatusFailed}},
					Err:     errExit,
				})

				close := w.finish(w.start())

				if r := resultFor(t, close, database); r.Outcome != seam.OutcomeFailed || r.Applied != tt.wantApplied || r.Planned != tt.wantFor {
					t.Errorf("api/database's result = %+v, want failed, %d of %d applied", r, tt.wantApplied, tt.wantFor)
				}
				if close.End != seam.StateFailed {
					t.Errorf("the close = %s, want failed", close.End)
				}
			})
		})
	}
}

// 4.3.3: an applied unit of a run with no plan phase counts what OpenTofu's
// lines say: its apply's counts, else the resources it finished; with no
// line to say, it applied, counting nothing, as nothing says it had no
// changes.
func TestAnAppliedUnitOfARunWithNoPlanCountsWhatItsLinesSay(t *testing.T) {
	created := "aws_db_parameter_group.main: Creation complete after 1s [id=acme-prod]"
	tests := []struct {
		name          string
		lines         []string
		wantTotals    seam.Totals
		wantUnchanged bool
	}{
		{"its apply's counts", []string{created, "Apply complete! Resources: 1 added, 0 changed, 0 destroyed."}, seam.Totals{Add: 1}, false},
		{"the resources it finished", []string{created}, seam.Totals{Add: 1}, false},
		{"no line", nil, seam.Totals{}, false},
		{"counts of nothing", []string{"Apply complete! Resources: 0 added, 0 changed, 0 destroyed."}, seam.Totals{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, allowed)
				w.tg.QueueApply(terragrunttest.Run{Events: said(database, tt.lines), Results: succeeded(database)})

				close := w.finish(w.start())

				unchanged := slices.Contains(close.Unchanged, database)
				if close.Totals != tt.wantTotals || unchanged != tt.wantUnchanged {
					t.Errorf("the close's totals = %+v, api/database unchanged %t, want %+v, %t", close.Totals, unchanged, tt.wantTotals, tt.wantUnchanged)
				}
				applied := slices.ContainsFunc(close.Results, func(r seam.Result) bool { return r.Unit == database && r.Outcome == seam.OutcomeApplied })
				if applied == tt.wantUnchanged {
					t.Errorf("api/database applied: %t, want %t", applied, !tt.wantUnchanged)
				}
			})
		})
	}
}

// A unit whose error Terragrunt's errors block ignored doesn't fail its
// round: it reads unknown, as nothing says what it applied.
func TestAUnitWhoseErrorIsIgnoredDoesntFailTheRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, allowed)
		w.tg.QueueApply(terragrunttest.Run{Results: []terragrunt.Result{{Unit: database, Status: terragrunt.StatusErrorIgnored, Reason: terragrunt.ReasonErrorIgnored}}})

		close := w.finish(w.start())

		if r := resultFor(t, close, database); r.Outcome != seam.OutcomeUnknown || close.End != seam.StateDone {
			t.Errorf("the close = %s with api/database %+v, want done with it unknown", close.End, r)
		}
	})
}

// A Terragrunt run that fails beyond what its units report fails the run,
// and is Run's error, though every unit reads applied.
func TestATerragruntFailureBeyondItsUnitsFailsTheRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)}, allowed)
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database), Err: errExit})

		err := <-w.start()

		if _, ok := errors.AsType[*terragrunt.Error](err); !ok {
			t.Errorf("Run() error = %v, want Terragrunt's", err)
		}
		if st := w.state(); st.State != seam.StateFailed {
			t.Errorf("the run is %s, want failed", st.State)
		}
	})
}

// said are lines of OpenTofu's apply output for u.
func said(u unit.Path, lines []string) []terragrunt.Event {
	out := make([]terragrunt.Event, len(lines))
	for i, line := range lines {
		out[i] = tofuSaid(u, "apply", line)
	}
	return out
}
