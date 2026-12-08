package flow_test

import (
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
)

// blockText is v's block at now on a terminal wide enough for every part
// of it, a line a row.
func blockText(v *flow.View, now time.Time) string {
	rows := v.Block(flow.Screen{Width: flow.MostWidth, Height: 60}, flow.Tick{Now: now})
	lines := make([]string, len(rows))
	for i := range rows {
		lines[i] = rows[i].Text()
	}
	return strings.Join(lines, "\n")
}

// Decision 70.1: a unit's row says where it stands in words: planning,
// with OpenTofu's latest line that says anything of progress, the id it
// names a resource by left off, and its plan's own text and the line that
// sums it up never shown there; then planned, with its counts as OpenTofu
// words them.
func TestAUnitsRowSaysWhereItStandsInWords(t *testing.T) {
	t.Parallel()
	started := seamtest.At(14, 0, 0)
	run := seamtest.K7F2Started()
	u := run.Units[0]
	v := flow.NewView(flow.Options{Zone: seamtest.Zone, KeysUnread: true})
	settle := func(after time.Duration, ev seam.Event) {
		v.Settle(seam.Entry{Time: started.Add(after), Event: ev}, flow.MostWidth)
	}
	settle(0, run)
	settle(time.Second, seam.UnitStarted{Unit: u.Path, Phase: seam.PhasePlan, Round: 1})
	steps := []struct {
		line string
		want string
	}{
		{"aws_vpc.main: Refreshing state... [id=vpc-0a1b2c3d4e5f60718]", "planning  aws_vpc.main: Refreshing state..."},
		{`  ~ resource "aws_vpc" "main" {`, "planning  aws_vpc.main: Refreshing state..."},
		{"Plan: 0 to add, 1 to change, 0 to destroy.", "planning  aws_vpc.main: Refreshing state..."},
		{`    tofu apply "tfplan"`, "planning  aws_vpc.main: Refreshing state..."},
	}
	for _, step := range steps {
		settle(2*time.Second, seam.UnitOutput{Unit: u.Path, Line: step.line})
		if got := blockText(v, started.Add(2*time.Second)); !strings.Contains(got, step.want) || strings.Contains(got, "[id=") || strings.Contains(got, "to add") {
			t.Errorf("after %q the block reads\n%s\nwant %q", step.line, got, step.want)
		}
	}
	settle(3*time.Second, seam.UnitPlanned{Unit: u.Path, Round: 1, Duration: 2 * time.Second, Changes: []seam.Change{
		{Kind: seam.ChangeKindChange, Address: "aws_vpc.main"}, {Kind: seam.ChangeKindAdd, Address: "aws_subnet.a"},
	}})
	if got, want := blockText(v, started.Add(3*time.Second)), "◆ "+u.Name+"        planned · 1 to add, 1 to change"; !strings.Contains(got, want) {
		t.Errorf("planned, the block reads\n%s\nwant %q", got, want)
	}
}

// A unit's later word in the same round replaces its earlier one: a unit
// that planned with no changes, then failed, leaves the no-changes line,
// and its row says it failed.
func TestAUnitsLaterWordReplacesItsEarlier(t *testing.T) {
	t.Parallel()
	started := seamtest.At(14, 0, 0)
	run := seamtest.K7F2Started()
	u := run.Units[0]
	v := flow.NewView(flow.Options{Zone: seamtest.Zone, KeysUnread: true})
	v.Settle(seam.Entry{Time: started, Event: run}, flow.MostWidth)
	v.Settle(seam.Entry{Time: started.Add(time.Second), Event: seam.UnitStarted{Unit: u.Path, Phase: seam.PhasePlan, Round: 1}}, flow.MostWidth)
	v.Settle(seam.Entry{Time: started.Add(2 * time.Second), Event: seam.UnitPlanned{Unit: u.Path, Round: 1, Duration: time.Second}}, flow.MostWidth)
	if got := blockText(v, started.Add(2*time.Second)); !strings.Contains(got, "– no changes in 1 unit  "+u.Name) {
		t.Fatalf("planned with no changes, the block reads\n%s\nwant it among the no changes", got)
	}
	v.Settle(seam.Entry{Time: started.Add(3 * time.Second), Event: seam.UnitFailed{
		Unit: u.Path, Phase: seam.PhasePlan, Round: 1, Duration: 2 * time.Second,
	}}, flow.MostWidth)
	got := blockText(v, started.Add(3*time.Second))
	if strings.Contains(got, "no changes") || !strings.Contains(got, "✗ "+u.Name) || !strings.Contains(got, "failed") {
		t.Errorf("failed after it planned, the block reads\n%s\nwant it out of the no changes, its row failed", got)
	}
}

// A risk too long for its line wraps under itself, every character of it
// kept: its resource's name and its unit's are never cut
// (design/terminal-ui.md, "The summary").
func TestALongRiskKeepsItsNames(t *testing.T) {
	t.Parallel()
	run := seamtest.LongNamesSummarised()
	long := run.Entries[0].Event.(seam.RunStarted).Units[1]
	address := "aws_api_gateway_stage.production_v1_legacy_kept_for_the_partner_integration"
	v := flow.NewView(flow.Options{Zone: seamtest.Zone, KeysUnread: true})
	var rows []ink.Row
	for _, e := range run.Entries {
		if sum, ok := e.Event.(seam.Summary); ok {
			sum.Flags = []seam.Flag{{Level: seam.FlagLevelRed, Kind: seam.FlagKindDestroy, Address: address, Unit: long.Path, HoldsData: true}}
			e.Event = sum
		}
		rows = append(rows, v.Settle(e, 73)...)
	}
	var risk []string
	for _, r := range rows {
		if r.Width() > 72 {
			t.Errorf("a row is %d wide, past 72: %q", r.Width(), r.Text())
		}
		if text := r.Text(); strings.HasPrefix(text, " ✖ ") || len(risk) > 0 && strings.HasPrefix(text, "   ") {
			risk = append(risk, strings.TrimSpace(strings.TrimPrefix(text, " ✖ ")))
		}
	}
	joined := strings.Join(risk, "")
	for _, want := range []string{address, long.Name, "it holds data"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the risk reads\n%s\nwant %q whole", strings.Join(risk, "\n"), want)
		}
	}
}

// Decision 70.1: as a round's apply begins, each of the units it applies
// waits its turn, queued, until it starts; one waiting for the next round
// isn't among them.
func TestAnApplysUnitsQueueUntilTheyStart(t *testing.T) {
	t.Parallel()
	got := blockText(k7f2Applying(t), seamtest.K7F2Applying)
	for _, want := range []string{" · api/cache           queued", " ⠋ api/database        applying", "applying across 23 units…"} {
		if !strings.Contains(got, want) {
			t.Errorf("the apply's block reads\n%s\nwant %q", got, want)
		}
	}
	if strings.Contains(got, "planned") || strings.Contains(got, "data/etl") {
		t.Errorf("the apply's block reads\n%s\nwant no unit still planned, and none for round 2", got)
	}
}

// Decision 86: a plan's block says what it's doing as an apply's does: the
// first round, how many units it plans, those left out not counted; a
// later round, which round of how many.
func TestAPlansBlockSaysWhatItPlans(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		run  seamtest.Run
		at   time.Time
		want string
	}{
		{"round 1", seamtest.K7F2(), seamtest.K7F2Planning, " ⠋ planning 40 units…"},
		{"round 1, a unit left out", seamtest.H3W8(), seamtest.At(11, 20, 1), " ⠋ planning 4 units…"},
		{"round 2", seamtest.K7F2(), seamtest.K7F2Round2Planning, " ⠋ planning round 2 of 2…"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			v := flow.NewView(flow.Options{Zone: seamtest.Zone})
			for _, e := range tt.run.Until(tt.at) {
				v.Settle(e, flow.MostWidth)
			}
			if got := blockText(v, tt.at); !strings.Contains(got, "\n"+tt.want+"\n") {
				t.Errorf("planning, the block reads\n%s\nwant %q over its keys", got, tt.want)
			}
		})
	}
}

// The round's question counts what the round applies, and only that, as
// its apply's block and its close do: k7f2's round 1 leaves data/etl's 2
// changes to round 2.
func TestTheQuestionCountsWhatTheRoundApplies(t *testing.T) {
	t.Parallel()
	text := liveText(t, seamtest.K7F2(), 108)
	for _, want := range []string{"3 resources will be destroyed. Apply 39 changes across 23 units?", "✓ round 1 of 2 applied · 39 changes"} {
		if !strings.Contains(text, want) {
			t.Errorf("the run drew\n%s\nwant %q", text, want)
		}
	}
}

// A record written before summaries named the units their round applies
// asks as it always did, of every unit its round changes: k7f2's round 1,
// data/etl's changes and all.
func TestAnOldRecordsQuestionCountsEveryUnitItChanges(t *testing.T) {
	t.Parallel()
	v := flow.NewView(flow.Options{Zone: seamtest.Zone})
	for _, e := range seamtest.K7F2().Until(seamtest.K7F2Asking) {
		if s, ok := e.Event.(seam.Summary); ok {
			s.Applies = nil
			e.Event = s
		}
		v.Settle(e, flow.MostWidth)
	}
	if got, want := blockText(v, seamtest.K7F2Asking), "3 resources will be destroyed. Apply 41 changes across 24 units?"; !strings.Contains(got, want) {
		t.Errorf("an old record asks\n%s\nwant %q", got, want)
	}
}
