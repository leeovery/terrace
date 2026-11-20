package flow_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/seam/seamtest"
)

// sweepSizes are Lee's sizes, and the flow's least width (design/terminal-ui.md,
// "The width sweep").
var sweepSizes = [][2]int{{73, 61}, {73, 36}, {138, 30}, {138, 15}, {108, 44}, {108, 24}, {173, 53}, {109, 53}, {52, 30}}

// accepted are the breaks the views draw on purpose, each "view WxH: rule"
// with its reason; the test fails on one no longer drawn. It starts empty.
var accepted = map[string]string{}

// TestTheWidthSweepFindsNoBreak draws every view in the flow at each sweep
// size and holds it to the width checks, judged at 120 columns past it.
func TestTheWidthSweepFindsNoBreak(t *testing.T) {
	t.Parallel()
	k7f2, failed, p2g7 := seamtest.K7F2(), seamtest.K7F2Failure(), seamtest.P2G7()
	names := slices.Concat(k7f2.Names(), p2g7.Names(), seamtest.H3W8().Names())
	views := map[string]func(w, h int) *frametest.Terminal{
		"plan": func(w, h int) *frametest.Terminal {
			return draw(t, w, h, nordfox).play(k7f2.Until(seamtest.K7F2Planning)).at(seamtest.K7F2Planning).term
		},
		"apply": func(w, h int) *frametest.Terminal {
			return draw(t, w, h, nordfox).play(k7f2.Until(seamtest.K7F2Applying)).at(seamtest.K7F2Applying).term
		},
		"apply-free": func(w, h int) *frametest.Terminal {
			return draw(t, w, h, nordfox).play(p2g7.Until(seamtest.P2G7Applying)).at(seamtest.P2G7Applying).term
		},
		"round2-plan": func(w, h int) *frametest.Terminal {
			return draw(t, w, h, nordfox).play(k7f2.Until(seamtest.K7F2Round2Planning)).at(seamtest.K7F2Round2Planning).term
		},
		"ctrlc": func(w, h int) *frametest.Terminal {
			d := draw(t, w, h, nordfox).play(k7f2.Until(seamtest.K7F2Applying))
			d.view.SetDetaching(true)
			return d.at(seamtest.K7F2Applying).term
		},
		"detached": func(w, h int) *frametest.Terminal { return detachedAt(t, w, h, k7f2).term },
		"failure":  func(w, h int) *frametest.Terminal { return draw(t, w, h, nordfox).play(failed.Entries).term },
		"done":     func(w, h int) *frametest.Terminal { return draw(t, w, h, nordfox).play(k7f2.Entries).term },
		"idle":     func(w, h int) *frametest.Terminal { return idleAt(t, w, h) },
	}
	sweep := frametest.Sweep{Names: names, Most: 120}
	seen := map[string]bool{}
	for view, drawn := range views {
		for _, size := range sweepSizes {
			w, h := size[0], size[1]
			for _, b := range sweep.Check(drawn(w, h).Grid(), w) {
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
