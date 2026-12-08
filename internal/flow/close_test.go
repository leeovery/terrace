package flow_test

import (
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
)

// Decision 86.7, amending 70.3: every ending closes on one line, then
// next, each step's lead and, under it, its command, as a detach does.
func TestEachEndingClosesOnItsLineThenItsNextStepsWithTheirLeads(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		run  seamtest.Run
		want []string
	}{
		{"done", seamtest.K7F2(), []string{
			" ✓ applied 14:26 · 41 changes · 15m 02s", "",
			" next",
			"   see each unit's changes, and the log",
			"     terrace show k7f2",
		}},
		{"failed", seamtest.K7F2Failure(), []string{
			" next",
			"   read the whole log",
			"     terrace show k7f2 --log",
			"   once the failure is fixed, run it again: it plans the whole target afresh",
			"     terrace apply acme-prod/production",
		}},
		{"rejected", seamtest.K7F2Rejected(), []string{
			" ■ rejected 14:10 by you · nothing applied · 10m 00s", "",
			" next",
			"   once the change is reworked, run it again",
			"     terrace apply acme-prod/production",
		}},
		{"expired", seamtest.H3W8(), []string{
			" ◷ expired 12:21, not approved · nothing applied · 1h 01m", "",
			" next",
			"   run it again, to plan afresh",
			"     terrace apply acme-shared/shared",
		}},
		{"a plan expired", seamtest.K7F2Withdrawn(), []string{
			" ◷ plan expired 15:02, not applied · 1h 02m", "",
			" next",
			"   plan it again, to apply it",
			"     terrace plan acme-prod/production",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out := linesOf(t, record(tt.run.Entries).Rows(flow.MostWidth))
			if want := strings.Join(tt.want, "\n") + "\n"; !strings.HasSuffix(out, want) {
				t.Errorf("the run ends\n%s\nwant it to end\n%s", tail(out, len(tt.want)+2), want)
			}
		})
	}
}

// Decision 86, rules 2 and 3: a failed close names the units that failed,
// or, where none did, what the run was doing as its process stopped, and
// counts the changes that applied, where any did.
func TestAFailedCloseSaysWhatFailedOrWhatTheRunWasDoing(t *testing.T) {
	t.Parallel()
	run := seamtest.K7F2Started()
	a, b, c := run.Units[0], run.Units[1], run.Units[2]
	run.Units, run.Count = run.Units[:3], 3
	failed := func(u seam.Unit) seam.Event {
		return seam.UnitFailed{Unit: u.Path, Phase: seam.PhasePlan, Round: 1, Duration: time.Second}
	}
	tests := []struct {
		name   string
		failed []seam.Event
		end    seam.RunFinished
		want   string
	}{
		{"two units failed", []seam.Event{failed(a), failed(b)}, seam.RunFinished{},
			"✗ failed 14:00 · " + a.Name + " and " + b.Name + " failed · 9s"},
		{"three units failed", []seam.Event{failed(a), failed(b), failed(c)}, seam.RunFinished{},
			"✗ failed 14:00 · " + a.Name + ", " + b.Name + " and " + c.Name + " failed · 9s"},
		{"a unit failed after others applied", []seam.Event{failed(a)},
			seam.RunFinished{Results: []seam.Result{{Unit: b.Path, Outcome: seam.OutcomeApplied, Round: 1, Applied: 3, Planned: 3}}},
			"✗ failed 14:00 · " + a.Name + " failed · 3 changes applied · 9s"},
		{"the process stopped while planning", nil, seam.RunFinished{StoppedWhile: seam.StatePlanning},
			"✗ failed 14:00 · the run stopped while planning · 9s"},
		{"the process stopped while waiting", nil, seam.RunFinished{StoppedWhile: seam.StateWaiting},
			"✗ failed 14:00 · the run stopped while waiting for approval · 9s"},
		{"the process stopped at the delete sign-in", nil, seam.RunFinished{StoppedWhile: seam.StateSigningIn},
			"✗ failed 14:00 · the run stopped while waiting for the delete sign-in · 9s"},
		{"nothing known", nil, seam.RunFinished{}, "✗ failed 14:00 · 9s"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			e := &entriesAt{at: seamtest.At(14, 0, 0)}
			e.add(0, run)
			for _, u := range []seam.Unit{a, b, c} {
				e.add(0, seam.UnitStarted{Unit: u.Path, Phase: seam.PhasePlan, Round: 1})
			}
			e.add(time.Second, tt.failed...)
			end := tt.end
			end.End, end.Round, end.Rounds, end.Duration = seam.StateFailed, 1, 1, 9*time.Second
			e.add(9*time.Second, end)
			out := linesOf(t, record(e.entries).Rows(flow.MostWidth))
			if !strings.Contains(out, " "+tt.want+"\n") {
				t.Errorf("the run ends\n%s\nwant its close to read %q", tail(out, 4), tt.want)
			}
		})
	}
}

// tail is the last n lines of out.
func tail(out string, n int) string {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}
