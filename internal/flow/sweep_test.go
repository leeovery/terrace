package flow_test

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
)

// sweepSizes are Lee's sizes, and the flow's least width (design/terminal-ui.md,
// "The width sweep").
var sweepSizes = [][2]int{{73, 61}, {73, 36}, {138, 30}, {138, 15}, {108, 44}, {108, 24}, {173, 53}, {109, 53}, {52, 30}}

// folded matches the row that folds the units with no room for a row.
var folded = regexp.MustCompile(`^ · \d+ more`)

// drawsARun is whether a view's rows draw what it's for: a row naming one
// of the runs or their units, or watch.
func drawsARun(names []string) func(rows []string) bool {
	words := slices.Concat([]string{"watch", "k7f2", "p2g7", "h3w8", "l9n2", "s4n8", "u3k9", "r6d9", "b6m3", "accounts"}, names)
	return func(rows []string) bool {
		return slices.ContainsFunc(rows, func(r string) bool {
			return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(r, w) })
		})
	}
}

// accepted are the breaks the views draw on purpose, each "view WxH: rule"
// with its reason; the test fails on one no longer drawn. It starts empty.
var accepted = map[string]string{}

// TestTheWidthSweepFindsNoBreak draws every view in the flow at each sweep
// size and holds it to the width checks, judged at 120 columns past it.
func TestTheWidthSweepFindsNoBreak(t *testing.T) {
	t.Parallel()
	k7f2, failed, p2g7, long, short := seamtest.K7F2(), seamtest.K7F2Failure(), seamtest.P2G7(), seamtest.LongNames(), seamtest.ShortNames()
	h3w8, r6d9, offer, longSum := seamtest.H3W8(), seamtest.R6D9(), seamtest.K7F2Offer(), seamtest.LongNamesSummarised()
	names := slices.Concat(k7f2.Names(), p2g7.Names(), h3w8.Names(), long.Names(), short.Names(), r6d9.Names(), longSum.Names())
	asked := func(run seamtest.Run, at time.Time) func(w, h int) *frametest.Terminal {
		return func(w, h int) *frametest.Terminal {
			return draw(t, w, h, nordfox).of(run).play(run.Until(at)).at(at).term
		}
	}
	played := func(run seamtest.Run) func(w, h int) *frametest.Terminal {
		return func(w, h int) *frametest.Terminal { return draw(t, w, h, nordfox).of(run).play(run.Entries).term }
	}
	settled := func(run seamtest.Run, at time.Time, rows func(d *drawing, w int) []ink.Row) func(w, h int) *frametest.Terminal {
		return func(w, h int) *frametest.Terminal {
			d := draw(t, w, h, nordfox).of(run).play(run.Until(at))
			d.must(d.region.Draw(rows(d, w), nil))
			d.must(d.region.Close())
			return d.term
		}
	}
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
			d.view.PutQuestion()
			return d.at(seamtest.K7F2Applying).term
		},
		"detached":         func(w, h int) *frametest.Terminal { return detachedAt(t, w, h, k7f2).term },
		"failure":          func(w, h int) *frametest.Terminal { return draw(t, w, h, nordfox).play(failed.Entries).term },
		"done":             played(k7f2),
		"question":         asked(k7f2, seamtest.K7F2Asking),
		"question-click":   asked(h3w8, seamtest.H3W8Asking),
		"destroy":          asked(r6d9, seamtest.R6D9Asking),
		"plan-offer":       asked(offer, seamtest.K7F2Asking),
		"plan-none":        played(seamtest.B6M3()),
		"plan-withdrawn":   played(seamtest.K7F2Withdrawn()),
		"expired":          played(h3w8),
		"rejected":         played(seamtest.K7F2Rejected()),
		"one-round":        played(seamtest.U3K9()),
		"cancelled":        func(w, h int) *frametest.Terminal { return cancelledAt(t, w, h).term },
		"detached-waiting": func(w, h int) *frametest.Terminal { return detachedWaitingAt(t, w, h, k7f2).term },
		"approve":          func(w, h int) *frametest.Terminal { return approvedAt(t, w, h).term },
		"question-long":    asked(longSum, seamtest.LongNamesAsking),
		"signin-unset":     asked(r6d9.SignInMissing(), seamtest.R6D9Asking),
		"signing-in":       asked(k7f2, seamtest.At(14, 10, 30)),
		"signin":           func(w, h int) *frametest.Terminal { return signingInAt(t, w, h, k7f2, nil).term },
		"signin-expired": func(w, h int) *frametest.Terminal {
			return signingInAt(t, w, h, k7f2, &flow.SignInError{End: flow.SignInExpired}).term
		},
		"signin-wrong-user": func(w, h int) *frametest.Terminal {
			return signingInAt(t, w, h, k7f2, &flow.SignInError{End: flow.SignInWrongUser}).term
		},
		"signin-denied": func(w, h int) *frametest.Terminal {
			return signingInAt(t, w, h, k7f2, &flow.SignInError{End: flow.SignInDenied}).term
		},
		"signin-failed": func(w, h int) *frametest.Terminal {
			return signingInAt(t, w, h, k7f2, &flow.SignInError{End: flow.SignInFailed, Why: "the run isn't listening for the sign-in"}).term
		},
		"signin-done": func(w, h int) *frametest.Terminal {
			return draw(t, w, h, nordfox).of(k7f2).play(throughFirst[seam.SignedIn](k7f2)).term
		},
		"signin-rows": settled(k7f2, seamtest.At(14, 10, 20), func(d *drawing, w int) []ink.Row {
			d.view.SignInShown(d.view.StartSignIn(), k7f2SignIn)
			return d.view.SettleSignIn(w, seamtest.At(14, 10, 20))
		}),
		"question-rows": settled(k7f2, seamtest.K7F2Asking, func(d *drawing, w int) []ink.Row {
			return d.view.AskQuestion(w)
		}),
		"offer-left": settled(offer, seamtest.K7F2Asking, func(d *drawing, w int) []ink.Row { return d.view.Leave(w) }),
		"idle":       func(w, h int) *frametest.Terminal { return idleAt(t, w, h) },
		"long-names": func(w, h int) *frametest.Terminal {
			return draw(t, w, h, nordfox).play(long.Until(seamtest.LongNamesRunning)).at(seamtest.LongNamesRunning).term
		},
		"long-names-applied": func(w, h int) *frametest.Terminal {
			return draw(t, w, h, nordfox).play(seamtest.LongNamesApplied().Entries).term
		},
		"long-names-planned": func(w, h int) *frametest.Terminal {
			run := seamtest.LongNamesPlanned()
			return draw(t, w, h, nordfox).play(run.Entries).at(seamtest.At(15, 0, 8)).term
		},
		"short-names": func(w, h int) *frametest.Terminal {
			return draw(t, w, h, nordfox).play(short.Until(seamtest.ShortNamesRunning)).at(seamtest.ShortNamesRunning).term
		},
	}
	said := tofuSaid(k7f2, failed, p2g7, long, short, h3w8, r6d9, offer, longSum, seamtest.B6M3(), seamtest.U3K9(), seamtest.LongNamesApplied())
	sweep := frametest.Sweep{Names: names, Fold: folded, Draws: drawsARun(names), Most: 120}
	seen := map[string]bool{}
	for view, drawn := range views {
		for _, size := range sweepSizes {
			w, h := size[0], size[1]
			term := drawn(w, h)
			for _, row := range ownWraps(term, said) {
				t.Errorf("%s %dx%d: a row of terrace's own wrapped: %q", view, w, h, row)
			}
			for _, b := range sweep.CheckView(term.Grid(), term.ScreenGrid(), w) {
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
