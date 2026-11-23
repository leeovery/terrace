package flow_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
)

// TestPlainOutputOfEachFramesRun holds each frame's run, printed as plain
// output, to its text golden: the lines a terminal settles, once each, at
// 120 columns, with no escape anywhere, and no question: a run that waits
// on a person ends on what it waits for and how to follow it
// (design/terminal-ui.md, "Plain output"; 8.4.3, 3.3.2).
func TestPlainOutputOfEachFramesRun(t *testing.T) {
	t.Parallel()
	tests := map[string]seamtest.Run{
		"k7f2":                    seamtest.K7F2(),
		"k7f2-failure":            seamtest.K7F2Failure(),
		"k7f2-waiting":            {Entries: seamtest.K7F2().Until(seamtest.K7F2Asking)},
		"k7f2-rejected":           seamtest.K7F2Rejected(),
		"k7f2-cancelled":          seamtest.K7F2Cancelled(),
		"k7f2-offer":              seamtest.K7F2Offer(),
		"k7f2-withdrawn":          seamtest.K7F2Withdrawn(),
		"p2g7":                    seamtest.P2G7(),
		"h3w8":                    seamtest.H3W8(),
		"u3k9":                    seamtest.U3K9(),
		"r6d9":                    seamtest.R6D9(),
		"r6d9-signin-unset":       seamtest.R6D9().SignInMissing(),
		"k7f2-offer-signin-unset": seamtest.K7F2Offer().Needing(seam.NeedClickAndSignin).SignInMissing(),
		"b6m3":                    seamtest.B6M3(),
	}
	for name, run := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out := plainOf(t, run.Entries)
			if strings.ContainsRune(out, '\x1b') {
				t.Errorf("plain output holds an escape:\n%q", out)
			}
			frametest.CheckText(t, filepath.Join("testdata", "plain", name+".txt"), out)
		})
	}
}

// plainOf is entries printed as plain output at 120 columns, as a view
// followed from the run's start prints them where there's no live block:
// the rows each settles, the run's title once it has started, and what a
// run that waits on a person waits for.
func plainOf(t *testing.T, entries []seam.Entry) string {
	t.Helper()
	return plainAt(t, entries, flow.MostWidth)
}

// plainAt is plainOf, its rows laid out w wide.
func plainAt(t *testing.T, entries []seam.Entry, w int) string {
	t.Helper()
	var out bytes.Buffer
	lines := flow.NewLines(&out, ink.None)
	view := flow.NewView(flow.Options{Zone: seamtest.Zone, KeysUnread: true})
	for _, e := range entries {
		if err := lines.Draw(append(view.Settle(e, w), view.SettleTitle(w)...), nil); err != nil {
			t.Fatal(err)
		}
	}
	if view.Waiting() {
		if err := lines.Draw(view.Waits(w), nil); err != nil {
			t.Fatal(err)
		}
	}
	return out.String()
}

// A view in the flow takes the terminal's width up to 120 and no more: at
// 138 it draws as at 120 (8.4.1).
func TestAViewPastItsMostWidthDrawsAsAt120(t *testing.T) {
	t.Parallel()
	k7f2 := seamtest.K7F2()
	at := func(w int) []string {
		d := draw(t, w, tall, nordfox).play(k7f2.Until(seamtest.K7F2Applying)).at(seamtest.K7F2Applying)
		return d.term.Grid().Text()
	}
	wide, capped := at(173), at(flow.MostWidth)
	if strings.Join(wide, "\n") != strings.Join(capped, "\n") {
		t.Errorf("at 173 the view draws\n%s\nwant it as at 120\n%s", strings.Join(wide, "\n"), strings.Join(capped, "\n"))
	}
}
