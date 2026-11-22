package cli_test

import (
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
)

// planned is a plan of vpc, unchanged, and database, changed: its units
// started and planned, then its close.
func planned(end seam.RunFinished) []seam.Event {
	return []seam.Event{
		seam.UnitStarted{Unit: vpc, Phase: seam.PhasePlan, Round: 1},
		seam.UnitStarted{Unit: database, Phase: seam.PhasePlan, Round: 1},
		seam.UnitPlanned{Unit: vpc, Round: 1, Duration: 3 * time.Second},
		seam.UnitPlanned{Unit: database, Round: 1, Duration: 4 * time.Second, Changes: []seam.Change{
			{Kind: seam.ChangeKindChange, Address: "aws_db_instance.main", Attributes: []seam.Attribute{{Name: "instance_class"}}},
		}},
		end,
	}
}

// 3.3.1, 8.4.3: with stdout no terminal, a run started without --json
// prints its lines once each as they settle, drawn at 120 columns with no
// escape anywhere, through its close, and exits as the run ended (3.5.7).
func TestAStartWithoutATerminalPrintsItsRunPlain(t *testing.T) {
	tests := []struct {
		name   string
		end    seam.RunFinished
		status int
		golden string
	}{
		{"planned", seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: 9 * time.Second}, 0, "plain-planned.txt"},
		{"failed", seam.RunFinished{End: seam.StateFailed, Round: 1, Rounds: 1, Duration: 9 * time.Second,
			StoppedWhile: seam.StatePlanning}, 1, "plain-failed.txt"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.launcher.then = planned(tt.end)

			code, stdout, stderr := w.terrace("plan", "acme-prod/production")

			if code != tt.status || stderr != "" {
				t.Errorf("terrace plan = %d, stderr %q; want %d and none", code, stderr, tt.status)
			}
			if strings.ContainsRune(stdout, '\x1b') {
				t.Errorf("terrace plan printed an escape, where its output is no terminal:\n%q", stdout)
			}
			golden(t, tt.golden, stdout)
		})
	}
}

// 3.3.2, 3.S2: with no terminal, a run that comes to its question prints
// what it waits for and how to follow it, and the command ends with the
// run still waiting, exiting 4.
func TestAStartWithoutATerminalEndsAtTheQuestion(t *testing.T) {
	events, err := newWorld(t).waiting(seam.NeedClickAndSignin).Entries()
	if err != nil {
		t.Fatal(err)
	}
	w := newWorld(t)
	for _, e := range events[1:] {
		w.launcher.then = append(w.launcher.then, e.Event)
	}

	code, stdout, _ := w.terrace("apply", "acme-prod/production")

	if code != 4 {
		t.Errorf("terrace apply = %d, want 4, as the run waits for a person", code)
	}
	if strings.ContainsRune(stdout, '\x1b') {
		t.Errorf("terrace apply printed an escape, where its output is no terminal:\n%q", stdout)
	}
	golden(t, "plain-waiting.txt", stdout)
}

// 3.1.8: watch with a code shows that run as its starter's view does, from
// its first event to its close.
func TestWatchShowsTheRunItsCodeNames(t *testing.T) {
	w := newWorld(t)
	run := w.start(started(config.VerbPlan), planned(seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: 9 * time.Second})...)

	code, watched, _ := w.terrace("watch", string(run.Code()))
	_, plan, _ := newWorldPlanning(t).terrace("plan", "acme-prod/production")

	if code != 0 || watched != plan {
		t.Errorf("terrace watch = %d,\n%s\nwant 0 and what its starter printed:\n%s", code, watched, plan)
	}
}

// newWorldPlanning is a world whose start records the plan watch's test
// watches.
func newWorldPlanning(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.launcher.then = planned(seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: 9 * time.Second})
	return w
}
