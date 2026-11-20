package flow_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam/seamtest"
)

// TestPlainOutputOfEachFramesRun holds each frame's run, printed as plain
// output, to its text golden: the lines a terminal settles, once each, at
// 120 columns, with no escape anywhere (design/terminal-ui.md, "Plain
// output"; 8.4.3).
func TestPlainOutputOfEachFramesRun(t *testing.T) {
	t.Parallel()
	tests := map[string]seamtest.Run{
		"k7f2":         seamtest.K7F2(),
		"k7f2-failure": seamtest.K7F2Failure(),
		"p2g7":         seamtest.P2G7(),
		"h3w8":         seamtest.H3W8(),
	}
	for name, run := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			lines := flow.NewLines(&out, ink.None)
			view := flow.NewView(flow.Options{Zone: seamtest.Zone})
			for _, e := range run.Entries {
				if err := lines.Draw(view.Settle(e, flow.MostWidth), view.Block(flow.Screen{Width: flow.MostWidth}, flow.Tick{Now: e.Time})); err != nil {
					t.Fatal(err)
				}
			}
			if strings.ContainsRune(out.String(), '\x1b') {
				t.Errorf("plain output holds an escape:\n%q", out.String())
			}
			frametest.CheckText(t, filepath.Join("testdata", "plain", name+".txt"), out.String())
		})
	}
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
