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

// k7f2At is k7f2's view at at, every event to then taken at width.
func k7f2At(t *testing.T, at time.Time, width int) *flow.View {
	t.Helper()
	v := flow.NewView(flow.Options{Zone: seamtest.Zone})
	for _, e := range seamtest.K7F2().Until(at) {
		v.Settle(e, width)
	}
	return v
}

// k7f2Applying is k7f2's view 6m 41s into its apply, every row settled.
func k7f2Applying(t *testing.T) *flow.View {
	t.Helper()
	return k7f2At(t, seamtest.K7F2Applying, 73)
}

// gives is a step of a block giving way: a terminal's height, the rows the
// block has, and those it hasn't.
type gives struct {
	name   string
	height int
	has    []string
	hasnt  []string
}

// giving is a view's block giving way: the view, drawn width wide at at,
// and the rows it ends on.
type giving struct {
	view  func() *flow.View
	width int
	at    time.Time
	foot  []string
}

// check holds the block drawn at each step's height to it: never taller
// than the terminal less one row, 24 rows where it gives none, its foot
// kept.
func (g giving) check(t *testing.T, steps []gives) {
	t.Helper()
	width, at, foot := g.width, g.at, g.foot
	for _, tt := range steps {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rows := texts(g.view().Block(flow.Screen{Width: width, Height: tt.height}, flow.Tick{Now: at}))
			limit := tt.height - 1
			if tt.height == 0 {
				limit = 24
			}
			text := strings.Join(rows, "\n")
			if len(rows) > limit {
				t.Errorf("the block takes %d rows, want %d at most:\n%s", len(rows), limit, text)
			}
			if len(rows) < len(foot) || strings.Join(rows[len(rows)-len(foot):], "\n") != strings.Join(foot, "\n") {
				t.Errorf("the block reads\n%s\nwant it to end on %q", text, foot)
			}
			for _, want := range tt.has {
				if !hasRow(rows, want) {
					t.Errorf("the block reads\n%s\nwant a row starting %q", text, want)
				}
			}
			for _, unwanted := range tt.hasnt {
				if hasRow(rows, unwanted) {
					t.Errorf("the block reads\n%s\nwant no row starting %q", text, unwanted)
				}
			}
		})
	}
}

// Short of rows, an apply's block gives way in order, what the apply does
// and its key line kept: the blank row above them, then the rows that say
// least, folded into one line that counts them by where they stand, the
// failed and the busy kept longest (design/terminal-ui.md, "Its height").
func TestAnApplysBlockGivesWayInOrder(t *testing.T) {
	t.Parallel()
	foot := []string{" ⠋ applying across 23 units…", " ctrl-c detach or cancel"}
	giving{func() *flow.View { return k7f2Applying(t) }, 73, seamtest.K7F2Applying, foot}.check(t, []gives{
		{"room for all", 27, []string{" ✓ platform/ecr", " · ops/alarms", ""}, []string{" · 1 more"}},
		{"the blank row above the keys gone", 26, []string{" ✓ platform/ecr", " · ops/alarms"}, []string{""}},
		{"the rows that say least folded", 14, []string{" ⠋ ops/iam", " ⠋ web/cdn", " · 13 more units · 4 applied · 9 queued"}, []string{" · ops/alarms"}},
		{"the busy kept longest", 6, []string{" ⠋ ops/iam", " ⠋ api/database", " · 21 more"}, []string{" ✓ platform/ecr"}},
		{"a terminal that gives no height, capped at 24", 0, []string{" ⠋ web/cdn", " · 3 more units · 3 queued"}, nil},
	})
}

// Short of rows, a plan's block gives the blank row above what it's doing
// first, then the blank row under the run's title, then folds its rows;
// its title, what it's doing and its key line are kept.
func TestAPlansBlockGivesWayInOrder(t *testing.T) {
	t.Parallel()
	title := " terrace  apply acme-prod/production"
	unchanged := " – no changes in 15 units  platform/vpc, platform/kms, platform/logs, platform/dns, ops/budgets, auth/secr…"
	doing := []string{" ⠋ planning 40 units…", " ctrl-c detach or cancel"}
	view := func() *flow.View { return k7f2At(t, seamtest.K7F2Planning, 108) }
	giving{view, 108, seamtest.K7F2Planning, append([]string{unchanged, ""}, doing...)}.check(t, []gives{
		{"room for all", 33, []string{title, " ◆ platform/ecr", " · ops/dashboards"}, nil},
	})
	giving{view, 108, seamtest.K7F2Planning, append([]string{unchanged}, doing...)}.check(t, []gives{
		{"the blank row above what it's doing gone", 32, []string{title, " ◆ platform/ecr", " · ops/dashboards", ""}, nil},
		{"the blank row under the title gone", 31, []string{title, " ◆ platform/ecr", " · ops/dashboards"}, []string{""}},
		{"the rows folded", 12, []string{title, " ⠋ api/service", " ⠋ web/cdn", " · 20 more units · 13 planned · 1 waiting · 6 queued"}, []string{" · ops/dashboards"}},
	})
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

// runningView is a view of an apply of units named names, the first n
// started at began, laid out at width.
func runningView(t *testing.T, width int, began time.Time, n int, names ...string) *flow.View {
	t.Helper()
	v := flow.NewView(flow.Options{Zone: seamtest.Zone})
	var units []seam.Unit
	for _, name := range names {
		p, err := unit.ParsePath("acme-staging/staging/" + name)
		if err != nil {
			t.Fatal(err)
		}
		units = append(units, seam.Unit{Path: p, Name: name})
	}
	events := []seam.Event{seam.RunStarted{Code: "s4n8", Verb: config.VerbApply, Target: units[0].Path, Tier: "staging",
		Levels: seam.TierLevels{Apply: config.LevelAllow}, Units: units, Count: len(units)}}
	for _, u := range units[:n] {
		events = append(events, seam.UnitStarted{Unit: u.Path, Phase: seam.PhaseApply, Round: 1})
	}
	for _, ev := range events {
		v.Settle(seam.Entry{Time: began, Event: ev}, width)
	}
	return v
}

// Decision 70.1: until Terragrunt starts its first unit, every unit reads
// starting OpenTofu, its spinner turning; once it has, a unit not yet
// started reads queued.
func TestUnitsStartingOpenTofuQueueOnceTheFirstStarts(t *testing.T) {
	t.Parallel()
	began := seamtest.At(14, 0, 0)
	tests := []struct {
		name    string
		started int
		want    []string
	}{
		{"none started", 0, []string{" ⠋ platform/vpc  starting OpenTofu", " ⠋ api/db        starting OpenTofu"}},
		{"the first started", 1, []string{" ⠋ platform/vpc  applying", " · api/db        queued"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			v := runningView(t, 108, began, tt.started, "platform/vpc", "api/db")
			rows := texts(v.Block(flow.Screen{Width: 108, Height: 40}, flow.Tick{Now: began.Add(3 * time.Second)}))
			for _, want := range tt.want {
				if !hasRow(rows, want) {
					t.Errorf("the block reads\n%s\nwant a row starting %q", strings.Join(rows, "\n"), want)
				}
			}
		})
	}
}

// A name longer than its row has room for is cut from its start, keeping
// its end, once OpenTofu's latest line has given way: its status and its
// clock stay, and no row of the view reaches past its width
// (design/terminal-ui.md, "What's cut").
func TestALongNameIsCutOnlyOnceTheLatestLineHasGivenWay(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("services/", 8) + "api-gateway"
	p, err := unit.ParsePath("acme-staging/staging/" + long)
	if err != nil {
		t.Fatal(err)
	}
	began := seamtest.At(14, 0, 0)
	tests := []struct {
		width      int
		cut, aside bool
	}{
		{52, true, false},
		{73, true, false},
		{108, false, false},
		{138, false, true},
	}
	for _, tt := range tests {
		v := runningView(t, tt.width, began, 2, long, "api/db")
		v.Settle(seam.Entry{Time: began, Event: seam.UnitOutput{Unit: p, Line: "aws_api_gateway_rest_api.main: Modifying..."}}, tt.width)
		limit := min(tt.width, flow.MostWidth) - 1
		rows := v.Block(flow.Screen{Width: tt.width, Height: 40}, flow.Tick{Now: began.Add(5 * time.Second)})
		for _, r := range rows {
			if r.Width() > limit {
				t.Errorf("at %d a block row is %d wide, past %d: %q", tt.width, r.Width(), limit, r.Text())
			}
		}
		row := texts(rows)[3]
		cut, aside := strings.HasPrefix(row, " ⠋ …/"), strings.Contains(row, "aws_api_gateway")
		if cut != tt.cut || aside != tt.aside || !strings.Contains(row, "/api-gateway  applying") || !strings.HasSuffix(row, "5s") {
			t.Errorf("at %d the long unit's row reads %q, want the name cut: %t, the latest line: %t, its status and clock whole",
				tt.width, row, tt.cut, tt.aside)
		}
	}
}

// Where stdin is no terminal, no key is read, so the block draws no key
// line.
func TestTheBlockDrawsNoKeyLineWhereNoKeyIsRead(t *testing.T) {
	t.Parallel()
	v := flow.NewView(flow.Options{Zone: seamtest.Zone, KeysUnread: true})
	for _, e := range seamtest.K7F2().Until(seamtest.K7F2Applying) {
		v.Settle(e, 108)
	}
	rows := texts(v.Block(flow.Screen{Width: 108, Height: 40}, flow.Tick{Now: seamtest.K7F2Applying}))
	joined := strings.Join(rows, "\n")
	if strings.Contains(joined, "ctrl-c") || rows[len(rows)-1] == "" {
		t.Errorf("the block reads\n%s\nwant no key line, and no blank row at its foot", joined)
	}
}

// Names, targets, regions, addresses and OpenTofu's own lines reach the
// terminal as text alone: an escape sequence in one is removed whole, and
// no control character is written.
func TestWhatARunNamesIsDrawnAsTextAlone(t *testing.T) {
	t.Parallel()
	vpc, err := unit.ParsePath("acme-staging/staging/platform/vpc")
	if err != nil {
		t.Fatal(err)
	}
	const evil = "\x1b]0;pwned\x07\x1b[2J\u009b31m\r"
	began := seamtest.At(14, 0, 0)
	v := flow.NewView(flow.Options{Zone: seamtest.Zone, Target: func(unit.Path) string { return "acme/" + evil }})
	var drawn []ink.Row
	for _, ev := range []seam.Event{
		seam.RunStarted{Code: "k7f2", Verb: config.VerbApply, Target: vpc, Tier: "staging", Region: "eu" + evil,
			Levels: seam.TierLevels{Apply: config.LevelAllow}, Units: []seam.Unit{{Path: vpc, Name: "platform/vpc" + evil}}, Count: 1},
		seam.ApplyStarted{Round: 1},
		seam.UnitStarted{Unit: vpc, Phase: seam.PhaseApply, Round: 1},
		seam.UnitOutput{Unit: vpc, Line: "aws_vpc.main: Creating..." + evil},
		seam.UnitFailed{Unit: vpc, Phase: seam.PhaseApply, Round: 1, Planned: 1,
			NotApplied: []seam.Change{{Kind: seam.ChangeKindAdd, Address: "aws_vpc.main" + evil}}, Diagnostic: []string{"Error: " + evil}},
		seam.RunFinished{End: seam.StateFailed, Round: 1, Rounds: 1},
	} {
		e := seam.Entry{Time: began, Event: ev}
		drawn = append(drawn, v.Block(flow.Screen{Width: 108, Height: 40}, flow.Tick{Now: began})...)
		drawn = append(drawn, v.Settle(e, 108)...)
	}
	for i := range drawn {
		text := drawn[i].Encode(ink.None)
		if strings.ContainsFunc(text, func(r rune) bool { return r < ' ' || r == 0x7f || r >= 0x80 && r <= 0x9f }) ||
			strings.Contains(text, "pwned") || strings.Contains(text, "[2J") {
			t.Errorf("a row writes an escape, or what's left of one: %q", text)
		}
	}
}

// The names column is never narrower than 16 cells, so a short name is
// never cut, and each unit has a row of its own where there's room, at
// every width.
func TestShortNamesAreNeverCut(t *testing.T) {
	t.Parallel()
	run := seamtest.ShortNames()
	for w := flow.LeastWidth; w <= flow.MostWidth+20; w++ {
		v := flow.NewView(flow.Options{Zone: seamtest.Zone})
		for _, e := range run.Until(seamtest.ShortNamesRunning) {
			v.Settle(e, w)
		}
		rows := texts(v.Block(flow.Screen{Width: w, Height: 40}, flow.Tick{Now: seamtest.ShortNamesRunning}))
		for _, want := range []string{" ⠋ vpc ", " ⠋ db ", " · dns ", " · kms "} {
			if !hasRow(rows, want) {
				t.Errorf("at %d the block reads\n%s\nwant a row starting %q", w, strings.Join(rows, "\n"), want)
			}
		}
	}
}

// A run's target too long for the title is cut from the start, keeping
// its end, short of the run's code.
func TestALongTargetIsCutInTheTitle(t *testing.T) {
	t.Parallel()
	long, err := unit.ParsePath("acme-staging/staging/" + strings.Repeat("services/", 12) + "api-gateway")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []int{52, 73, 108, 138} {
		v := flow.NewView(flow.Options{Zone: seamtest.Zone})
		v.Settle(seam.Entry{Time: seamtest.At(15, 0, 0), Event: seam.RunStarted{Code: "l9n2", Verb: config.VerbApply, Target: long,
			Tier: "staging", Units: []seam.Unit{{Path: long, Name: "api-gateway"}}, Count: 1}}, w)
		rows := v.Block(flow.Screen{Width: w, Height: 40}, flow.Tick{Now: seamtest.At(15, 0, 1)})
		title := rows[0].Text()
		if !strings.Contains(title, "apply …/") || !strings.Contains(title, "/api-gateway") || !strings.HasSuffix(title, "l9n2") || rows[0].Width() > min(w, flow.MostWidth)-1 {
			t.Errorf("at %d the title reads %q, want the target cut from its start, and the code", w, title)
		}
	}
}
