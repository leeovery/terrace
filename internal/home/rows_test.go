package home_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/home"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/screen/screentest"
)

// drawn is the text of home over w at size, after keys.
func drawn(t *testing.T, w home.World, size screen.Size, keys ...string) []string {
	t.Helper()
	got, err := screentest.Capture(t.Context(), home.New(nil, w), screentest.Fixture{Size: size, Now: at1410, Keys: keys}, nordfox)
	if err != nil {
		t.Fatal(err)
	}
	g, err := frametest.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	return g.Text()
}

// has reports whether a line of lines holds part.
func has(lines []string, part string) bool {
	return slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, part) })
}

// Short of rows, home keeps its keys on the last row, the logins, and the
// cursor's row in sight; recent runs show only where two of them fit, the
// rest counted.
func TestShortOfRowsHomeKeepsWhatItsFor(t *testing.T) {
	t.Parallel()
	for rows := 53; rows >= 12; rows-- {
		lines := drawn(t, homeWorld(), screen.Size{Cols: 173, Rows: rows}, toDatabase...)
		switch {
		case !strings.Contains(lines[len(lines)-1], "q quit"):
			t.Errorf("at 173x%d the last row reads %q, want the keys", rows, lines[len(lines)-1])
		case !has(lines, "acme-shared"):
			t.Errorf("at 173x%d home reads\n%s\nwant the logins", rows, strings.Join(lines, "\n"))
		case !has(lines, "▌  database"):
			t.Errorf("at 173x%d home reads\n%s\nwant the cursor's row", rows, strings.Join(lines, "\n"))
		}
		recent := slices.IndexFunc(lines, func(l string) bool { return strings.TrimSpace(l) == "recent runs" })
		if recent < 0 {
			continue
		}
		if !strings.Contains(lines[recent+1], "f9t1") || !strings.Contains(lines[recent+2], "u3k9") {
			t.Errorf("at 173x%d recent runs read\n%s\nwant two runs at least", rows, strings.Join(lines[recent:], "\n"))
		}
		if shown := runsAfter(lines[recent+1:]); shown < len(earlierCodes) && !has(lines[recent:], "▼ "+strconv.Itoa(len(earlierCodes)-shown)+" more") {
			t.Errorf("at 173x%d recent runs show %d of %d, and don't count the rest", rows, shown, len(earlierCodes))
		}
	}
}

// Before discovery has found a unit, and in a repo with none, home draws
// its head, the logins and the keys, and every key but those that leave
// moves nothing; the search matches nothing.
func TestHomeWithNoUnitsDrawsItsFrame(t *testing.T) {
	t.Parallel()
	opening := home.World{Repo: "~/infra", Finding: true, Logins: logins(), Zone: homeWorld().Zone}
	empty := opening
	empty.Finding = false
	tests := []struct {
		name  string
		world home.World
		want  string
	}{
		{"discovery still finding", opening, "⠋ finding units"},
		{"no units", empty, "0 units"},
	}
	for _, tt := range tests {
		for _, size := range sweepSizes {
			lines := drawn(t, tt.world, size, "↓", "←", "→", "⏎", "s", "w", "p", "a", "/", "x", "esc")
			if !strings.Contains(lines[0], tt.want) || !strings.Contains(lines[len(lines)-1], "q quit") || !has(lines, "acme-shared") {
				t.Errorf("%s at %dx%d home reads\n%s\nwant %q in the header, the logins and the keys",
					tt.name, size.Cols, size.Rows, strings.Join(lines, "\n"), tt.want)
			}
		}
	}
}

// earlierCodes are the frames' recent runs, newest first.
var earlierCodes = []string{"f9t1", "u3k9", "h3w8", "w2j5", "d8x3", "n4p8", "c6y0", "g2l8", "e5b3", "j4s7", "x2w6"}

// runsAfter is how many of lines, from the first, are recent runs' rows.
func runsAfter(lines []string) int {
	n := 0
	for n < len(lines) && n < len(earlierCodes) && strings.Contains(lines[n], earlierCodes[n]) {
		n++
	}
	return n
}
