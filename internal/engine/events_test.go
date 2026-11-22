package engine_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
)

// 4.1.6, 10.2.4: each unit's run is told as it goes: its start, the tools'
// own lines, and the round's progress, and the raw log keeps every line.
func TestTheRunTellsEachUnitsLinesAndProgressAndKeepsItsLog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(cache)})
		lines := []string{"aws_db_instance.main: Refreshing state... [id=acme-prod]", "Plan: 0 to add, 1 to change, 0 to destroy.", "Saved the plan to:"}
		w.tg.QueuePlan(terragrunttest.Run{
			Events: []terragrunt.Event{
				tofuSaid(database, "plan", lines[0]), tofuSaid(database, "plan", lines[1]), tofuSaid(database, "plan", lines[2]),
				tofuSaid(cache, "plan", "No changes. Your infrastructure matches the configuration."),
			},
			Plans:   plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")}), cache: unchangedPlan(t)},
			Results: succeeded(database, cache),
		})
		done := w.start()
		settle(time.Second)

		var said []string
		for _, o := range events[seam.UnitOutput](w) {
			if o.Unit == database {
				said = append(said, o.Line)
			}
		}
		if !slices.Equal(said, lines) {
			t.Errorf("api/database's lines = %q, want %q", said, lines)
		}
		if started := events[seam.UnitStarted](w); len(started) != 2 || started[0].Phase != seam.PhasePlan {
			t.Errorf("the units started = %+v, want both, planning", started)
		}
		progress := events[seam.Progress](w)
		if len(progress) < 2 {
			t.Fatalf("the run told progress %d times, want as it went and at its end", len(progress))
		}
		if going := progress[len(progress)-2]; going.Done != 1 || going.Total != 2 || going.Running != 1 || going.NoChanges != 1 {
			t.Errorf("the last progress as it went = %+v, want 1 of 2 done with no changes, api/database running until its plan's read", going)
		}
		if ended := progress[len(progress)-1]; ended != (seam.Progress{Phase: seam.PhasePlan, Round: 1, Done: 2, Total: 2, NoChanges: 1}) {
			t.Errorf("the progress the round ends with = %+v, want 2 of 2 done, 1 with no changes", ended)
		}
		log := readLog(t, w)
		for _, line := range lines {
			if !strings.Contains(log, line) {
				t.Errorf("the raw log lacks %q:\n%s", line, log)
			}
		}
		cancelRun(t, w)
		w.finish(done)
	})
}

// Decision 50: a unit Terragrunt leaves out is told once, in Terragrunt's
// words, and listed in the summary; it never applies.
func TestAUnitLeftOutIsToldOnceAndNeverApplies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database), tgUnit(vpc)})
		w.tg.Exclude("all", vpc)
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: planJSON(t, []resourceChange{modify("aws_db_instance.main")})}, Results: succeeded(database)})
		w.tg.QueueApply(terragrunttest.Run{Results: succeeded(database)})
		done := w.start()
		settle(time.Second)
		summary := w.state().Summary
		w.approve()
		w.finish(done)

		want := []seam.UnitExcluded{{Unit: vpc, Reason: string(terragrunt.ReasonExcludeBlock)}}
		if got := events[seam.UnitExcluded](w); !reflect.DeepEqual(got, want) {
			t.Errorf("the units left out = %+v, want %+v", got, want)
		}
		if !reflect.DeepEqual(summary.Excluded, want) {
			t.Errorf("the summary's left out = %+v, want %+v", summary.Excluded, want)
		}
		if applied := w.tg.Applied(); len(applied) != 1 || slices.Contains(unitsOf(applied[0].Units), vpc) {
			t.Errorf("applied %+v, want platform/vpc left out", applied)
		}
	})
}

// 7.5.2, decision 54: no secret a plan holds reaches the run's record: its
// events and its masked copy hide it, and the plan's own JSON goes once read.
func TestNoSecretOfAPlanReachesTheRecord(t *testing.T) {
	const secret = "SECRET-hunter2-a1"
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
		w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: sensitivePlan(secret)}, Results: succeeded(database)})
		done := w.start()
		settle(time.Second)

		masked, err := w.run.PlanJSON(1, database)
		if err != nil || len(masked) == 0 {
			t.Fatalf("PlanJSON() = %d bytes, %v, want the masked copy", len(masked), err)
		}
		dir := w.tg.Planned()[0].Dir
		if _, err := os.Stat(terragrunt.SavedPlanOf(terragrunt.PlanDir(dir), database).JSON); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the plan's own JSON once read: %v, want it gone", err)
		}
		assertNowhere(t, w.run.Dir(), secret)
		cancelRun(t, w)
		w.finish(done)
	})
}

// 4.6.6: while Terragrunt runs, the run records its process group, and
// clears it once Terragrunt exits.
func TestTheRunRecordsTheToolsGroupWhileTheyRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
		hold := make(chan struct{})
		self := os.Getpid()
		w.tg.QueuePlan(terragrunttest.Run{
			Started: runner.Started{Pid: self, Group: self},
			Hold:    hold,
			Plans:   plans{database: unchangedPlan(t)},
			Results: succeeded(database),
		})
		done := w.start()
		settle(time.Second)
		// tools is the record's file of the group, which its crash closer reads.
		tools := filepath.Join(w.run.Dir(), "tools")
		if _, err := os.Stat(tools); err != nil {
			t.Fatalf("the tools' group while they run: %v, want it recorded", err)
		}

		close(hold)
		w.finish(done)

		if _, err := os.Stat(tools); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the tools' group once they exit: %v, want it cleared", err)
		}
	})
}

// 4.8.9, decision 52: the interrupt a cancel has the run send its
// Terragrunt is on the record of its tools before it's sent, so nothing
// sends a second should the run's process die; Terragrunt that runs to its
// end is sent none.
func TestTheInterruptTheRunSendsItsToolsIsRecorded(t *testing.T) {
	for _, cancelled := range []bool{true, false} {
		t.Run(fmt.Sprintf("cancelled %v", cancelled), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
				hold := make(chan struct{})
				self := os.Getpid()
				w.tg.QueuePlan(terragrunttest.Run{
					Started: runner.Started{Pid: self, Group: self},
					Hold:    hold,
					Plans:   plans{database: unchangedPlan(t)},
					Results: succeeded(database),
				})
				var recorded bool
				w.engine.Terragrunt = toolsRead{Fake: w.tg, run: w.run, interrupted: &recorded}
				done := w.start()
				settle(time.Second)

				if cancelled {
					cancelRun(t, w)
				} else {
					close(hold)
				}
				w.finish(done)

				if recorded != cancelled {
					t.Errorf("the tools' interrupt on record as Terragrunt exits: %v, want %v", recorded, cancelled)
				}
			})
		})
	}
}

// 4.8.9, decision 52: a record of an earlier Terragrunt's interrupt, left
// where it couldn't be cleared as that one exited, is cleared before the
// next starts, which a cancel once the run's process has gone could then
// never interrupt; where it still can't be cleared, Terragrunt never
// starts.
func TestAnEarlierInterruptsRecordIsClearedBeforeTerragruntStarts(t *testing.T) {
	tests := []struct {
		name string
		// left leaves the earlier record at path.
		left   func(t *testing.T, path string)
		starts bool
	}{
		{"cleared", func(t *testing.T, path string) {
			t.Helper()
			if err := os.WriteFile(path, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"not to be cleared", func(t *testing.T, path string) {
			t.Helper()
			if err := os.MkdirAll(filepath.Join(path, "held"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
				tt.left(t, filepath.Join(w.run.Dir(), "interrupted"))
				w.tg.QueuePlan(terragrunttest.Run{Plans: plans{database: unchangedPlan(t)}, Results: succeeded(database)})
				var recorded bool
				w.engine.Terragrunt = toolsRead{Fake: w.tg, run: w.run, interrupted: &recorded}

				err := <-w.start()

				if started := len(w.tg.Calls()) > 0; started != tt.starts || recorded || (err == nil) != tt.starts {
					t.Errorf("Run() = %v, Terragrunt started %v, the earlier interrupt on record as it ran %v; want started %v, never on record",
						err, started, recorded, tt.starts)
				}
			})
		})
	}
}

// toolsRead is Terragrunt whose plan, once it returns, reads whether the
// record holds the interrupt of the run's tools, before the run's process
// clears it.
type toolsRead struct {
	*terragrunttest.Fake
	run         *record.Run
	interrupted *bool
}

func (r toolsRead) Plan(ctx context.Context, in terragrunt.PlanInput) (terragrunt.Outcome, error) {
	o, err := r.Fake.Plan(ctx, in)
	// interrupted is the record's file of the interrupt, which a cancel of
	// the run once its process has gone reads.
	_, statErr := os.Stat(filepath.Join(r.run.Dir(), "interrupted"))
	*r.interrupted = statErr == nil
	return o, err
}

// 4.8.3: a run cancelled before its process lives it closes cancelled,
// running nothing.
func TestARunCancelledBeforeItsLifeClosesCancelled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, []terragrunt.Unit{tgUnit(database)})
		cancelRun(t, w)

		close := w.finish(w.start())

		if close.End != seam.StateCancelled || len(w.tg.Calls()) != 0 {
			t.Errorf("the close = %s after calls %v, want cancelled, running nothing", close.End, w.tg.Calls())
		}
	})
}

// sensitivePlan is a plan of a database whose password, secret, OpenTofu
// marks sensitive.
func sensitivePlan(secret string) []byte {
	return []byte(`{"format_version": "1.2", "resource_changes": [{"address": "aws_db_instance.main", "mode": "managed",
		"type": "aws_db_instance", "name": "main", "change": {"actions": ["update"],
		"before": {"identifier": "acme", "password": "old-` + secret + `"}, "after": {"identifier": "acme", "password": "` + secret + `"},
		"after_unknown": {}, "before_sensitive": {"password": true}, "after_sensitive": {"password": true}}}]}`)
}

// assertNowhere fails where any file under dir holds s.
func assertNowhere(t *testing.T, dir, s string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if bytes.Contains(b, []byte(s)) {
			t.Errorf("%s holds the secret", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func readLog(t *testing.T, w *world) string {
	t.Helper()
	f, err := w.run.ReadLog()
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(f)
	if err := errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	return string(b)
}
