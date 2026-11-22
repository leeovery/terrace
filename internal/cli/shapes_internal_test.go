package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// 4.5.8: a later round within the delete sign-in's keys' life asks for the
// click alone, though its plan needs the sign-in: the hook's one-line
// lead, the compact summary and the summary's --json need all say what the
// question asks for. Once the run moves on past the round, its plan's need
// is the summary's again.
func TestTheTextsSayWhatTheQuestionAsksFor(t *testing.T) {
	plan := &seam.Summary{Round: 2, Needs: seam.NeedClickAndSignin}
	asking := record.RunState{
		Code: "k7f2", Verb: config.VerbApply,
		State: seam.StateWaiting, Round: 2, Needs: seam.NeedClick, Summary: plan,
	}
	b := brief(asking, "acme-prod/production", time.UTC)

	if line := flow.OneLine(b); !strings.HasSuffix(line, "then the apply") {
		t.Errorf("the one-line summary = %q, want it to lead to the apply", line)
	}
	if compact := flow.Compact(b); !strings.Contains(compact, "needs your click\n") {
		t.Errorf("the compact summary =\n%s\nwant it to need the click alone", compact)
	}
	if got := asks(asking); got != seam.NeedClick {
		t.Errorf("asks() while round 2 asks = %s, want the click", got)
	}
	moved := asking
	moved.State, moved.Round, moved.Needs = seam.StatePlanning, 3, seam.NeedClickAndSignin
	moved.Summary = &seam.Summary{Round: 2, Needs: seam.NeedClick}
	if got := asks(moved); got != seam.NeedClick {
		t.Errorf("asks() once the run moved on to round 3 = %s, want round 2's plan's need", got)
	}
}
