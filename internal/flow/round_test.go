package flow_test

import (
	"regexp"
	"slices"
	"strconv"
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
			"round 1 of 2 · under eu-west-1 · planned 14:02 · expires 15:02",
			"round 2 of 2 · planned 14:24 · expires 15:24",
			"# aws_db_instance.main must be replaced",
			"# aws_glue_job.events will be created",
			"✓ round 1 of 2 applied · 39 changes · 13m 26s",
		}, "✓ applied 14:26 · 41 changes · 15m 02s", "3 resources will be destroyed. Apply 39 changes across 23 units?  approved 14:10", true},
		{"a failure", seamtest.K7F2Failure(), []string{
			"terrace  apply acme-prod/production",
			"# aws_db_instance.main must be replaced",
			"✗ api/database        failed · 3 of 4 changes applied",
		}, "✗ failed 14:22 · api/database failed · 35 changes applied · 11m 04s", "3 resources will be destroyed. Apply 39 changes across 23 units?  approved 14:10", true},
		{"a rejection", seamtest.K7F2Rejected(), []string{
			"terrace  apply acme-prod/production",
			"# aws_db_instance.main must be replaced",
		}, "■ rejected 14:10 by you · nothing applied · 10m 00s", "3 resources will be destroyed. Apply 39 changes across 23 units?", false},
		{"an expiry", seamtest.H3W8(), []string{
			"terrace  apply acme-shared/shared",
			"# aws_ecr_repository.etl will be created",
		}, "◷ expired 12:21, not approved · nothing applied · 1h 01m", "Nothing will be destroyed. Apply 5 changes across 3 units?", false},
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
	for _, gone := range []string{"# aws_db_instance.main must be replaced", "round 1 of 2", "round 1 of 2 applied"} {
		if strings.Contains(text, gone) {
			t.Errorf("approve at round 2 drew\n%s\nwant nothing of round 1, such as %q", text, gone)
		}
	}
	if n := strings.Count(text, "# aws_glue_job.events will be created"); n != 1 {
		t.Errorf("approve at round 2 drew round 2's plan %d times, want once:\n%s", n, text)
	}
}

// What settles into the scrollback is never cut: at 52 columns a failed
// unit's row wraps under its status, each fact whole, none parted from
// the " · " before it, the line of units with no changes under its first
// name, and the close as whole facts, every name kept.
func TestWhatSettlesWrapsRatherThanCut(t *testing.T) {
	t.Parallel()
	text := liveText(t, seamtest.K7F2Failure(), flow.LeastWidth)
	if strings.Contains(text, "…") {
		t.Errorf("at %d the run settled a cut line:\n%s", flow.LeastWidth, text)
	}
	for _, want := range []string{
		" ✗ api/database       failed                 6m 12s\n                      3 of 4 changes applied\n",
		"               auth/alarms, ops/dashboards\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("at %d the run settled\n%s\nwant %q", flow.LeastWidth, text, want)
		}
	}
}

// A name wider than the line is never cut either: at 52 columns it breaks
// as a value does wherever it settles, in its rows, in the question
// answered, and in the close.
func TestANameWiderThanTheLineSettlesWhole(t *testing.T) {
	t.Parallel()
	const long = "services/services/services/services/services/services/api-gateway"
	entries := oneUnitPlanned([]string{
		"OpenTofu will perform the following actions:",
		"  # aws_iam_role.deploy will be updated in-place",
		"Plan: 0 to add, 1 to change, 0 to destroy.",
		strings.Repeat("─", 77),
	}, []seam.Change{{Kind: seam.ChangeKindChange, Address: "aws_iam_role.deploy"}})
	run := entries[0].Event.(seam.RunStarted)
	run.Units = []seam.Unit{{Path: run.Units[0].Path, Name: long}}
	entries[0].Event = run
	p := run.Units[0].Path
	e := &entriesAt{at: seamtest.At(14, 0, 0), entries: entries}
	e.add(4*time.Second,
		seam.Answered{Question: seam.Question{Round: 1, Seq: 1}, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaTerminal},
		seam.ApplyStarted{Round: 1}, seam.UnitStarted{Unit: p, Phase: seam.PhaseApply, Round: 1})
	e.add(9*time.Second,
		seam.UnitFailed{Unit: p, Phase: seam.PhaseApply, Round: 1, Duration: 5 * time.Second, Diagnostic: []string{"Error: boom"}},
		seam.RunFinished{End: seam.StateFailed, Round: 1, Rounds: 1, Duration: 9 * time.Second, Results: []seam.Result{{Unit: p, Outcome: seam.OutcomeFailed}}})
	out := plainAt(t, e.entries, flow.LeastWidth)
	if strings.Contains(out, "…") {
		t.Errorf("at %d the run settled a cut line:\n%s", flow.LeastWidth, out)
	}
	unspaced := regexp.MustCompile(`\s+`)
	joined := unspaced.ReplaceAllString(out, "")
	for _, where := range []string{"Apply 1 change to " + long + "?", "✗ failed 14:00 " + long} {
		if !strings.Contains(joined, unspaced.ReplaceAllString(where, "")) {
			t.Errorf("at %d the run settled\n%s\nwant %q, the name whole", flow.LeastWidth, out, where)
		}
	}
}

// A round's line too long for the terminal wraps as whole facts, none cut:
// round 1's, at 52 columns, keeps when its plan expires.
func TestARoundsLineWrapsAsWholeFacts(t *testing.T) {
	t.Parallel()
	text := liveText(t, seamtest.K7F2(), flow.LeastWidth)
	if !strings.Contains(text, " round 1 of 2 · under eu-west-1 · planned 14:02\n expires 15:02\n") {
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
	return oneUnitPlannedIn([][]string{lines}, changes)
}

// oneUnitPlannedIn is oneUnitPlanned where Terragrunt ran the unit's plan
// once for each of attempts, OpenTofu writing its lines, each attempt
// after the first started over as Terragrunt retried it.
func oneUnitPlannedIn(attempts [][]string, changes []seam.Change) []seam.Entry {
	run := seamtest.K7F2Started()
	p := run.Units[0].Path
	run.Code, run.Units, run.Count = "z9z9", []seam.Unit{{Path: p, Name: "iam/roles"}}, 1
	e := &entriesAt{at: seamtest.At(14, 0, 0)}
	e.add(0, run)
	for _, lines := range attempts {
		e.add(time.Second, seam.UnitStarted{Unit: p, Phase: seam.PhasePlan, Round: 1})
		for _, l := range lines {
			e.add(2*time.Second, seam.UnitOutput{Unit: p, Line: l})
		}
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

// A unit Terragrunt retried prints its last attempt's plan alone: what
// OpenTofu wrote before it started over, a whole plan, one that met a
// problem part way and never closed its section, or what it found changed
// outside it before it failed, is of an attempt that's over.
func TestARetriedPlanPrintsItsLastAttemptAlone(t *testing.T) {
	t.Parallel()
	attempt := func(to string) []string {
		return []string{
			"terraform_data.web: Refreshing state... [id=1]",
			"OpenTofu will perform the following actions:",
			"  # terraform_data.web will be updated in-place",
			`  ~ resource "terraform_data" "web" {`,
			`      ~ input = "a" -> "` + to + `"`,
			"    }",
			"Plan: 0 to add, 1 to change, 0 to destroy.",
			strings.Repeat("─", 77),
			"Saved the plan to: tfplan",
		}
	}
	drift := tofuLines(t, "drift")
	drift = append(drift[:slices.IndexFunc(drift, func(l string) bool { return strings.HasPrefix(l, "─") })+1], "Error: Provider produced inconsistent result")
	tests := []struct {
		name          string
		first, second []string
		stale, fresh  string
	}{
		{"a whole plan, then another", append(attempt("b"), "Error releasing the state lock"), attempt("c"), `"a" -> "b"`, `"a" -> "c"`},
		{"a plan that met a problem part way, then a whole one", tofuLines(t, "partial"), tofuLines(t, "check"), "Error: Resource precondition failed", "Warning: Check block assertion failed"},
		{"a plan that found drift then failed, then one that found none", drift, tofuLines(t, "apply"), "Note: Objects have changed outside of OpenTofu", "# terraform_data.legacy_redirect will be destroyed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			changes := []seam.Change{{Kind: seam.ChangeKindChange, Address: "terraform_data.web"}}
			out := plainOf(t, oneUnitPlannedIn([][]string{tt.first, tt.second}, changes))
			if strings.Contains(out, tt.stale) || strings.Count(out, tt.fresh) != 1 {
				t.Errorf("the plan printed\n%s\nwant %q once, and nothing of the first attempt, such as %q", out, tt.fresh, tt.stale)
			}
		})
	}
}

// Decision 73.3: a round asks of what it applies, and nothing else: a unit
// waiting for the next round, which destroys, is in neither the round's
// risks, nor the count of what it destroys, nor the sign-in's reason. Its
// round raises it.
func TestAWaitingUnitsChangesAreRaisedWithItsOwnRound(t *testing.T) {
	t.Parallel()
	run := seamtest.K7F2Started()
	a, b := run.Units[0].Path, run.Units[1].Path
	run.Code, run.Units, run.Count = "z9z9", run.Units[:2], 2
	e := &entriesAt{at: seamtest.At(14, 0, 0)}
	e.add(0, run)
	e.add(time.Second, seam.UnitStarted{Unit: a, Phase: seam.PhasePlan, Round: 1}, seam.UnitStarted{Unit: b, Phase: seam.PhasePlan, Round: 1})
	replaces := []seam.Change{{Kind: seam.ChangeKindReplace, Address: "aws_db_instance.main"}}
	destroys := []seam.Change{{Kind: seam.ChangeKindDestroy, Address: "aws_glue_job.old"}}
	wait := seam.Wait{Reason: seam.WaitReasonMockOutputs, From: []unit.Path{a}}
	sum := seam.Summary{Round: 1, Rounds: 2, PlannedAt: e.at.Add(3 * time.Second), ExpiresAt: e.at.Add(time.Hour), Needs: seam.NeedClickAndSignin,
		Units: []seam.UnitChanges{{Unit: a, Changes: replaces}, {Unit: b, Changes: destroys}}, Applies: []unit.Path{a},
		Flags: []seam.Flag{
			{Level: seam.FlagLevelRed, Kind: seam.FlagKindReplace, Address: "aws_db_instance.main", Unit: a},
			{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDestroy, Address: "aws_glue_job.old", Unit: b},
			{Level: seam.FlagLevelNote, Kind: seam.FlagKindNextRound, Unit: b, Wait: &wait},
		}}
	e.add(3*time.Second,
		seam.UnitPlanned{Unit: a, Round: 1, Changes: replaces, Duration: 2 * time.Second},
		seam.UnitPlanned{Unit: b, Round: 1, Changes: destroys, Duration: 2 * time.Second, Wait: &wait},
		sum,
		seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClickAndSignin, ExpiresAt: sum.ExpiresAt, SignIn: "acme-prod-delete"})
	v := flow.NewView(flow.Options{Zone: seamtest.Zone})
	var printed []string
	for _, en := range e.entries {
		for _, r := range v.Settle(en, flow.MostWidth) {
			printed = append(printed, r.Text())
		}
	}

	if got := strings.Join(printed, "\n"); strings.Contains(got, "aws_glue_job.old") || !strings.Contains(got, "aws_db_instance.main") {
		t.Errorf("the round printed\n%s\nwant the replacement among its risks, and nothing of the waiting unit's destroy", got)
	}
	if got, want := blockText(v, e.at.Add(4*time.Second)), "1 resource will be destroyed. Apply 1 change to "; !strings.Contains(got, want) {
		t.Errorf("the round asks\n%s\nwant %q", got, want)
	}
	if got, want := v.SignInFor(), "This apply replaces resources, so it needs"; !strings.HasPrefix(got, want) {
		t.Errorf("the sign-in is for %q, want %q", got, want)
	}
}

// A resource moved and changed is one change, as OpenTofu's Plan line
// says: the question, a plan's close and an apply's close count a change
// for each resource, while the unit's row words each kind.
func TestAResourceMovedAndChangedCountsOnce(t *testing.T) {
	t.Parallel()
	changes := []seam.Change{{Kind: seam.ChangeKindChange, Address: "aws_iam_role.deploy", From: "aws_iam_role.old"}}
	planned := oneUnitPlanned([]string{
		"OpenTofu will perform the following actions:",
		"  # aws_iam_role.deploy will be updated in-place",
		"  # (moved from aws_iam_role.old)",
		`  ~ resource "aws_iam_role" "deploy" {`,
		`      ~ max_session_duration = 3600 -> 7200`,
		"    }",
		"Plan: 0 to add, 1 to change, 0 to destroy.",
		strings.Repeat("─", 77),
	}, changes)
	p := planned[0].Event.(seam.RunStarted).Units[0].Path

	asked := &entriesAt{at: seamtest.At(14, 0, 0), entries: slices.Clone(planned)}
	applied := &entriesAt{at: seamtest.At(14, 0, 0), entries: slices.Clone(planned)}
	applied.add(4*time.Second,
		seam.Answered{Question: seam.Question{Round: 1, Seq: 1}, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaTerminal},
		seam.ApplyStarted{Round: 1}, seam.UnitStarted{Unit: p, Phase: seam.PhaseApply, Round: 1})
	applied.add(9*time.Second,
		seam.UnitApplied{Unit: p, Round: 1, Changes: changes, Duration: 5 * time.Second},
		seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: 9 * time.Second, Totals: seam.Count(changes),
			Results: []seam.Result{{Unit: p, Outcome: seam.OutcomeApplied, Round: 1, Applied: 1, Planned: 1}}})
	var plan []seam.Entry
	for _, e := range planned {
		switch ev := e.Event.(type) {
		case seam.RunStarted:
			ev.Verb, ev.Levels = config.VerbPlan, seam.TierLevels{}
			e.Event = ev
		case seam.Summary:
			ev.Needs, ev.Applies, ev.ExpiresAt = seam.NeedNone, nil, time.Time{}
			e.Event = ev
		case seam.ApprovalWaiting:
			continue
		}
		plan = append(plan, e)
	}
	plan = append(plan, seam.Entry{Time: seamtest.At(14, 0, 9), Event: seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: 9 * time.Second}})

	tests := []struct {
		name    string
		entries []seam.Entry
		want    []string
	}{
		{"the question", asked.entries, []string{"planned · 1 to change, 1 to move", "Apply 1 change to iam/roles?"}},
		{"a plan's close", plan, []string{"✓ planned 14:00 · 1 change · 9s"}},
		{"an apply's close", applied.entries, []string{"✓ applied 14:00 · 1 change · 9s"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			v := flow.NewView(flow.Options{Zone: seamtest.Zone})
			var lines []string
			var last time.Time
			for _, e := range tt.entries {
				for _, r := range v.Settle(e, flow.MostWidth) {
					lines = append(lines, r.Text())
				}
				last = e.Time
			}
			got := strings.Join(lines, "\n") + "\n" + blockText(v, last)
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("the run drew\n%s\nwant %q", got, want)
				}
			}
		})
	}
}

// A unit with changes whose plan text can't be read whole from what
// OpenTofu wrote never prints with nothing, or part of it, under it: one
// faint line says so, and where to read it whole. Text with no Plan line,
// which OpenTofu always writes where resources change, is part of it.
func TestAPlanWhoseTextCantBeReadSaysSo(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		lines []string
	}{
		{"no text", []string{"aws_iam_role.deploy: Refreshing state... [id=deploy]"}},
		{"no Plan line", []string{
			"Note: Objects have changed outside of OpenTofu",
			"  # aws_iam_role.deploy has changed",
			strings.Repeat("─", 77),
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			changes := []seam.Change{{Kind: seam.ChangeKindChange, Address: "aws_iam_role.deploy"}}
			out := plainOf(t, oneUnitPlanned(tt.lines, changes))
			want := " ◆ iam/roles  planned · 1 to change"
			if !strings.Contains(out, want+" ") || !strings.Contains(out, "\n   couldn't read this unit's plan from OpenTofu's output · read the whole log: terrace show z9z9 --log\n") {
				t.Errorf("the plan printed\n%s\nwant %q, and under it that its text couldn't be read", out, want)
			}
			if strings.Contains(out, "has changed") {
				t.Errorf("the plan printed\n%s\nwant none of its text, read in part", out)
			}
		})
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

// Decision 74: a round that applies nothing, its summary needing nothing,
// names no applies, yet isn't an old record's round of every unit: it
// raises no change, as none of its units applies one.
func TestARoundApplyingNothingRaisesNoChange(t *testing.T) {
	t.Parallel()
	run := seamtest.K7F2Started()
	p := run.Units[0].Path
	run.Code, run.Units, run.Count = "z9z9", run.Units[:1], 1
	e := &entriesAt{at: seamtest.At(14, 0, 0)}
	e.add(0, run)
	e.add(time.Second, seam.UnitStarted{Unit: p, Phase: seam.PhasePlan, Round: 1})
	destroys := []seam.Change{{Kind: seam.ChangeKindDestroy, Address: "aws_glue_job.old"}}
	mocks := &seam.Mocks{Folders: []string{"../outside"}}
	sum := seam.Summary{Round: 1, Rounds: 1, PlannedAt: e.at.Add(3 * time.Second), Needs: seam.NeedNone,
		Units: []seam.UnitChanges{{Unit: p, Changes: destroys}},
		Flags: []seam.Flag{
			{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDestroy, Address: "aws_glue_job.old", Unit: p},
			{Level: seam.FlagLevelNote, Kind: seam.FlagKindMocked, Unit: p, Mocks: mocks},
		}}
	e.add(3*time.Second, seam.UnitPlanned{Unit: p, Round: 1, Changes: destroys, Duration: 2 * time.Second, Mocks: mocks}, sum)
	if out := plainOf(t, e.entries); strings.Contains(out, "destroys aws_glue_job.old") {
		t.Errorf("a round that applies nothing drew\n%s\nwant no destroy raised, as it applies none", out)
	}
}

// An apply that changes outputs alone closes as its plan's close does, on
// its output changes, never on no changes.
func TestAnApplyOfOutputsAloneClosesOnItsOutputChanges(t *testing.T) {
	t.Parallel()
	e := &entriesAt{at: seamtest.At(14, 0, 0)}
	for _, en := range oneUnitPlanned(tofuLines(t, "outputs"), nil) {
		if planned, ok := en.Event.(seam.UnitPlanned); ok {
			planned.Outputs = []string{"endpoint"}
			en.Event = planned
		}
		e.entries = append(e.entries, en)
	}
	p := e.entries[0].Event.(seam.RunStarted).Units[0].Path
	e.add(4*time.Second,
		seam.Answered{Question: seam.Question{Round: 1, Seq: 1}, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaTerminal},
		seam.ApplyStarted{Round: 1}, seam.UnitStarted{Unit: p, Phase: seam.PhaseApply, Round: 1})
	e.add(9*time.Second,
		seam.UnitApplied{Unit: p, Round: 1, Duration: 5 * time.Second},
		seam.RunFinished{End: seam.StateDone, Round: 1, Rounds: 1, Duration: 9 * time.Second,
			Results: []seam.Result{{Unit: p, Outcome: seam.OutcomeApplied, Round: 1}}})
	if out := plainOf(t, e.entries); !strings.Contains(out, "✓ applied 14:00 · output changes · 9s") {
		t.Errorf("an apply of outputs alone drew\n%s\nwant it closed on its output changes", out)
	}
}

// A round's line counts a change for each resource it applied, as the
// question did: a resource moved and changed is one change.
func TestARoundsLineCountsEachResourceItApplied(t *testing.T) {
	t.Parallel()
	run := seamtest.K7F2Started()
	a, b := run.Units[0].Path, run.Units[1].Path
	run.Code, run.Units, run.Count = "z9z9", run.Units[:2], 2
	e := &entriesAt{at: seamtest.At(14, 0, 0)}
	e.add(0, run)
	e.add(time.Second, seam.UnitStarted{Unit: a, Phase: seam.PhasePlan, Round: 1}, seam.UnitStarted{Unit: b, Phase: seam.PhasePlan, Round: 1})
	moved := []seam.Change{{Kind: seam.ChangeKindChange, Address: "aws_iam_role.deploy", From: "aws_iam_role.old"}}
	wait := seam.Wait{Reason: seam.WaitReasonMockOutputs, From: []unit.Path{a}}
	sum := seam.Summary{Round: 1, Rounds: 2, PlannedAt: e.at.Add(3 * time.Second), ExpiresAt: e.at.Add(time.Hour), Needs: seam.NeedClick,
		Units: []seam.UnitChanges{{Unit: a, Changes: moved}}, Applies: []unit.Path{a},
		Flags: []seam.Flag{{Level: seam.FlagLevelNote, Kind: seam.FlagKindNextRound, Unit: b, Wait: &wait}}}
	e.add(3*time.Second,
		seam.UnitPlanned{Unit: a, Round: 1, Changes: moved, Duration: 2 * time.Second},
		seam.UnitPlanned{Unit: b, Round: 1, Duration: 2 * time.Second, Wait: &wait},
		sum,
		seam.ApprovalWaiting{Round: 1, Needs: seam.NeedClick, ExpiresAt: sum.ExpiresAt})
	e.add(4*time.Second,
		seam.Answered{Question: seam.Question{Round: 1, Seq: 1}, Answer: seam.AnswerApproved, By: seam.ByYou, Via: seam.ViaTerminal},
		seam.ApplyStarted{Round: 1}, seam.UnitStarted{Unit: a, Phase: seam.PhaseApply, Round: 1})
	e.add(9*time.Second,
		seam.UnitApplied{Unit: a, Round: 1, Changes: moved, Duration: 5 * time.Second},
		seam.RoundFinished{Round: 1, Applied: []unit.Path{a}, Totals: seam.Count(moved), Duration: 5 * time.Second,
			Waiting: []seam.UnitWait{{Unit: b, Wait: wait}}})
	if out := plainOf(t, e.entries); !strings.Contains(out, "✓ round 1 of 2 applied · 1 change · 5s") {
		t.Errorf("a round applying a resource moved and changed drew\n%s\nwant its line to count the one resource", out)
	}
}

// A record written before summaries named the units their round applies
// applies as it always did: every unit its round changes takes its turn,
// data/etl's among them.
func TestAnOldRecordsApplyTakesEveryUnitItChanges(t *testing.T) {
	t.Parallel()
	v := flow.NewView(flow.Options{Zone: seamtest.Zone})
	for _, e := range seamtest.K7F2().Until(seamtest.K7F2Applying) {
		if s, ok := e.Event.(seam.Summary); ok {
			s.Applies = nil
			e.Event = s
		}
		v.Settle(e, flow.MostWidth)
	}
	got := blockText(v, seamtest.K7F2Applying)
	for _, want := range []string{"applying across 24 units…", "data/etl"} {
		if !strings.Contains(got, want) {
			t.Errorf("an old record's apply reads\n%s\nwant %q", got, want)
		}
	}
}

// Decision 74: a risk's line wraps fact by fact, as the sheet's other
// lines do, and the question's at its parts: at any width, no line ends
// on a " ·", a replacement's attribute never parts from what forces it,
// and the question keeps where it applies whole.
func TestRisksAndTheQuestionWrapAsWholeFacts(t *testing.T) {
	t.Parallel()
	for _, w := range []int{flow.LeastWidth, 53, 54, 55, 56, 57, 58, 60, 62, 64, 66, 73, 90, 108, flow.MostWidth} {
		t.Run(strconv.Itoa(w), func(t *testing.T) {
			t.Parallel()
			text := liveText(t, seamtest.K7F2(), w) + "\n" + liveText(t, seamtest.U3K9(), w)
			for line := range strings.SplitSeq(text, "\n") {
				if strings.HasSuffix(strings.TrimRight(line, " "), " ·") {
					t.Errorf("the run drew %q, a line ending on its parting", line)
				}
			}
			for _, whole := range []string{"engine_version 15.4 → 16.1 forces replacement", "across 23 units?", "across 2 units?"} {
				if !strings.Contains(text, whole) {
					t.Errorf("the run drew\n%s\nwant %q whole", text, whole)
				}
			}
		})
	}
}
