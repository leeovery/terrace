package flow_test

import (
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
	"github.com/leeovery/terrace/internal/unit"
)

func texts(rows []ink.Row) []string {
	out := make([]string, len(rows))
	for i := range rows {
		out[i] = rows[i].Text()
	}
	return out
}

// k7f2Applying is k7f2's view 6m 41s into its apply, every row settled.
func k7f2Applying(t *testing.T) *flow.View {
	t.Helper()
	v := flow.NewView(flow.Options{Zone: seamtest.Zone})
	for _, e := range seamtest.K7F2().Until(seamtest.K7F2Applying) {
		v.Settle(e, 73)
	}
	return v
}

// The block is never taller than the terminal less one row, 24 rows where
// it gives none; short of rows it gives way in order, the progress line
// and the key line kept: the blank row above the keys, then the running
// units folded, then the rollups joined into one line (design/terminal-ui.md,
// "Its height"). The short-* frames hold the first three steps; no frame
// reaches the fourth.
func TestTheBlockGivesWayInOrder(t *testing.T) {
	t.Parallel()
	const keys = " ctrl-c detach or cancel   l log   s show"
	tests := []struct {
		name   string
		height int
		has    []string
		hasnt  []string
	}{
		{"a terminal that gives no height, capped at 24", 0, []string{" ⠋ ops/iam", " ○ 9 queued", " ↻ data/etl", ""}, nil},
		{"room for all", 14, []string{" ⠋ ops/iam", " ○ 9 queued", " ↻ data/etl", ""}, nil},
		{"the blank row above the keys gone", 11, []string{" ⠋ ops/iam", " ○ 9 queued"}, []string{""}},
		{"the running units folded", 9, []string{" ⠋ 3 more running", " ○ 9 queued"}, []string{" ⠋ ops/iam", ""}},
		{"the rollups joined", 6, []string{" ○ 9 queued · ↻ 1 for round 2"}, []string{" ↻ data/etl"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rows := texts(k7f2Applying(t).Block(flow.Screen{Width: 73, Height: tt.height}, flow.Tick{Now: seamtest.K7F2Applying}))
			limit := tt.height - 1
			if tt.height == 0 {
				limit = 24
			}
			if len(rows) > limit {
				t.Errorf("the block takes %d rows, want %d at most", len(rows), limit)
			}
			if len(rows) == 0 || !strings.HasPrefix(rows[0], " 10 of 24 applied") && !strings.HasPrefix(rows[1], " 10 of 24 applied") || rows[len(rows)-1] != keys {
				t.Errorf("the block reads\n%s\nwant the progress line kept at its top and the key line at its foot", strings.Join(rows, "\n"))
			}
			body := rows[1 : len(rows)-1]
			for _, want := range tt.has {
				if !hasRow(body, want) {
					t.Errorf("the block reads\n%s\nwant a row starting %q", strings.Join(rows, "\n"), want)
				}
			}
			for _, unwanted := range tt.hasnt {
				if hasRow(body, unwanted) {
					t.Errorf("the block reads\n%s\nwant no row starting %q", strings.Join(rows, "\n"), unwanted)
				}
			}
		})
	}
}

// hasRow reports whether a row of rows starts with prefix, or, for an
// empty prefix, whether a row is blank.
func hasRow(rows []string, prefix string) bool {
	for _, r := range rows {
		if prefix == "" && r == "" || prefix != "" && strings.HasPrefix(r, prefix) {
			return true
		}
	}
	return false
}

// A running unit's name is cut only where its mark needs the room: the
// longest name reaches the column ◆ and ◇ take.
func TestARunningUnitsNameIsCutOnlyForItsMark(t *testing.T) {
	t.Parallel()
	vpc, err := unit.ParsePath("acme-staging/staging/platform/vpc")
	if err != nil {
		t.Fatal(err)
	}
	began := seamtest.At(14, 0, 0)
	v := flow.NewView(flow.Options{Zone: seamtest.Zone})
	for _, ev := range []seam.Event{
		seam.RunStarted{Verb: config.VerbApply, Target: vpc, Tier: "staging", Levels: seam.TierLevels{Apply: config.LevelAllow},
			Units: []seam.Unit{{Path: vpc, Name: "platform/vpc"}}, Count: 1},
		seam.UnitStarted{Unit: vpc, Phase: seam.PhaseApply, Round: 1},
	} {
		v.Settle(seam.Entry{Time: began, Event: ev}, 108)
	}
	tests := []struct {
		name  string
		after time.Duration
		want  string
	}{
		{"no mark", 5 * time.Second, " ⠋ platform/vpc ┃"},
		{"quiet", 40 * time.Second, " ⠋ …/vpc      ◇ ┃"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows := texts(v.Block(flow.Screen{Width: 108, Height: 40}, flow.Tick{Now: began.Add(tt.after)}))
			if !hasRow(rows, tt.want) {
				t.Errorf("the block reads\n%s\nwant a row starting %q", strings.Join(rows, "\n"), tt.want)
			}
		})
	}
}

// Below 70 columns a running unit's output goes on the line under it; a
// unit that has said nothing yet has no such line.
func TestANarrowRunningUnitWithNoOutputTakesOneRow(t *testing.T) {
	t.Parallel()
	vpc, err := unit.ParsePath("acme-staging/staging/platform/vpc")
	if err != nil {
		t.Fatal(err)
	}
	began := seamtest.At(14, 0, 0)
	v := flow.NewView(flow.Options{Zone: seamtest.Zone})
	for _, ev := range []seam.Event{
		seam.RunStarted{Verb: config.VerbApply, Target: vpc, Tier: "staging", Levels: seam.TierLevels{Apply: config.LevelAllow},
			Units: []seam.Unit{{Path: vpc, Name: "platform/vpc"}}, Count: 1},
		seam.UnitStarted{Unit: vpc, Phase: seam.PhaseApply, Round: 1},
	} {
		v.Settle(seam.Entry{Time: began, Event: ev}, 52)
	}
	rows := texts(v.Block(flow.Screen{Width: 52, Height: 40}, flow.Tick{Now: began.Add(time.Second)}))
	for i, r := range rows {
		if strings.HasPrefix(r, " ⠋ platform/vpc") && i+1 < len(rows) && strings.TrimSpace(rows[i+1]) == "┃" {
			t.Errorf("the block reads\n%s\nwant no empty output line under the unit", strings.Join(rows, "\n"))
		}
	}
	if !hasRow(rows, " ⠋ platform/vpc") {
		t.Errorf("the block reads\n%s\nwant the running unit", strings.Join(rows, "\n"))
	}
}
