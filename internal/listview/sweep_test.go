package listview_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/seam/seamtest"
	"github.com/leeovery/terrace/internal/unit"
)

// sweepSizes are Lee's sizes, and the flow's least width (design/terminal-ui.md,
// "The width sweep").
var sweepSizes = [][2]int{{73, 61}, {73, 36}, {138, 30}, {138, 15}, {108, 44}, {108, 24}, {173, 53}, {109, 53}, {52, 30}}

// accepted are the breaks the lists draw on purpose, each "list WxH: rule"
// with its reason; the test fails on one no longer drawn.
var accepted = map[string]string{
	"long-accounts 52x30: a wrapped row":              "a login command is never cut or wrapped, and this one is wider than 52 columns",
	"accounts-unguarded 52x30: a wrapped row":         "the account guard's link is never cut or broken, so the terminal's wrap keeps it whole to copy, and it's wider than 52 columns",
	"accounts-unguarded-profile 52x30: a wrapped row": "the account guard's link is never cut or broken, so the terminal's wrap keeps it whole to copy, and it's wider than 52 columns",
	"note 138x30: a wasted third":                     "note prints one short line, as note-108 does (round3.py's ON_PURPOSE)",
	"note 138x15: a wasted third":                     "note prints one short line, as note-108 does (round3.py's ON_PURPOSE)",
	"note 108x44: a wasted third":                     "note prints one short line, as note-108 does (round3.py's ON_PURPOSE)",
	"note 108x24: a wasted third":                     "note prints one short line, as note-108 does (round3.py's ON_PURPOSE)",
	"note 173x53: a wasted third":                     "note prints one short line, as note-108 does (round3.py's ON_PURPOSE)",
	"note 109x53: a wasted third":                     "note prints one short line, as note-108 does (round3.py's ON_PURPOSE)",
}

// wrapped is a row the terminal wrapped, wider than the width.
const wrapped = "a wrapped row"

// TestTheWidthSweepFindsNoBreak prints every list, in the frames' world and
// the long-names world, at each sweep size, and holds it to the width
// checks, judged at 120 columns past it.
func TestTheWidthSweepFindsNoBreak(t *testing.T) {
	t.Parallel()
	last, morning := lastNight()
	views := map[string]func(w int) []ink.Row{
		"runs":                       listview.Runs{Repo: "~/infra", Today: todaysRuns(), When: listedAt}.Rows,
		"runs-empty":                 listview.Runs{Repo: "~/infra", Last: last, When: morning}.Rows,
		"accounts":                   listview.Accounts{Repo: "~/infra", Accounts: frameAccounts(), When: listedAt}.Rows,
		"accounts-delete":            listview.Accounts{Repo: "~/infra", Accounts: deletingAccounts(), When: listedAt}.Rows,
		"accounts-unguarded":         listview.Accounts{Repo: "~/infra", Accounts: unguardedAccounts(), When: listedAt}.Rows,
		"accounts-unguarded-profile": listview.Accounts{Repo: "~/infra", Accounts: unguardedProfileAccounts(), When: listedAt}.Rows,
		"ls":                         listview.Ls{Repo: "~/infra", Tree: listview.Tree{From: unit.Root(), Units: frameUnits(), When: listedAt}}.Rows,
		"output":                     frameOutputs().Rows,
		"cancel":                     listview.Cancel{Entries: seamtest.K7F2Cancelled().Entries, Options: flow.Options{Zone: seamtest.Zone}}.Rows,
		"note":                       listview.Note{Code: "k7f2", At: seamtest.At(14, 4, 0), Zone: seamtest.Zone}.Rows,
		"long-runs":                  listview.Runs{Repo: "~/infra", Today: longRuns(), When: listedAt}.Rows,
		"long-accounts":              listview.Accounts{Repo: "~/infra", Accounts: longAccounts(), When: listedAt}.Rows,
		"long-ls":                    listview.Ls{Repo: "~/infra", Tree: listview.Tree{From: unit.Root(), Units: longUnits(), When: listedAt}}.Rows,
		"long-output":                longOutputs().Rows,
	}
	names := slices.Concat(longNames(), sweptNames())
	sweep := frametest.Sweep{Names: names, Draws: drawsAList(names), Most: flow.MostWidth}
	seen := map[string]bool{}
	for view, rows := range views {
		for _, size := range sweepSizes {
			w, h := size[0], size[1]
			term := printed(t, w, h, rows(w))
			breaks := sweep.CheckView(term.Grid(), term.ScreenGrid(), w)
			if n := term.Wraps(); n > 0 {
				breaks = append(breaks, frametest.Break{Rule: wrapped, Shown: fmt.Sprintf("%d rows past the width", n)})
			}
			for _, b := range breaks {
				key := fmt.Sprintf("%s %dx%d: %s", view, w, h, b.Rule)
				if _, ok := accepted[key]; ok {
					seen[key] = true
					continue
				}
				t.Errorf("%s, %s", key, b.Shown)
			}
		}
	}
	for key, why := range accepted {
		if !seen[key] {
			t.Errorf("%s is accepted (%s), and no longer drawn: take it off the list", key, why)
		}
	}
}

// sweptNames are the frames' world's names: its targets, accounts and
// units.
func sweptNames() []string {
	var out []string
	for _, r := range todaysRuns() {
		out = append(out, r.Target)
	}
	for _, a := range deletingAccounts() {
		out = append(out, string(a.Name))
	}
	for _, u := range frameUnits() {
		out = append(out, u.Path.Base())
	}
	return out
}

// drawsAList is whether a list's rows draw what it's for: a row naming one
// of the names, or a list's own words.
func drawsAList(names []string) func(rows []string) bool {
	words := slices.Concat([]string{"terrace", "k7f2", "runs today", "note attached"}, names)
	return func(rows []string) bool {
		return slices.ContainsFunc(rows, func(r string) bool {
			return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(r, w) })
		})
	}
}
