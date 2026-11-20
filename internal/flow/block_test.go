package flow_test

import (
	"regexp"
	"slices"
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
// units folded, then the rollups joined into one line, which gives the
// rows it frees back to running units (design/terminal-ui.md, "Its
// height"). The short-* frames hold the first three steps; no frame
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
		{"a running unit given back a row the join freed", 7, []string{" ⠋ api/database", " ⠋ 3 more running", " ○ 9 queued · ↻ 1 for round 2"}, nil},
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

// runningView is a view of an apply of units named names, each started at
// began, laid out at width.
func runningView(t *testing.T, width int, began time.Time, names ...string) *flow.View {
	t.Helper()
	v := flow.NewView(flow.Options{Zone: seamtest.Zone})
	var units []seam.Unit
	for _, n := range names {
		p, err := unit.ParsePath("acme-staging/staging/" + n)
		if err != nil {
			t.Fatal(err)
		}
		units = append(units, seam.Unit{Path: p, Name: n})
	}
	events := []seam.Event{seam.RunStarted{Verb: config.VerbApply, Target: units[0].Path, Tier: "staging",
		Levels: seam.TierLevels{Apply: config.LevelAllow}, Units: units, Count: len(units)}}
	for _, u := range units {
		events = append(events, seam.UnitStarted{Unit: u.Path, Phase: seam.PhaseApply, Round: 1})
	}
	for _, ev := range events {
		v.Settle(seam.Entry{Time: began, Event: ev}, width)
	}
	return v
}

// A running unit's name is cut from the start, keeping its end, only where
// it would reach its mark: the longest name reaches the column ◆ and ◇
// take, so it's cut once a mark is set there; a shorter one is whole
// (design/terminal-ui.md, "Running units").
func TestARunningUnitsNameIsCutOnlyWhereItWouldReachItsMark(t *testing.T) {
	t.Parallel()
	began := seamtest.At(14, 0, 0)
	v := runningView(t, 108, began, "platform/endpoints", "api/db")
	tests := []struct {
		name  string
		after time.Duration
		want  string
	}{
		{"no mark", 5 * time.Second, " ⠋ platform/endpoints ┃"},
		{"quiet", 40 * time.Second, " ⠋ …/endpoints      ◇ ┃"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rows := texts(v.Block(flow.Screen{Width: 108, Height: 40}, flow.Tick{Now: began.Add(tt.after)}))
			if !hasRow(rows, tt.want) || !hasRow(rows, " ⠋ api/db ") {
				t.Errorf("the block reads\n%s\nwant a row starting %q, and api/db whole", strings.Join(rows, "\n"), tt.want)
			}
		})
	}
}

// Below 70 columns a running unit's output goes on the line under it; a
// unit that has said nothing yet has no such line.
func TestANarrowRunningUnitWithNoOutputTakesOneRow(t *testing.T) {
	t.Parallel()
	began := seamtest.At(14, 0, 0)
	v := runningView(t, 52, began, "platform/endpoints", "platform/vpc")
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

// A name longer than its row has room for is cut to the name column, which
// stops short of the counts, the changes and the time; no row of the view
// reaches past its width (design/terminal-ui.md, "What's cut").
func TestALongNameIsCutToItsColumn(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("services/", 8) + "api-gateway"
	for _, w := range []int{52, 73, 108, 138} {
		v := runningView(t, w, seamtest.At(14, 0, 0), long, "api/db")
		limit := min(w, flow.MostWidth) - 1
		for _, r := range v.Block(flow.Screen{Width: w, Height: 40}, flow.Tick{Now: seamtest.At(14, 0, 5)}) {
			if r.Width() > limit {
				t.Errorf("at %d a block row is %d wide, past %d: %q", w, r.Width(), limit, r.Text())
			}
		}
	}
}

// Where stdin is no terminal, no key is read, so the block draws no key
// line, nor the blank row above it.
func TestTheBlockDrawsNoKeyLineWhereNoKeyIsRead(t *testing.T) {
	t.Parallel()
	v := flow.NewView(flow.Options{Zone: seamtest.Zone, KeysUnread: true})
	for _, e := range seamtest.K7F2().Until(seamtest.K7F2Applying) {
		v.Settle(e, 108)
	}
	rows := texts(v.Block(flow.Screen{Width: 108, Height: 40}, flow.Tick{Now: seamtest.K7F2Applying}))
	joined := strings.Join(rows, "\n")
	if strings.Contains(joined, "ctrl-c") || strings.Contains(joined, "l log") || rows[len(rows)-1] == "" {
		t.Errorf("the block reads\n%s\nwant no key line, and no blank row at its foot", joined)
	}
}

// Names, targets, regions and addresses reach the terminal as text alone:
// an escape sequence in one is removed whole, and no control character is
// written.
func TestWhatARunNamesIsDrawnAsTextAlone(t *testing.T) {
	t.Parallel()
	vpc, err := unit.ParsePath("acme-staging/staging/platform/vpc")
	if err != nil {
		t.Fatal(err)
	}
	const evil = "\x1b]0;pwned\x07\x1b[2J\u009b31m\r"
	began := seamtest.At(14, 0, 0)
	v := flow.NewView(flow.Options{Zone: seamtest.Zone, Target: func(unit.Path) string { return "acme/" + evil }})
	var settled []ink.Row
	for _, ev := range []seam.Event{
		seam.RunStarted{Code: "k7f2", Verb: config.VerbApply, Target: vpc, Tier: "staging", Region: "eu" + evil,
			Levels: seam.TierLevels{Apply: config.LevelAllow}, Units: []seam.Unit{{Path: vpc, Name: "platform/vpc" + evil}}, Count: 1},
		seam.ApplyStarted{Round: 1},
		seam.UnitStarted{Unit: vpc, Phase: seam.PhaseApply, Round: 1},
		seam.UnitFailed{Unit: vpc, Phase: seam.PhaseApply, Round: 1, Planned: 1,
			NotApplied: []seam.Change{{Kind: seam.ChangeKindAdd, Address: "aws_vpc.main" + evil}}},
	} {
		settled = append(settled, v.Settle(seam.Entry{Time: began, Event: ev}, 108)...)
	}
	for i := range settled {
		text := settled[i].Encode(ink.None)
		if strings.ContainsFunc(text, func(r rune) bool { return r < ' ' || r == 0x7f || r >= 0x80 && r <= 0x9f }) ||
			strings.Contains(text, "pwned") || strings.Contains(text, "[2J") {
			t.Errorf("a row writes an escape, or what's left of one: %q", text)
		}
	}
}

// wholeLabel is the queued rollup's row, its label whole, the names past
// it or on the row below.
var wholeLabel = regexp.MustCompile(`^ ○ 2 queued( {2,}dns|$)`)

// The name column is never narrower than 16 cells, so a short name never
// reaches its mark and is never cut, and a rollup's names start past its
// label, at every width.
func TestShortNamesAreNeverCut(t *testing.T) {
	t.Parallel()
	run := seamtest.ShortNames()
	for w := flow.LeastWidth; w <= flow.MostWidth+20; w++ {
		v := flow.NewView(flow.Options{Zone: seamtest.Zone})
		for _, e := range run.Until(seamtest.ShortNamesRunning) {
			v.Settle(e, w)
		}
		rows := texts(v.Block(flow.Screen{Width: w, Height: 40}, flow.Tick{Now: seamtest.ShortNamesRunning}))
		for _, want := range []string{" ⠋ vpc ", " ⠋ db ", " ○ 2 queued"} {
			if !hasRow(rows, want) {
				t.Errorf("at %d the block reads\n%s\nwant a row starting %q", w, strings.Join(rows, "\n"), want)
			}
		}
		if !slices.ContainsFunc(rows, wholeLabel.MatchString) {
			t.Errorf("at %d the block reads\n%s\nwant the queued rollup's label whole, its names past it", w, strings.Join(rows, "\n"))
		}
	}
}

// A run's target too long for the header is cut from the start, keeping
// its end, short of the run's code.
func TestALongTargetIsCutInTheHeader(t *testing.T) {
	t.Parallel()
	long, err := unit.ParsePath("acme-staging/staging/" + strings.Repeat("services/", 12) + "api-gateway")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []int{52, 73, 108, 138} {
		v := flow.NewView(flow.Options{Zone: seamtest.Zone})
		rows := v.Settle(seam.Entry{Time: seamtest.At(15, 0, 0), Event: seam.RunStarted{Code: "l9n2", Verb: config.VerbApply, Target: long,
			Tier: "staging", Units: []seam.Unit{{Path: long, Name: "api-gateway"}}, Count: 1}}, w)
		header := rows[0].Text()
		if !strings.Contains(header, "apply …/") || !strings.Contains(header, "/api-gateway") || !strings.HasSuffix(header, "l9n2") || rows[0].Width() > min(w, flow.MostWidth)-1 {
			t.Errorf("at %d the header reads %q, want the target cut from its start, and the code", w, header)
		}
	}
}
