package listview_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/seam/seamtest"
	"github.com/leeovery/terrace/internal/unit"
	"github.com/rivo/uniseg"
)

// framesDir holds the lists' golden frames, copied from design/paper/round3's
// frames: `go test ./internal/listview -run Frames -update` writes them
// again from what the tests draw.
const framesDir = "testdata/frames"

// tall is a terminal tall enough that nothing a frame draws scrolls away.
const tall = 400

// nordfox is the frames' look: 24-bit, on a dark terminal.
var nordfox = ink.Palette{Depth: ink.DepthTrue, Shade: ink.ShadeDark}

// printed is rows as a list prints them to a terminal w wide, h tall.
func printed(t *testing.T, w, h int, rows []ink.Row) *frametest.Terminal {
	t.Helper()
	term := frametest.NewTerminal(w, h)
	if err := flow.NewLines(term, nordfox).Draw(rows, nil); err != nil {
		t.Fatal(err)
	}
	if err := term.Err(); err != nil {
		t.Fatalf("the terminal was written what it can't apply: %v", err)
	}
	return term
}

// etlNamed is why the runs frames disagree: they name d8x3's failed unit
// data/etl, its path from acme-staging/staging, where d8x3's target is
// acme-staging/staging/data and the engine names it from there, etl.
const etlNamed = `the frame names d8x3's failed unit "data/etl", where the engine names it from d8x3's target, "etl"`

// disagreeing are the frames known to disagree with what draws them: each
// a finding reported, never a frame rewritten.
var disagreeing = map[string]frametest.Disagreement{
	"runs-52":  {Why: etlNamed, Held: shortened("data/etl failed", "etl failed", 5, tall)},
	"runs-73":  {Why: etlNamed, Held: shortened("data/etl failed", "etl failed", 5, tall)},
	"runs-108": {Why: etlNamed, Held: shortened("data/etl failed", "etl failed", 1, tableTop)},
	"runs-138": {Why: etlNamed, Held: shortened("data/etl failed", "etl failed", 1, tableTop)},
}

// tableTop is the row a list's first row is drawn on, under its header and
// a blank row.
const tableTop = 2

// shortened is a frame held with old, in a row, drawn as new, shorter, in
// old's pen, blank to old's end, and what follows old drawn shift cells to
// the left in every row from top to old's: a table's whose columns follow
// old's, or with top past it, old's row alone.
func shortened(old, new string, shift, top int) func(frametest.Grid) frametest.Grid {
	return func(g frametest.Grid) frametest.Grid {
		out := make(frametest.Grid, len(g))
		for y, row := range g {
			out[y] = slices.Clone(row)
		}
		for y := range g {
			text := g[y : y+1].Text()[0]
			before, _, ok := strings.Cut(text, old)
			if !ok {
				continue
			}
			col := uniseg.StringWidth(before)
			end := col + uniseg.StringWidth(old)
			blank := frametest.Cell{Glyph: " ", FG: "default", BG: "default"}
			for i := col; i < end; i++ {
				out[y][i].Glyph = " "
			}
			for i, r := range []rune(new) {
				out[y][col+i].Glyph = string(r)
			}
			for i := col + uniseg.StringWidth(new); i < end; i++ {
				out[y][i] = blank
			}
			for m := min(top, y); m <= y; m++ {
				row := out[m]
				copy(row[end-shift:], row[end:])
				for i := len(row) - shift; i < len(row); i++ {
					row[i] = blank
				}
			}
		}
		return out
	}
}

// TestListFramesDrawAsTheirGoldenFrames holds each list, printed to a
// virtual terminal at each frame's width, to its golden frame, cell for
// cell.
func TestListFramesDrawAsTheirGoldenFrames(t *testing.T) {
	t.Parallel()
	drawn := map[string]string{}
	for _, w := range []int{52, 73, 108, 138} {
		name := func(stem string) string { return stem + "-" + strconv.Itoa(w) }
		for stem, rows := range framed(w) {
			if w == 138 && stem != "runs" && stem != "accounts" {
				continue
			}
			drawn[name(stem)] = printed(t, w, tall, rows).ANSI()
		}
	}
	frametest.Check(t, framesDir, drawn, disagreeing)
}

// framed are each list as the frames draw it, at width w.
func framed(w int) map[string][]ink.Row {
	last, morning := lastNight()
	return map[string][]ink.Row{
		"runs":                       listview.Runs{Repo: "~/infra", Today: todaysRuns(), When: listedAt}.Rows(w),
		"runs-empty":                 listview.Runs{Repo: "~/infra", Last: last, When: morning}.Rows(w),
		"accounts":                   listview.Accounts{Repo: "~/infra", Accounts: frameAccounts(), When: listedAt}.Rows(w),
		"accounts-delete":            listview.Accounts{Repo: "~/infra", Accounts: deletingAccounts(), When: listedAt}.Rows(w),
		"accounts-unguarded":         listview.Accounts{Repo: "~/infra", Accounts: unguardedAccounts(), When: listedAt}.Rows(w),
		"accounts-unguarded-profile": listview.Accounts{Repo: "~/infra", Accounts: unguardedProfileAccounts(), When: listedAt}.Rows(w),
		"accounts-unguarded-mixed":   listview.Accounts{Repo: "~/infra", Accounts: unguardedMixedAccounts(), When: listedAt}.Rows(w),
		"accounts-unguarded-delete":  listview.Accounts{Repo: "~/infra", Accounts: unguardedDeleteAccounts(), When: listedAt}.Rows(w),
		"accounts-unsigned":          listview.Accounts{Repo: "~/infra", Accounts: unsignedAccounts(), When: listedAt}.Rows(w),
		"output":                     frameOutputs().Rows(w),
		"ls":                         listview.Ls{Repo: "~/infra", Tree: listview.Tree{From: unit.Root(), Units: frameUnits(), When: listedAt}}.Rows(w),
		"cancel":                     listview.Cancel{Entries: seamtest.K7F2Cancelled().Entries, Options: flow.Options{Zone: seamtest.Zone}}.Rows(w),
		"note":                       listview.Note{Code: "k7f2", At: seamtest.At(14, 4, 0), Zone: seamtest.Zone}.Rows(w),
	}
}
