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

// weekOld is why ls-73 and ls-108 disagree: their ops units read "1w ago"
// beside api/queue's "12d ago", where the ages' rule, days under two
// weeks (design/terminal-ui.md, "Times"), reads seven days "7d ago".
const weekOld = `the frame's ops units read "1w ago", where the ages' rule reads 7 days "7d ago"`

// disagreeing are the frames known to disagree with what draws them: each
// a finding reported, never a frame rewritten.
var disagreeing = map[string]frametest.Disagreement{
	"ls-73":  {Why: weekOld, Held: replaced("1w ago", "7d ago")},
	"ls-108": {Why: weekOld, Held: replaced("1w ago", "7d ago")},
}

// replaced is a frame held with each of its rows' old text drawn as new,
// as wide, in old's cells.
func replaced(old, new string) func(frametest.Grid) frametest.Grid {
	return func(g frametest.Grid) frametest.Grid {
		out := make(frametest.Grid, len(g))
		for y, row := range g {
			out[y] = slices.Clone(row)
			text := g[y : y+1].Text()[0]
			for at := strings.Index(text, old); at >= 0; at = strings.Index(text, old) {
				col := uniseg.StringWidth(text[:at])
				for i, r := range []rune(new) {
					out[y][col+i].Glyph = string(r)
				}
				text = text[:at] + new + text[at+len(old):]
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
		"runs":            listview.Runs{Repo: "~/infra", Today: todaysRuns(), When: listedAt}.Rows(w),
		"runs-empty":      listview.Runs{Repo: "~/infra", Last: last, When: morning}.Rows(w),
		"accounts":        listview.Accounts{Repo: "~/infra", Accounts: frameAccounts(), When: listedAt}.Rows(w),
		"accounts-delete": listview.Accounts{Repo: "~/infra", Accounts: deletingAccounts(), When: listedAt}.Rows(w),
		"output":          frameOutputs().Rows(w),
		"ls":              listview.Ls{Repo: "~/infra", Tree: listview.Tree{From: unit.Root(), Units: frameUnits(), When: listedAt}}.Rows(w),
		"cancel":          listview.Cancel{Entries: seamtest.K7F2Cancelled().Entries, Options: flow.Options{Zone: seamtest.Zone}}.Rows(w),
		"note":            listview.Note{Code: "k7f2", At: seamtest.At(14, 4, 0), Zone: seamtest.Zone}.Rows(w),
	}
}
