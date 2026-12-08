package home_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rivo/uniseg"

	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/home"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/screen/screentest"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// framesDir holds home's golden frames, copied from design/paper/round3's
// frames: `go test ./internal/home -run Frames -update` writes them again
// from what the tests draw.
const framesDir = "testdata/frames"

// The frames' terminals' backgrounds, Nordfox and Dayfox, and the looks
// they're drawn in: 24-bit, in the shade of each, with the cursor's band.
var (
	nordfoxBG = ink.RGB{R: 0x2E, G: 0x34, B: 0x40}
	dayfoxBG  = ink.RGB{R: 0xF6, G: 0xF2, B: 0xEE}
	nordfox   = ink.Palette{Depth: ink.DepthTrue, Shade: ink.ShadeDark}.WithBand(nordfoxBG)
	dayfox    = ink.Palette{Depth: ink.DepthTrue, Shade: ink.ShadeLight}.WithBand(dayfoxBG)
)

// sizes are the full-screen views' sizes (design/terminal-ui.md, "Frame
// names").
var sizes = []screen.Size{{Cols: 52, Rows: 30}, {Cols: 73, Rows: 36}, {Cols: 108, Rows: 24}, {Cols: 138, Rows: 15}, {Cols: 173, Rows: 53}}

// toDatabase are the keys from where home opens to the frames' cursor:
// out to the folders, down to api, and into its units, database first.
var toDatabase = []string{"←", "↓", "→"}

// fixture is a frame's world, the moment it's drawn at, and the keys that
// reach it.
type fixture struct {
	world func() home.World
	now   time.Time
	keys  []string
}

// fixtures are the frames' fixtures, by their stem.
var fixtures = map[string]fixture{
	"home":          {homeWorld, at1410, toDatabase},
	"home-idle":     {idleWorld, at1431, toDatabase},
	"home-finding":  {findingWorld, at1410, toDatabase},
	"home-checking": {checkingWorld, at1410, toDatabase},
	"home-signed":   {signedWorld, at1410, toDatabase},
	"search":        {homeWorld, at1410, append(append([]string{}, toDatabase...), "/", "d", "a", "t", "a", "b")},
}

// captured is the frame stem's fixture draws at size, in pal.
func captured(t *testing.T, stem string, size screen.Size, pal ink.Palette) string {
	t.Helper()
	f := fixtures[stem]
	h := home.New(nil, f.world())
	got, err := screentest.Capture(t.Context(), h, screentest.Fixture{Size: size, Now: f.now, Keys: f.keys}, pal)
	if err != nil {
		t.Fatalf("%s at %dx%d: %v", stem, size.Cols, size.Rows, err)
	}
	return got
}

// The findings home's frames disagree with what draws them by.
const (
	// etlNamed is listview's finding, in the recent runs at 173 columns.
	etlNamed = `the frame names d8x3's failed unit "data/etl", its path from acme-staging/staging, where the engine names it from d8x3's target, acme-staging/staging/data, "etl"`
	// foundLater is the unit under the cursor while discovery runs.
	foundLater = `the frame names ops/alarms as needing api/database before discovery has found ops/alarms, as the frame's own 25 units of acme-prod/production leave it out`
	// searchKeyed is the search's key line (decision 76).
	searchKeyed = `the frame's key line offers the columns' keys, q, s, w, p and a among them, which type into the query in the search: its key line names only the keys that work there (decision 76)`
	// keptUncounted is what home shows while discovery runs (decision 76).
	keptUncounted = `the frame counts the units found "so far" and marks the folders still being read, where Terragrunt's discovery returns its units whole: home shows those the last discovery kept, its header saying only "⠋ finding units" (decision 76)`
	// approvalAsked is the waiting run's state (decision 86).
	approvalAsked = `the frame's waiting run waits for "your click and sign-in", where it waits for "your approval, then your delete sign-in" (decision 86)`
)

// disagreeing are home's frames known to disagree with what draws them:
// each a finding, never a frame rewritten.
var disagreeing = map[string]frametest.Disagreement{
	"home-173x53":         {Why: etlNamed + "; and " + approvalAsked, Held: held(etlRenamed, approvalWorded)},
	"home-idle-173x53":    {Why: etlNamed, Held: etlRenamed},
	"home-signed-173x53":  {Why: etlNamed + "; and " + approvalAsked, Held: held(etlRenamed, approvalWorded)},
	"search-52x30":        {Why: searchKeyed + "; and " + approvalAsked, Held: held(searchKeys, approvalWorded)},
	"search-73x36":        {Why: searchKeyed + "; and " + approvalAsked, Held: held(searchKeys, approvalWorded)},
	"search-108x24":       {Why: searchKeyed + "; and " + approvalAsked, Held: held(searchKeys, approvalWorded)},
	"search-138x15":       {Why: searchKeyed + "; and " + approvalAsked, Held: held(searchKeys, approvalWorded)},
	"search-173x53":       {Why: searchKeyed + "; and " + approvalAsked, Held: held(searchKeys, approvalWorded)},
	"home-finding-52x30":  {Why: keptUncounted + "; and " + foundLater + "; and " + approvalAsked, Held: held(finding, approvalWorded)},
	"home-finding-73x36":  {Why: keptUncounted + "; and " + foundLater + "; and " + approvalAsked, Held: held(finding, approvalWorded)},
	"home-finding-108x24": {Why: keptUncounted + "; and " + foundLater + "; and " + approvalAsked, Held: held(finding, approvalWorded)},
	"home-finding-138x15": {Why: keptUncounted + "; and " + foundLater + "; and " + approvalAsked, Held: held(finding, approvalWorded)},
	"home-finding-173x53": {Why: keptUncounted + "; and " + foundLater + "; and " + etlNamed + "; and " + approvalAsked, Held: held(finding, etlRenamed, approvalWorded)},
}

// held is a frame changed by each of changes in turn.
func held(changes ...func(frametest.Grid) frametest.Grid) func(frametest.Grid) frametest.Grid {
	return func(g frametest.Grid) frametest.Grid {
		for _, change := range changes {
			g = change(g)
		}
		return g
	}
}

// approvalWorded is a frame with its waiting run waiting for "your
// approval, then your delete sign-in", in the pen of the words it
// replaces, its flags moved right as far; or, where words and flags
// overrun the state's column, the words alone, cut with "…" at its end:
// two cells short of the next column, or at the end of its widest line.
func approvalWorded(g frametest.Grid) frametest.Grid {
	const old, now = "waits for your click and sign-in", "waits for your approval, then your delete sign-in"
	out := cloned(g)
	edge := 0
	for _, line := range out.Text() {
		edge = max(edge, uniseg.StringWidth(line))
	}
	for y := range out {
		x := column(out, y, old)
		if x < 0 {
			continue
		}
		for len(out[y]) < edge {
			out[y] = append(out[y], blankCell)
		}
		row := out[y]
		end := x + len(old)
		flagsEnd := blanksFrom(row, end, 2)
		limit := edge
		if next := wordFrom(row, flagsEnd); next < edge {
			limit = next - 2
		}
		pen, flags := row[x], slices.Clone(row[end:flagsEnd])
		words := now
		if len(now)+len(flags) > limit-x {
			words, flags = now[:limit-x-1]+"…", nil
		}
		for i := x; i < flagsEnd; i++ {
			row[i] = blankCell
		}
		x = put(row, x, words, pen)
		copy(row[x:], flags)
	}
	return out
}

// blanksFrom is where in row, from x, n blank cells in a row begin, or its
// end.
func blanksFrom(row []frametest.Cell, x, n int) int {
	for ; x < len(row); x++ {
		if x+n <= len(row) && slices.IndexFunc(row[x:x+n], func(c frametest.Cell) bool { return c.Glyph != " " }) < 0 {
			return x
		}
	}
	return len(row)
}

// wordFrom is where in row, from x, the next cell that isn't blank is, or
// its end.
func wordFrom(row []frametest.Cell, x int) int {
	for x < len(row) && row[x].Glyph == " " {
		x++
	}
	return x
}

// put writes text into row from x, in pen's colours, and is where it ends.
func put(row []frametest.Cell, x int, text string, pen frametest.Cell) int {
	for _, r := range text {
		c := pen
		c.Glyph = string(r)
		row[x] = c
		x++
	}
	return x
}

// finding is a home-finding frame as home draws it over a discovery kept.
func finding(g frametest.Grid) frametest.Grid { return uncounted(unfound(g)) }

// blankCell is a cell nothing was written to.
var blankCell = frametest.Cell{Glyph: " ", FG: frametest.Default, BG: frametest.Default}

// cloned is a copy of g to change.
func cloned(g frametest.Grid) frametest.Grid {
	out := make(frametest.Grid, len(g))
	for y, row := range g {
		out[y] = slices.Clone(row)
	}
	return out
}

// column is where in row's text old starts, -1 where it isn't there.
func column(g frametest.Grid, y int, old string) int {
	before, _, ok := strings.Cut(g[y : y+1].Text()[0], old)
	if !ok {
		return -1
	}
	return uniseg.StringWidth(before)
}

// unfound is a frame with ", ops/alarms" blank wherever it follows
// api/service: as drawn before discovery finds ops/alarms.
func unfound(g frametest.Grid) frametest.Grid {
	out := cloned(g)
	const gone = ", ops/alarms"
	for y := range out {
		x := column(out, y, "api/service"+gone)
		if x < 0 {
			continue
		}
		for i := x + len("api/service"); i < x+len("api/service"+gone); i++ {
			out[y][i] = blankCell
		}
	}
	return out
}

// uncounted is a frame with its header saying only "⠋ finding units", at
// the same right edge, no count saying "so far", the rest of its column
// moved left as far, and no folder's count marked ⠋ as still being read.
func uncounted(g frametest.Grid) frametest.Grid {
	const old, now = "⠋ finding units · 41 so far", "⠋ finding units"
	out := cloned(g)
	x := column(out, 0, old)
	end := x + utf8.RuneCountInString(old)
	spin, word := out[0][x], out[0][x+2]
	for i := x; i < end; i++ {
		out[0][i] = blankCell
	}
	for i, r := range []rune(now) {
		c := word
		if i == 0 {
			c = spin
		}
		c.Glyph = string(r)
		out[0][end-utf8.RuneCountInString(now)+i] = c
	}
	for y := range out {
		for x := column(out, y, " so far"); x >= 0; x = column(out, y, " so far") {
			cut(out[y], x, len(" so far"))
		}
		if x := column(out, y, "units ⠋"); x >= 0 {
			out[y][x+len("units")], out[y][x+len("units ")] = blankCell, blankCell
		}
	}
	return out
}

// searchKeys is a frame with the search's own keys on its key line, each
// key in the pen of the frame's first key, what it does in that of the
// first key's words.
func searchKeys(g frametest.Grid) frametest.Grid {
	out := cloned(g)
	last := out[len(out)-1]
	key, does := last[1], last[4]
	for i := range last {
		last[i] = blankCell
	}
	x := 1
	for i, k := range [][2]string{{"↑↓", "move"}, {"⏎", "open"}, {"esc", "back"}, {"ctrl-c", "quit"}} {
		if i > 0 {
			x += 3
		}
		for _, part := range []struct {
			text string
			pen  frametest.Cell
		}{{k[0], key}, {" ", blankCell}, {k[1], does}} {
			for _, r := range part.text {
				c := part.pen
				c.Glyph = string(r)
				last[x] = c
				x++
			}
		}
	}
	return out
}

// cut takes n cells out of row from x, moving the rest of its column, as
// far as the next │, left to close them up.
func cut(row []frametest.Cell, x, n int) {
	end := len(row)
	for i := x; i < len(row); i++ {
		if row[i].Glyph == "│" {
			end = i
			break
		}
	}
	copy(row[x:end-n], row[x+n:end])
	for i := end - n; i < end; i++ {
		row[i] = blankCell
	}
}

// etlRenamed is a frame with recent runs' d8x3 naming its failed unit etl,
// as the engine names it: its state reads "etl failed", and the columns
// after the states move left as far as the states' widest shrinks, from
// d8x3's 30 cells to u3k9's 29.
func etlRenamed(g frametest.Grid) frametest.Grid {
	const old, shift = "data/etl failed", 1
	out := cloned(g)
	top := slices.Index(out.Text(), " recent runs") + 1
	y := top
	for ; y < len(out) && column(out, y, old) < 0; y++ {
	}
	x := column(out, y, old)
	end := x + len(old)
	for i, r := range "etl failed" {
		out[y][x+i].Glyph = string(r)
	}
	for i := x + len("etl failed"); i < end; i++ {
		out[y][i] = blankCell
	}
	for row := top; row < len(out) && strings.TrimSpace(out[row : row+1].Text()[0]) != ""; row++ {
		r := out[row]
		copy(r[end-shift:], r[end:])
		for i := len(r) - shift; i < len(r); i++ {
			r[i] = blankCell
		}
	}
	return out
}

// TestHomeFramesDrawAsTheirGoldenFrames holds home and its search, each
// world at each size, and home on Dayfox at 108x24, to its golden frame,
// cell for cell.
func TestHomeFramesDrawAsTheirGoldenFrames(t *testing.T) {
	t.Parallel()
	drawn := map[string]string{}
	for stem := range fixtures {
		for _, s := range sizes {
			drawn[fmt.Sprintf("%s-%dx%d", stem, s.Cols, s.Rows)] = captured(t, stem, s, nordfox)
		}
	}
	drawn["home-108x24-dayfox"] = captured(t, "home", screen.Size{Cols: 108, Rows: 24}, dayfox)
	frametest.Check(t, framesDir, drawn, disagreeing)
}
