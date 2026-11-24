package frametest_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/frametest"
)

func grid(t *testing.T, rows ...string) frametest.Grid {
	t.Helper()
	g, err := frametest.Parse(strings.Join(rows, "\n"))
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// columns is a sweep of a view whose rows lay out a heading, and a name
// and its value, in columns.
var columns = frametest.Sweep{Columns: [][]string{{"attribute", "before", "after"}, {"engine_version"}}}

// Each of the width sweep's checks, and a view in the flow judged at
// its most width (design/terminal-ui.md, "The width sweep").
func TestTheSweepsChecks(t *testing.T) {
	t.Parallel()
	full := strings.Repeat("x", 30)
	tests := []struct {
		name  string
		sweep frametest.Sweep
		rows  []string
		width int
		want  []string
	}{
		{"a name cut with room", frametest.Sweep{Names: []string{"data/warehouse"}}, []string{full, " data/ware…"}, 40, []string{frametest.CutWithRoom}},
		{"a name cut with no room", frametest.Sweep{Names: []string{"data/warehouse"}}, []string{full, strings.Repeat("y", 31) + " data/ware…"}, 42, nil},
		{"a name cut from its start with room", frametest.Sweep{Names: []string{"platform/endpoints"}}, []string{full, " ⠋ …/endpoints ◇"}, 40, []string{frametest.CutWithRoom}},
		{"a name cut from its start with no room", frametest.Sweep{Names: []string{"platform/endpoints"}}, []string{full, " ⠋ …/endpoints ◇ " + strings.Repeat("y", 21)}, 40, nil},
		{"a name cut to nothing beside blank", frametest.Sweep{Names: []string{"vpc"}}, []string{full, " ⠋ … ◇ ┃" + strings.Repeat(" ", 20) + "39s"}, 40, []string{frametest.CutWithRoom}},
		{"a list cut, no name", frametest.Sweep{Names: []string{"vpc"}}, []string{full, "     ~ lambda_function.pre_signup runtime, …"}, 60, nil},
		{"a fold with rows spare", frametest.Sweep{Fold: regexp.MustCompile(`▼ \d+ more`)}, []string{full, " ▼ 3 more", "", "", ""}, 40, []string{frametest.FoldWithRoom}},
		{"a fold at the foot", frametest.Sweep{Fold: regexp.MustCompile(`▼ \d+ more`)}, []string{full, "", "", " ▼ 3 more"}, 40, nil},
		{"nothing drawn", frametest.Sweep{Draws: func(rows []string) bool {
			return slices.ContainsFunc(rows, func(r string) bool { return strings.Contains(r, "database") })
		}},
			[]string{full, "", "", "", "", ""}, 40, []string{frametest.NothingDrawn}},
		{"a wasted third", frametest.Sweep{}, []string{strings.Repeat("x", 20) + strings.Repeat("─", 20)}, 40, []string{frametest.WastedThird}},
		{"judged at the flow's most width", frametest.Sweep{Most: 30}, []string{full}, 138, nil},
		{"columns apart", columns, []string{full, "│   attribute  before  after   │", "│ ~ engine_version  \"15\" → \"16\"", "│ ~ engine_version"}, 40, nil},
		{"a heading run into the next", columns, []string{full, "│   attributebefore  after"}, 40, []string{frametest.ColumnsMeet}},
		{"a heading cut by the next", columns, []string{full, "  attribute  befoafter"}, 40, []string{frametest.ColumnsMeet}},
		{"a name written over", columns, []string{full, "│ ~ engine_ver\"15\" → \"16\""}, 40, []string{frametest.ColumnsMeet}},
		{"a name a cell from its value", columns, []string{full, "    engine_version \"15\""}, 40, []string{frametest.ColumnsMeet}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, b := range tt.sweep.Check(grid(t, tt.rows...), tt.width) {
				got = append(got, b.Rule)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("Check() broke %q, want %q", got, tt.want)
			}
		})
	}
}

// A view in the flow has its cuts and its reach judged on every row it
// drew, scrolled away or not, and its folds on what's in sight.
func TestAViewInTheFlowIsJudgedWholeAndInSight(t *testing.T) {
	t.Parallel()
	full := strings.Repeat("x", 30)
	sweep := frametest.Sweep{Names: []string{"data/warehouse"}, Fold: regexp.MustCompile(`▼ \d+ more`)}
	whole := grid(t, " data/ware…", full, " ▼ 3 more", "", "", "")
	screen := grid(t, full, " ▼ 3 more")
	var got []string
	for _, b := range sweep.CheckView(whole, screen, 40) {
		got = append(got, b.Rule)
	}
	if want := []string{frametest.CutWithRoom}; !slices.Equal(got, want) {
		t.Errorf("CheckView() broke %q, want %q: the cut scrolled away found, and no fold where the screen has no rows spare", got, want)
	}
}
