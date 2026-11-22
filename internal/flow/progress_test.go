package flow_test

import (
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/flow"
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

// The progress line's counts are the engine's, which has the final word:
// done, running, queued and no changes as its Progress has them, whatever
// the events settled so far say. Its estimate of what's left counts down
// from when it came, and is gone once it runs out.
func TestTheProgressLineIsTheEngines(t *testing.T) {
	t.Parallel()
	started := seamtest.At(14, 0, 0)
	at := started.Add(10 * time.Second)
	v := flow.NewView(flow.Options{Zone: seamtest.Zone, KeysUnread: true})
	v.Settle(seam.Entry{Time: started, Event: seamtest.K7F2Started()}, flow.MostWidth)
	v.Settle(seam.Entry{Time: at, Event: seam.Progress{
		Phase: seam.PhasePlan, Round: 1, Done: 3, Total: 40, Running: 2, Queued: 30, NoChanges: 5, Estimate: 50 * time.Second,
	}}, flow.MostWidth)
	tests := []struct {
		name  string
		now   time.Time
		shows []string
		hides []string
	}{
		{"as it came", at, []string{"3 of 40 planned", "2 planning", "30 queued", "5 no changes", "about 50s left"}, nil},
		{"20s on", at.Add(20 * time.Second), []string{"about 30s left"}, nil},
		{"run out", at.Add(50 * time.Second), []string{"3 of 40 planned"}, []string{"left"}},
	}
	for _, tt := range tests {
		got := blockText(v, tt.now)
		for _, want := range tt.shows {
			if !strings.Contains(got, want) {
				t.Errorf("%s, the block reads\n%s\nwant %q", tt.name, got, want)
			}
		}
		for _, gone := range tt.hides {
			if strings.Contains(got, gone) {
				t.Errorf("%s, the block reads\n%s\nwant no %q", tt.name, got, gone)
			}
		}
	}
}

// A unit's later word in the same round replaces its earlier one: a unit
// that planned with no changes, then failed, leaves the no-changes line,
// and its failure prints below as a correction.
func TestAUnitsLaterWordReplacesItsEarlier(t *testing.T) {
	t.Parallel()
	started := seamtest.At(14, 0, 0)
	run := seamtest.K7F2Started()
	u := run.Units[0]
	v := flow.NewView(flow.Options{Zone: seamtest.Zone, KeysUnread: true})
	v.Settle(seam.Entry{Time: started, Event: run}, flow.MostWidth)
	v.Settle(seam.Entry{Time: started.Add(time.Second), Event: seam.UnitStarted{Unit: u.Path, Phase: seam.PhasePlan, Round: 1}}, flow.MostWidth)
	v.Settle(seam.Entry{Time: started.Add(2 * time.Second), Event: seam.UnitPlanned{Unit: u.Path, Round: 1, Duration: time.Second}}, flow.MostWidth)
	if got := blockText(v, started.Add(2*time.Second)); !strings.Contains(got, "1 no changes") {
		t.Fatalf("planned with no changes, the block reads\n%s\nwant it among the no changes", got)
	}
	rows := v.Settle(seam.Entry{Time: started.Add(3 * time.Second), Event: seam.UnitFailed{
		Unit: u.Path, Phase: seam.PhasePlan, Round: 1, Duration: 2 * time.Second,
	}}, flow.MostWidth)
	if len(rows) == 0 || !strings.Contains(rows[0].Text(), "✗ "+u.Name) {
		t.Errorf("the failure settled %d rows, want its ✗ row below", len(rows))
	}
	if got := blockText(v, started.Add(3*time.Second)); strings.Contains(got, "no changes") {
		t.Errorf("failed after it planned, the block reads\n%s\nwant it out of the no changes", got)
	}
}

// A flag too long for its line keeps its resource's name: its unit, cut
// from its start, gives way first, then the address is cut from its start,
// so the end of the resource's name survives (design/terminal-ui.md, "The
// summary").
func TestALongFlagKeepsItsResourcesName(t *testing.T) {
	t.Parallel()
	run := seamtest.LongNamesSummarised()
	long := run.Entries[0].Event.(seam.RunStarted).Units[1].Path
	address := "aws_api_gateway_stage.production_v1_legacy_kept_for_the_partner_integration"
	v := flow.NewView(flow.Options{Zone: seamtest.Zone, KeysUnread: true})
	var rows []string
	for _, e := range run.Entries {
		if sum, ok := e.Event.(seam.Summary); ok {
			sum.Flags = []seam.Flag{{Level: seam.FlagLevelRed, Kind: seam.FlagKindDestroy, Address: address, Unit: long, HoldsData: true}}
			e.Event = sum
		}
		for _, r := range v.Settle(e, 73) {
			rows = append(rows, r.Text())
		}
	}
	for _, row := range rows {
		if !strings.Contains(row, "destroys ") {
			continue
		}
		if !strings.Contains(row, "partner_integration") || !strings.Contains(row, "…/api-gateway") || len([]rune(row)) > 72 {
			t.Errorf("the flag reads %q, want the resource's name whole and the unit's end, within 72 cells", row)
		}
		return
	}
	t.Errorf("no flag row among\n%s", strings.Join(rows, "\n"))
}
