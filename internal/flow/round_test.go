package flow_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
	"github.com/leeovery/terrace/internal/unit"
)

// liveText is run drawn live on a terminal w wide and tall enough that
// nothing scrolls away, the block redrawn after every event, as the
// terminal ends: the run's whole scrollback.
func liveText(t *testing.T, run seamtest.Run, w int) string {
	t.Helper()
	live := draw(t, w, tall, nordfox)
	for i, e := range run.Entries {
		live.now = e.Time
		live.must(live.region.Draw(live.view.Settle(e, w), live.view.Block(live.screen, flow.Tick{Now: e.Time, Frame: i})))
	}
	live.must(live.region.Close())
	return strings.Join(live.term.Grid().Text(), "\n")
}

// Decision 70.2, 70.3: each round's plan prints once, at its question, and
// never again: the title once, each round's line once, OpenTofu's text of
// each change once. After the answer the apply's rows follow, and the run
// ends on one close line: an approval keeps the question's line, answered
// beside it, and a rejection or an expiry puts its outcome in its place.
func TestEachRoundsPlanPrintsOnceAndTheRunEndsOnOneLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		run      seamtest.Run
		once     []string
		ends     string
		question string
		asked    bool
	}{
		{"a run of two rounds", seamtest.K7F2(), []string{
			"terrace  apply acme-prod/production",
			"round 1 of 2 · eu-west-1 · planned 14:02 · expires 15:02",
			"round 2 of 2 · planned 14:24 · expires 15:24",
			"# aws_db_instance.main must be replaced",
			"# aws_glue_job.events will be created",
			"✓ round 1 applied · 39 changes · 13m 26s",
		}, "✓ applied 14:26 · 41 changes · 15m 02s", "3 destroyed. Apply 39 changes across 23 units?  approved 14:10", true},
		{"a failure", seamtest.K7F2Failure(), []string{
			"terrace  apply acme-prod/production",
			"# aws_db_instance.main must be replaced",
			"✗ api/database        failed · 3 of 4 changes applied",
		}, "✗ failed 14:22 · api/database · 11m 04s", "3 destroyed. Apply 39 changes across 23 units?  approved 14:10", true},
		{"a rejection", seamtest.K7F2Rejected(), []string{
			"terrace  apply acme-prod/production",
			"# aws_db_instance.main must be replaced",
		}, "■ rejected 14:10 by you · nothing applied · 10m 00s", "3 destroyed. Apply 39 changes across 23 units?", false},
		{"an expiry", seamtest.H3W8(), []string{
			"terrace  apply acme-shared/shared",
			"# aws_ecr_repository.etl will be created",
		}, "◷ expired 12:21 · nothing applied · 1h 01m", "Nothing is destroyed. Apply 5 changes across 3 units?", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			text := liveText(t, tt.run, 108)
			for _, want := range append(tt.once, tt.ends) {
				if n := strings.Count(text, want); n != 1 {
					t.Errorf("the run drew %q %d times, want once:\n%s", want, n, text)
				}
			}
			if n := strings.Count(text, tt.question); n != map[bool]int{true: 1, false: 0}[tt.asked] {
				t.Errorf("the run drew its question %q %d times:\n%s", tt.question, n, text)
			}
			lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
			if !strings.Contains(text, " "+tt.ends+"\n") || strings.Index(text, tt.ends) < strings.LastIndex(text, "Plan: ") {
				t.Errorf("the run ends\n%s\nwant it to close on %q, after its plan", strings.Join(lines[max(0, len(lines)-8):], "\n"), tt.ends)
			}
		})
	}
}

// Approve's view at a later round prints that round's plan alone: the
// rounds before it, already applied, print nothing.
func TestApprovesViewPrintsOnlyTheRoundItOpensAt(t *testing.T) {
	t.Parallel()
	run := seamtest.K7F2()
	d := drawWith(t, 108, tall, nordfox, flow.Options{From: 2})
	for _, e := range run.Entries {
		d.now = e.Time
		d.must(d.region.Draw(d.view.Settle(e, 108), nil))
	}
	text := strings.Join(d.term.Grid().Text(), "\n")
	for _, gone := range []string{"# aws_db_instance.main must be replaced", "round 1 of 2", "round 1 applied"} {
		if strings.Contains(text, gone) {
			t.Errorf("approve at round 2 drew\n%s\nwant nothing of round 1, such as %q", text, gone)
		}
	}
	if n := strings.Count(text, "# aws_glue_job.events will be created"); n != 1 {
		t.Errorf("approve at round 2 drew round 2's plan %d times, want once:\n%s", n, text)
	}
}

// What settles into the scrollback is never cut: at 52 columns a failed
// unit's row wraps under its status, the line of units with no changes
// under its first name, and the close as whole facts, every name kept.
func TestWhatSettlesWrapsRatherThanCut(t *testing.T) {
	t.Parallel()
	text := liveText(t, seamtest.K7F2Failure(), flow.LeastWidth)
	if strings.Contains(text, "…") {
		t.Errorf("at %d the run settled a cut line:\n%s", flow.LeastWidth, text)
	}
	for _, want := range []string{
		" ✗ api/database       failed · 3 of 4        6m 12s\n                      changes applied ·\n",
		"               auth/alarms, ops/dashboards\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("at %d the run settled\n%s\nwant %q", flow.LeastWidth, text, want)
		}
	}
}

// A round's line too long for the terminal wraps as whole facts, none cut:
// round 1's, at 52 columns, keeps when its plan expires.
func TestARoundsLineWrapsAsWholeFacts(t *testing.T) {
	t.Parallel()
	text := liveText(t, seamtest.K7F2(), flow.LeastWidth)
	if !strings.Contains(text, " round 1 of 2 · eu-west-1 · planned 14:02\n expires 15:02\n") {
		t.Errorf("at %d the run drew\n%s\nwant round 1's line wrapped as whole facts", flow.LeastWidth, text)
	}
}

// entriesAt are events at, each its offset on from it.
type entriesAt struct {
	at      time.Time
	entries []seam.Entry
}

func (e *entriesAt) add(after time.Duration, events ...seam.Event) {
	for _, ev := range events {
		e.entries = append(e.entries, seam.Entry{Time: e.at.Add(after), Event: ev})
	}
}

// oneUnitPlanned is z9z9, an apply of one unit, iam/roles, planned with
// changes as OpenTofu wrote lines, summed up and asked about.
func oneUnitPlanned(lines []string, changes []seam.Change) []seam.Entry {
	run := seamtest.K7F2Started()
	p := run.Units[0].Path
	run.Code, run.Units, run.Count = "z9z9", []seam.Unit{{Path: p, Name: "iam/roles"}}, 1
	e := &entriesAt{at: seamtest.At(14, 0, 0)}
	e.add(0, run)
	e.add(time.Second, seam.UnitStarted{Unit: p, Phase: seam.PhasePlan, Round: 1})
	for _, l := range lines {
		e.add(2*time.Second, seam.UnitOutput{Unit: p, Line: l})
	}
	sum := seam.Summary{Round: 1, Rounds: 1, PlannedAt: e.at.Add(3 * time.Second), ExpiresAt: e.at.Add(time.Hour), Needs: seam.NeedClick,
		Units: []seam.UnitChanges{{Unit: p, Changes: changes}}, Applies: []unit.Path{p}}
	e.add(3*time.Second,
		seam.UnitPlanned{Unit: p, Round: 1, Changes: changes, Duration: 2 * time.Second},
		sum,
		seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: sum.ExpiresAt})
	return e.entries
}

// Decision 70.2: a unit's plan prints whole under its row whatever its
// resources' keys: a key with a space, a deposed object, and the line
// that sums the plan up.
func TestAPlansTextPrintsWholeWhateverItsKeys(t *testing.T) {
	t.Parallel()
	text := []string{
		`  # aws_iam_role.this["read only"] will be destroyed`,
		`  # (because aws_iam_role.this["read only"] is not in configuration)`,
		`  - resource "aws_iam_role" "this" {`,
		`      - name = "read only" -> null`,
		`    }`,
		`  # aws_iam_role.ops (deposed object 1a2b3c4d) will be destroyed`,
		`  - resource "aws_iam_role" "ops" {`,
		`    }`,
		"Plan: 0 to add, 0 to change, 2 to destroy.",
	}
	lines := append([]string{
		`aws_iam_role.this["read only"]: Refreshing state... [id=read only]`,
		"OpenTofu will perform the following actions:",
	}, text...)
	lines = append(lines, strings.Repeat("─", 77), "Saved the plan to: tfplan")
	changes := []seam.Change{
		{Kind: seam.ChangeKindDestroy, Address: `aws_iam_role.this["read only"]`},
		{Kind: seam.ChangeKindDestroy, Address: "aws_iam_role.ops"},
	}
	out := plainOf(t, oneUnitPlanned(lines, changes))
	row := " ◆ iam/roles  planned · 2 to destroy"
	at := strings.Index(out, row)
	if at < 0 {
		t.Fatalf("the plan printed\n%s\nwant %q", out, row)
	}
	for _, l := range text {
		if !strings.Contains(out[at:], "\n   "+l+"\n") {
			t.Errorf("the plan printed\n%s\nwant %q under the unit's row", out, l)
		}
	}
}

// A unit with changes whose plan text can't be read from what OpenTofu
// wrote never prints with nothing under it: one faint line says so, and
// where to read it whole.
func TestAPlanWhoseTextCantBeReadSaysSo(t *testing.T) {
	t.Parallel()
	changes := []seam.Change{{Kind: seam.ChangeKindChange, Address: "aws_iam_role.deploy"}}
	out := plainOf(t, oneUnitPlanned([]string{"aws_iam_role.deploy: Refreshing state... [id=deploy]"}, changes))
	want := " ◆ iam/roles  planned · 1 to change"
	if !strings.Contains(out, want+" ") || !strings.Contains(out, "\n   OpenTofu's plan text couldn't be read · terrace show z9z9 --log\n") {
		t.Errorf("the plan printed\n%s\nwant %q, and under it that its text couldn't be read", out, want)
	}
}

// A unit that fails to plan has the tools' diagnostic printed once, with
// its round's risks, and not again under the close.
func TestAPlansFailurePrintsItsDiagnosticOnce(t *testing.T) {
	t.Parallel()
	run := seamtest.K7F2Started()
	a, b := run.Units[0].Path, run.Units[1].Path
	run.Code, run.Units, run.Count = "z9z9", run.Units[:2], 2
	diag := []string{"Error: Unsupported argument", "", `  on main.tf line 12, in resource "aws_vpc" "main":`}
	e := &entriesAt{at: seamtest.At(14, 0, 0)}
	e.add(0, run)
	e.add(time.Second, seam.UnitStarted{Unit: a, Phase: seam.PhasePlan, Round: 1}, seam.UnitStarted{Unit: b, Phase: seam.PhasePlan, Round: 1})
	e.add(2*time.Second, seam.UnitPlanned{Unit: b, Round: 1, Duration: time.Second})
	e.add(3*time.Second,
		seam.UnitFailed{Unit: a, Phase: seam.PhasePlan, Round: 1, Duration: 2 * time.Second, Diagnostic: diag},
		seam.Summary{Round: 1, Rounds: 1, PlannedAt: e.at.Add(3 * time.Second), Needs: seam.NeedNone, Unchanged: []unit.Path{b},
			NotPlanned: []seam.UnitNotPlanned{{Unit: a}},
			Flags:      []seam.Flag{{Level: seam.FlagLevelError, Kind: seam.FlagKindError, Unit: a, Diagnostic: diag}}})
	e.add(4*time.Second, seam.RunFinished{End: seam.StateFailed, Round: 1, Rounds: 1, Duration: 4 * time.Second})
	out := plainOf(t, e.entries)
	if n := strings.Count(out, "Unsupported argument"); n != 1 {
		t.Errorf("the run printed its diagnostic %d times, want once:\n%s", n, out)
	}
	if !strings.Contains(out, "failed to plan") || strings.Index(out, "Unsupported argument") > strings.Index(out, "✗ failed 14:00") {
		t.Errorf("the run printed\n%s\nwant the diagnostic with the round's risks, before the close", out)
	}
}

// An apply with no approval keeps its units with no changes on their one
// line as its block settles, and an apply with nothing to change closes
// on no changes, never a zero count.
func TestAnApplyWithNoApprovalKeepsItsUnitsWithNoChanges(t *testing.T) {
	t.Parallel()
	run := seamtest.P2G7()
	last := run.Entries[len(run.Entries)-1].Time
	svc := run.Entries[0].Event.(seam.RunStarted).Units[6].Path
	entries := append(slices.Clone(run.Entries),
		seam.Entry{Time: last.Add(time.Second), Event: seam.UnitApplied{Unit: svc, Round: 1, Duration: 30 * time.Second,
			Changes: []seam.Change{{Kind: seam.ChangeKindChange, Address: "aws_ecs_service.api"}}}},
		seam.Entry{Time: last.Add(2 * time.Second), Event: seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: 5 * time.Minute,
			Totals: seam.Totals{Change: 2}}},
	)
	out := plainOf(t, entries)
	if !strings.Contains(out, "\n – no changes  platform/vpc, platform/cluster, api/cache, api/queue, api/alb\n") {
		t.Errorf("p2g7 printed\n%s\nwant its five units with no changes on their line", out)
	}
	var nothing []seam.Entry
	for _, e := range seamtest.B6M3().Entries {
		if s, ok := e.Event.(seam.RunStarted); ok {
			s.Verb, s.Levels = config.VerbApply, seam.TierLevels{Apply: config.LevelAllow}
			e.Event = s
		}
		nothing = append(nothing, e)
	}
	if out := plainOf(t, nothing); !strings.Contains(out, " ✓ applied 14:46 · no changes · 1m 47s") {
		t.Errorf("an apply with nothing to change printed\n%s\nwant it to close on no changes", out)
	}
}
