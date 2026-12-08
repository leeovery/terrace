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

// The texts say what the run's question asks for: the hook's one-line
// lead, the compact summary and the summary's --json need take the
// record's need while the run is live at the summary's round, and the
// plan's own once the run has moved past it, or ended, when the record's
// is the last need any round asked for (3.4.3).
func TestTheTextsSayWhatTheQuestionAsksFor(t *testing.T) {
	asking := record.RunState{
		Code: "k7f2", Verb: config.VerbApply,
		State: seam.StateWaiting, Round: 2, Needs: seam.NeedClick, Summary: &seam.Summary{Round: 2, Needs: seam.NeedClickAndSignin},
	}
	b := brief(asking, "acme-prod/production", time.UTC)
	if line := flow.OneLine(b); !strings.HasSuffix(line, "then the apply") {
		t.Errorf("the one-line summary = %q, want it to lead to the apply", line)
	}
	if compact := flow.Compact(b); !strings.Contains(compact, "needs your approval\n") {
		t.Errorf("the compact summary =\n%s\nwant it to need the approval", compact)
	}

	moved := asking
	moved.State, moved.Round, moved.Needs = seam.StatePlanning, 3, seam.NeedClickAndSignin
	moved.Summary = &seam.Summary{Round: 2, Needs: seam.NeedClick}
	ended := asking
	ended.State, ended.Needs = seam.StateDone, seam.NeedClickAndSignin
	ended.Summary = &seam.Summary{Round: 2, Needs: seam.NeedNone}
	tests := []struct {
		name string
		st   record.RunState
		want seam.Need
	}{
		{"at the summary's question", asking, seam.NeedClick},
		{"moved on past its round", moved, seam.NeedClick},
		{"ended, its last round asking nothing", ended, seam.NeedNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := asks(tt.st); got != tt.want {
				t.Errorf("asks() = %s, want %s", got, tt.want)
			}
		})
	}
}
