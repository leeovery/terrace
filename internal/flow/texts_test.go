package flow_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/seam/seamtest"
)

// briefOf is run as the texts outside the terminal word it: its start and
// its first round's summary, its question standing, its target from the
// repo's root.
func briefOf(t *testing.T, run seamtest.Run) flow.Brief {
	t.Helper()
	var b flow.Brief
	found := false
	for _, e := range run.Entries {
		switch ev := e.Event.(type) {
		case seam.RunStarted:
			b.Run = ev
		case seam.Summary:
			if !found {
				b.Summary, found = ev, true
			}
		}
	}
	if !found {
		t.Fatal("the run has no summary")
	}
	b.Target, b.Zone, b.Standing, b.Offer = b.Run.Target.String(), seamtest.Zone, true, b.Run.Verb == config.VerbPlan
	return b
}

// TestTheTextsOutsideTheTerminal holds the compact summary, the one-line
// summary and approve's answers to the agent to their text goldens, for
// the frames' runs (7.7, 5.4.3; design/terminal-ui.md, "Testing"): the
// compact summary sends the reader to answer a question that stands, or
// else to see the run in full, and neither summary offers an approval
// nothing can give, its sign-in not set up (5.1.6).
func TestTheTextsOutsideTheTerminal(t *testing.T) {
	t.Parallel()
	k7f2, h3w8, u3k9 := briefOf(t, seamtest.K7F2()), briefOf(t, seamtest.H3W8()), briefOf(t, seamtest.U3K9())
	answered, unset := k7f2, briefOf(t, seamtest.R6D9())
	answered.Standing, unset.SignInMissing = false, true
	tests := map[string]string{
		"compact-k7f2":               flow.Compact(k7f2),
		"compact-h3w8":               flow.Compact(h3w8),
		"compact-k7f2-answered":      flow.Compact(answered),
		"compact-r6d9-signin-unset":  flow.Compact(unset),
		"one-line-k7f2":              flow.OneLine(k7f2) + "\n",
		"one-line-h3w8":              flow.OneLine(h3w8) + "\n",
		"one-line-r6d9-signin-unset": flow.OneLine(unset) + "\n",
		"approved-click-u3k9":        flow.Approved(u3k9.Run, seam.NeedClick) + "\n",
		"approved-signin-k7f2":       flow.Approved(k7f2.Run, seam.NeedClickAndSignin) + "\n",
	}
	for name, text := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			frametest.CheckText(t, filepath.Join("testdata", "text", name+".txt"), text)
		})
	}
}

// 7.7.4: the one-line summary is one line, whatever the run holds.
func TestTheOneLineSummaryIsOneLine(t *testing.T) {
	t.Parallel()
	for _, run := range []seamtest.Run{seamtest.K7F2(), seamtest.H3W8(), seamtest.R6D9(), seamtest.U3K9()} {
		if line := flow.OneLine(briefOf(t, run)); strings.ContainsAny(line, "\n\r") {
			t.Errorf("the one-line summary takes more than a line:\n%s", line)
		}
	}
}

// 5.5.3, decision 36: nothing approve tells the agent holds a link or a
// code, and the compact summary, which joins --json, has none either.
func TestTheAgentsTextsHoldNoSignInLinkOrCode(t *testing.T) {
	t.Parallel()
	k7f2 := briefOf(t, seamtest.K7F2())
	for _, text := range []string{flow.Approved(k7f2.Run, seam.NeedClickAndSignin), flow.Compact(k7f2), flow.OneLine(k7f2)} {
		if strings.Contains(text, "https://") || strings.Contains(text, "user_code") {
			t.Errorf("a text for the agent holds a sign-in's link or code:\n%s", text)
		}
	}
}
