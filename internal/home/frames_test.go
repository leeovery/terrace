package home_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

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
	"home":         {homeWorld, at1410, toDatabase},
	"home-idle":    {idleWorld, at1431, toDatabase},
	"home-finding": {findingWorld, at1410, toDatabase},
	"home-signed":  {signedWorld, at1410, toDatabase},
	"search":       {homeWorld, at1410, append(append([]string{}, toDatabase...), "/", "d", "a", "t", "a", "b")},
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
)

// disagreeing are home's frames known to disagree with what draws them:
// each a finding, never a frame rewritten.
var disagreeing = map[string]frametest.Disagreement{
	"home-173x53":         {Why: etlNamed, Held: etlRenamed},
	"home-idle-173x53":    {Why: etlNamed, Held: etlRenamed},
	"home-signed-173x53":  {Why: etlNamed, Held: etlRenamed},
	"home-finding-52x30":  {Why: foundLater, Held: unfound},
	"home-finding-73x36":  {Why: foundLater, Held: unfound},
	"home-finding-108x24": {Why: foundLater, Held: unfound},
	"home-finding-138x15": {Why: foundLater, Held: unfound},
	"home-finding-173x53": {Why: foundLater + "; and " + etlNamed, Held: func(g frametest.Grid) frametest.Grid { return etlRenamed(unfound(g)) }},
}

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
