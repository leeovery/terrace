package cli_test

import (
	"encoding/json/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// planned is a plan of vpc and database whose offer stands, at its first
// question, for need.
func (w *world) planned(need seam.Need) *record.Run {
	w.t.Helper()
	run := w.start(started(config.VerbPlan))
	w.append(run,
		seam.Summary{Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: epoch.Add(time.Hour), Needs: need, Units: changes(), Applies: []unit.Path{vpc, database}},
		seam.ApprovalWaiting{Round: 1, Needs: need, ExpiresAt: epoch.Add(time.Hour)},
	)
	return run
}

// changes are a change of each of vpc and database.
func changes() []seam.UnitChanges {
	return []seam.UnitChanges{
		{Unit: vpc, Changes: []seam.Change{{Kind: seam.ChangeKindAdd, Address: "aws_vpc.main"}}},
		{Unit: database, Changes: []seam.Change{{Kind: seam.ChangeKindChange, Address: "aws_db_instance.main"}}},
	}
}

// stateOf is the run as it stands.
func stateOf(t *testing.T, run *record.Run) record.RunState {
	t.Helper()
	st, err := run.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// approved is run, waiting at its first question, approved in the
// person's terminal.
func (w *world) approved(run *record.Run) *record.Run {
	w.t.Helper()
	if _, err := run.Approve(w.t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
		w.t.Fatal(err)
	}
	return run
}

// inEveryState are runs in each state a run can be in, each made by its
// arrange.
var inEveryState = []struct {
	state   seam.State
	arrange func(w *world) *record.Run
}{
	{seam.StatePlanning, func(w *world) *record.Run { return w.start(started(config.VerbApply)) }},
	{seam.StatePlanned, func(w *world) *record.Run { return w.planned(seam.NeedClick) }},
	{seam.StateWaiting, func(w *world) *record.Run { return w.waiting(seam.NeedClick) }},
	{seam.StateSigningIn, func(w *world) *record.Run {
		run, _ := w.askingForSignIn()
		return w.approved(run)
	}},
	{seam.StateApplying, func(w *world) *record.Run {
		run := w.approved(w.waiting(seam.NeedClick))
		w.append(run, seam.ApplyStarted{Round: 1})
		return run
	}},
	{seam.StateDestroying, func(w *world) *record.Run {
		run := w.start(started(config.VerbDestroy))
		w.awaiting(run, seam.NeedClick)
		w.append(w.approved(run), seam.ApplyStarted{Round: 1})
		return run
	}},
	{seam.StateCancelling, func(w *world) *record.Run {
		run := w.approved(w.waiting(seam.NeedClick))
		w.append(run, seam.ApplyStarted{Round: 1})
		if _, err := run.Cancel(w.t.Context(), seam.ByYou, seam.ViaCancel); err != nil {
			w.t.Fatal(err)
		}
		return run
	}},
	{seam.StateDone, func(w *world) *record.Run {
		run := w.approved(w.waiting(seam.NeedClick))
		w.append(run, seam.ApplyStarted{Round: 1}, seam.RoundFinished{Round: 1}, seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1})
		return run
	}},
	{seam.StateFailed, func(w *world) *record.Run {
		run := w.start(started(config.VerbApply))
		w.append(run, seam.RunFinished{End: seam.StateFailed, Round: 1, Rounds: 1})
		return run
	}},
	{seam.StateCancelled, func(w *world) *record.Run {
		run := w.waiting(seam.NeedClick)
		if _, err := run.Cancel(w.t.Context(), seam.ByYou, seam.ViaCancel); err != nil {
			w.t.Fatal(err)
		}
		return run
	}},
	{seam.StateRejected, func(w *world) *record.Run {
		run := w.waiting(seam.NeedClick)
		if _, err := run.Reject(w.t.Context(), q1, seam.ByYou, seam.ViaTerminal); err != nil {
			w.t.Fatal(err)
		}
		return run
	}},
	{seam.StateExpired, func(w *world) *record.Run {
		run := w.waiting(seam.NeedClick)
		w.clock.set(epoch.Add(2 * time.Hour))
		return run
	}},
}

func TestInEveryStateHoldsEveryState(t *testing.T) {
	var held []seam.State
	for _, tt := range inEveryState {
		held = append(held, tt.state)
	}
	if !slices.Equal(held, seam.States()) {
		t.Errorf("inEveryState holds %v, want every state, %v", held, seam.States())
	}
}

// The agent never approves: approve without a terminal, stdin and stdout
// both, refuses before anything else, whatever the run's state, and
// approves nothing. It names who approves, and how, and exits 3, kind
// never.
func TestApproveWithoutATerminalRefusesInEveryState(t *testing.T) {
	const want = "terrace: terrace approve needs a person at a terminal: only a person approves a run, in their own terminal\n" +
		"\nnext\n  for the user to see the run, and approve it if it waits\n    terrace watch k7f2\n"
	for _, terminals := range []cli.Terminals{{}, {Stdin: true}, {Stdout: true}} {
		for _, tt := range inEveryState {
			t.Run(string(tt.state)+fmtTerminals(terminals), func(t *testing.T) {
				w := newWorld(t)
				run := tt.arrange(w)
				before := stateOf(t, run)
				if before.State != tt.state {
					t.Fatalf("the run is %s, want %s", before.State, tt.state)
				}
				w.terminals = terminals

				code, stdout, stderr := w.terrace("approve", "k7f2")

				if code != 3 || stdout != "" || stderr != want {
					t.Errorf("terrace approve = %d, %q, %q; want 3 and %q", code, stdout, stderr, want)
				}
				if after := stateOf(t, run); !reflect.DeepEqual(after, before) {
					t.Errorf("the run after approve = %+v, want it as it was, %+v", after, before)
				}
			})
		}
	}
}

func fmtTerminals(t cli.Terminals) string {
	switch {
	case t.Stdin:
		return ", stdin a terminal"
	case t.Stdout:
		return ", stdout a terminal"
	}
	return ""
}

// Refused before anything else: a code no run has, and a folder in no
// repo, get the same refusal, which claims no run.
func TestApproveWithoutATerminalRefusesBeforeLookingTheRunUp(t *testing.T) {
	w := newWorld(t)
	w.cwd = t.TempDir()

	code, _, stderr := w.terrace("approve", "z9z9")

	if want := "terrace: terrace approve needs a person at a terminal: only a person approves a run, in their own terminal\n" +
		"\nnext\n  for the user to see the run, and approve it if it waits\n    terrace watch z9z9\n"; code != 3 || stderr != want {
		t.Errorf("terrace approve = %d, %q; want 3 and %q", code, stderr, want)
	}
}

// A code of another form is no run's, a usage error, with a terminal or
// without, and with --json.
func TestApproveOfAMalformedCodeIsAUsageError(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		inTerminal bool
	}{
		{"without a terminal", []string{"approve", "not a code"}, false},
		{"in a terminal", []string{"approve", "not a code"}, true},
		{"with --json", []string{"approve", "K7F2", "--json"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			if tt.inTerminal {
				w.screen, w.terminals = &screen{cols: 108, rows: 40}, cli.Terminals{Stdin: true, Stdout: true}
			}
			code, stdout, stderr := w.terrace(tt.args...)

			if code != 2 || !strings.Contains(stdout+stderr, "there's no run") && !strings.Contains(stdout+stderr, "not_found") {
				t.Errorf("terrace %q = %d, %q, %q; want 2, no run of that code", tt.args, code, stdout, stderr)
			}
		})
	}
}

// With --json, the refusal is the error document, in a terminal too: JSON
// is for a program, never a person. Its kind is never, its reason
// needs_a_person, and its step has the person approve.
func TestApproveWithJSONRefusesAsJSON(t *testing.T) {
	for name, inTerminal := range map[string]bool{"without a terminal": false, "in a terminal": true} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.waiting(seam.NeedClick)
			if inTerminal {
				w.screen, w.terminals = &screen{cols: 108, rows: 40}, cli.Terminals{Stdin: true, Stdout: true}
			}

			code, stdout, stderr := w.terrace("approve", "k7f2", "--json")

			var got struct {
				Error struct {
					Kind    string `json:"kind"`
					Reason  string `json:"reason"`
					Message string `json:"message"`
					Next    []struct {
						Command string `json:"command"`
					} `json:"next"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(stdout), &got); err != nil {
				t.Fatalf("terrace approve --json printed %q, not one JSON document: %v", stdout, err)
			}
			e := got.Error
			if code != 3 || stderr != "" || e.Kind != "never" || e.Reason != "needs_a_person" ||
				e.Message != "terrace approve needs a person at a terminal: only a person approves a run, in their own terminal" ||
				len(e.Next) != 1 || e.Next[0].Command != "terrace watch k7f2" {
				t.Errorf("terrace approve --json = %d, %q, stderr %q; want 3 and a never refusal, reason needs_a_person, next terrace watch k7f2", code, stdout, stderr)
			}
		})
	}
}
