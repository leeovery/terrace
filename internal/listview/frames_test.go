package listview_test

import (
	"strconv"
	"testing"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/seam/seamtest"
	"github.com/leeovery/terrace/internal/unit"
)

// framesDir holds the lists' golden frames, the record of how the lists
// draw (decision 88): `go test ./internal/listview -run Frames -update`
// writes them again from what the tests draw.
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
	frametest.Check(t, framesDir, drawn, nil)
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
