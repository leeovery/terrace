package flow_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/seam/seamtest"
)

// A run drawn live, the block redrawn after every event and again a second
// on, ends on the terminal as its replay with no block draws it, the
// cursor shown: on short terminals too, where the block gives way, it never
// moves up into rows scrolled away, and never wraps.
func TestALiveRunEndsAsItsReplay(t *testing.T) {
	t.Parallel()
	runs := map[string]seamtest.Run{
		"k7f2": seamtest.K7F2(), "k7f2-failure": seamtest.K7F2Failure(), "p2g7": seamtest.P2G7(),
		"l9n2": seamtest.LongNamesApplied(), "l9n2-plan": seamtest.LongNamesPlanned(), "s4n8": seamtest.ShortNames(),
		"k7f2-rejected": seamtest.K7F2Rejected(), "k7f2-cancelled": seamtest.K7F2Cancelled(),
		"k7f2-withdrawn": seamtest.K7F2Withdrawn(), "u3k9": seamtest.U3K9(), "r6d9": seamtest.R6D9(), "b6m3": seamtest.B6M3(),
	}
	for _, size := range [][2]int{{73, 12}, {52, 10}, {108, 24}, {138, 15}} {
		w, h := size[0], size[1]
		for name, run := range runs {
			t.Run(fmt.Sprintf("%s %dx%d", name, w, h), func(t *testing.T) {
				t.Parallel()
				live := draw(t, w, h, nordfox)
				for i, e := range run.Entries {
					live.now = e.Time
					live.must(live.region.Draw(live.view.Settle(e, w), live.view.Block(live.screen, flow.Tick{Now: e.Time, Frame: i})))
					live.at(e.Time.Add(time.Second))
				}
				live.must(live.region.Close())
				replay := draw(t, w, h, nordfox).play(run.Entries)
				replay.must(replay.region.Close())

				if got, want := live.term.Grid().Text(), replay.term.Grid().Text(); !slices.Equal(got, want) {
					t.Errorf("the live run ends\n%s\nwant its replay\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
				}
				if live.term.CursorHidden() {
					t.Error("the cursor is left hidden")
				}
				if n := live.term.Wraps(); n > 0 {
					t.Errorf("a row wrapped %d times, want none", n)
				}
			})
		}
	}
}
