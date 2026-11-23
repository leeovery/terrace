package flow_test

import (
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/seam/seamtest"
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
			"round 2 of 2 · eu-west-1 · planned 14:24 · expires 15:24",
			"# aws_db_instance.main must be replaced",
			"# aws_glue_job.events will be created",
			"✓ round 1 applied · 39 changes · 13m 26s",
		}, "✓ applied 14:26 · 41 changes · 15m 02s", "3 destroyed. Apply 41 changes across 24 units?  approved 14:10", true},
		{"a failure", seamtest.K7F2Failure(), []string{
			"terrace  apply acme-prod/production",
			"# aws_db_instance.main must be replaced",
			"✗ api/database        failed · 3 of 4 changes applied",
		}, "✗ failed 14:22 · api/database · 11m 04s", "3 destroyed. Apply 41 changes across 24 units?  approved 14:10", true},
		{"a rejection", seamtest.K7F2Rejected(), []string{
			"terrace  apply acme-prod/production",
			"# aws_db_instance.main must be replaced",
		}, "■ rejected 14:10 by you · nothing applied · 10m 00s", "3 destroyed. Apply 41 changes across 24 units?", false},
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

// A round's line too long for the terminal wraps as whole facts, none cut:
// round 2's, at 52 columns, keeps when its plan expires.
func TestARoundsLineWrapsAsWholeFacts(t *testing.T) {
	t.Parallel()
	text := liveText(t, seamtest.K7F2(), flow.LeastWidth)
	if !strings.Contains(text, " round 2 of 2 · eu-west-1 · planned 14:24\n expires 15:24\n") {
		t.Errorf("at %d the run drew\n%s\nwant round 2's line wrapped as whole facts", flow.LeastWidth, text)
	}
}
