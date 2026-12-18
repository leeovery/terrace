package flow_test

import (
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
)

// Decision 86.7, amending 70.3: every ending closes on one line, then
// next, each step's lead and, under it, its command, as a detach does, in
// the run's own view, as watch and the live run print it.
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
			"   once it's fixed, run it again: it plans the whole target afresh",
			"     terrace apply acme-prod/production",
		}},
		{"cancelled", seamtest.K7F2Cancelled(), []string{
			" ■ cancelled 14:17 by you · 24 changes applied · 9m 52s", "",
			" next",
			"   see what applied, and the log",
			"     terrace show k7f2",
			"   run it again: it plans the whole target afresh",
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
			out := plainOf(t, tt.run.Entries)
			if want := strings.Join(tt.want, "\n") + "\n"; !strings.HasSuffix(out, want) {
				t.Errorf("the run ends\n%s\nwant it to end\n%s", tail(out, len(tt.want)+2), want)
			}
		})
	}
}

// Words rule 8: show's close leaves out the step that shows the run, the
// page it prints, and keeps each step that leads somewhere new: the log,
// and the run again. Where none is left, no next follows.
func TestShowsCloseLeavesOutTheStepThatShowsTheRun(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		run  seamtest.Run
		want []string
	}{
		{"done", seamtest.K7F2(), []string{
			"", " ✓ applied 14:26 · 41 changes · 15m 02s",
		}},
		{"failed", seamtest.K7F2Failure(), []string{
			" next",
			"   read the whole log",
			"     terrace show k7f2 --log",
			"   once it's fixed, run it again: it plans the whole target afresh",
			"     terrace apply acme-prod/production",
		}},
		{"cancelled", seamtest.K7F2Cancelled(), []string{
			" ■ cancelled 14:17 by you · 24 changes applied · 9m 52s", "",
			" next",
			"   run it again: it plans the whole target afresh",
			"     terrace apply acme-prod/production",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			out := linesOf(t, record(tt.run.Entries).Rows(flow.MostWidth))
			if want := strings.Join(tt.want, "\n") + "\n"; !strings.HasSuffix(out, want) {
				t.Errorf("show ends\n%s\nwant it to end\n%s", tail(out, len(tt.want)+2), want)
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
		{"the process stopped with its plan held", nil, seam.RunFinished{StoppedWhile: seam.StatePlanned},
			"✗ failed 14:00 · the run stopped while its plan could still be applied · 9s"},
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

// Decision 86, rule 1: an expired close says how far its round had come:
// "not approved" only where no approval landed; approved, its apply not
// begun; or waiting for the delete sign-in. A plan's own expiry says it
// wasn't applied, but a plan taken for an apply expires as an apply does.
func TestAnExpiredCloseSaysHowFarItsRoundHadCome(t *testing.T) {
	t.Parallel()
	q := seam.Question{Round: 1, Seq: 1}
	approved := seam.Answered{Question: q, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaTerminal}
	tests := []struct {
		name     string
		verb     config.Verb
		need     seam.Need
		answered []seam.Event
		want     string
	}{
		{"unanswered", config.VerbApply, seam.NeedClick, nil,
			"◷ expired 15:00, not approved · nothing applied · 1h 00m"},
		{"approved, its apply not begun", config.VerbApply, seam.NeedClick, []seam.Event{approved},
			"◷ expired 15:00 · approved, not applied · 1h 00m"},
		{"approved, waiting for the delete sign-in", config.VerbApply, seam.NeedClickAndSignin, []seam.Event{approved},
			"◷ expired 15:00 · waiting for the delete sign-in · 1h 00m"},
		{"a plan not taken", config.VerbPlan, seam.NeedClick, nil,
			"◷ plan expired 15:00, not applied · 1h 00m"},
		{"a plan taken for an apply", config.VerbPlan, seam.NeedClick, []seam.Event{approved},
			"◷ expired 15:00 · approved, not applied · 1h 00m"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			run := seamtest.K7F2Started()
			u := run.Units[0]
			run.Verb, run.Units, run.Count = tt.verb, run.Units[:1], 1
			e := &entriesAt{at: seamtest.At(14, 0, 0)}
			e.add(0, run, seam.UnitStarted{Unit: u.Path, Phase: seam.PhasePlan, Round: 1})
			e.add(time.Second,
				seam.UnitPlanned{Unit: u.Path, Round: 1, Duration: time.Second, Changes: []seam.Change{{Kind: seam.ChangeKindAdd, Address: "aws_sns_topic.a"}}},
				seam.ApprovalWaiting{Round: 1, Needs: tt.need, ExpiresAt: e.at.Add(time.Hour), SignIn: "acme-prod-delete"})
			e.add(2*time.Second, tt.answered...)
			e.add(time.Hour,
				seam.Answered{Question: q, Answer: seam.AnswerExpired},
				seam.RunFinished{End: seam.StateExpired, Round: 1, Rounds: 1, Duration: time.Hour})
			out := linesOf(t, record(e.entries).Rows(flow.MostWidth))
			if !strings.Contains(out, " "+tt.want+"\n") {
				t.Errorf("the run ends\n%s\nwant its close to read %q", tail(out, 4), tt.want)
			}
		})
	}
}

// Decision 86, rule 1: a cancelled run's show step says what applied only
// where something did.
func TestTheShowStepAfterACancelSaysWhatAppliedWhereAnythingDid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		applied int
		want    string
	}{
		{"changes applied", 24, "see what applied, and the log"},
		{"nothing applied", 0, "see each unit's changes, and the log"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := flow.Lead(seam.StateCancelled, seam.StepKindShow, tt.applied); got != tt.want {
				t.Errorf("Lead(cancelled, show, %d) = %q, want %q", tt.applied, got, tt.want)
			}
		})
	}
}

// tail is the last n lines of out.
func tail(out string, n int) string {
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	return strings.Join(lines[max(0, len(lines)-n):], "\n")
}
