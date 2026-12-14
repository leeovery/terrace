package flow_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
// that can't be given, no delete sign-in set up (5.1.6).
func TestTheTextsOutsideTheTerminal(t *testing.T) {
	t.Parallel()
	k7f2, h3w8, u3k9 := briefOf(t, seamtest.K7F2()), briefOf(t, seamtest.H3W8()), briefOf(t, seamtest.U3K9())
	answered, unset := k7f2, briefOf(t, seamtest.R6D9())
	answered.Standing, unset.SignInMissing = false, true
	answered.Answer, answered.AnsweredAt = seam.AnswerApproved, answered.Summary.PlannedAt.Add(8*time.Minute)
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
		"approved-click-r6d9":        flow.Approved(unset.Run, seam.NeedClick) + "\n",
	}
	for name, text := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			frametest.CheckText(t, filepath.Join("testdata", "text", name+".txt"), text)
		})
	}
}

// Rule 1 of CLAUDE.md's Words, 86.1: the compact summary's line of times
// says what approving needs only while the question stands; once it's
// approved, what the run waits on the person for, where it waits; once it
// has ended, how and when, an expiry with how far its round had come
// (87.6); and it never offers an approval that can't be given.
func TestTheCompactSummarysTimesSayWhereTheQuestionStands(t *testing.T) {
	t.Parallel()
	k7f2 := briefOf(t, seamtest.K7F2())
	at := k7f2.Summary.PlannedAt.Add(8 * time.Minute)
	ended := k7f2.Summary.PlannedAt.Add(20 * time.Minute)
	stands := func(a seam.Answer, st seam.State) flow.Brief {
		b := k7f2
		b.Standing, b.Answer, b.AnsweredAt, b.State, b.Applies = false, a, at, st, true
		if st.Ended() {
			b.EndedAt = ended
		}
		return b
	}
	expired := func(l seam.Lapse) flow.Brief {
		b := stands(seam.AnswerExpired, seam.StateExpired)
		b.EndedAt, b.Lapse = b.Summary.ExpiresAt, l
		return b
	}
	unset, gone, held := k7f2, k7f2, stands(seam.AnswerApproved, seam.StateWaiting)
	unset.SignInMissing, gone.Standing, held.Held = true, false, "acme-prod-apply"
	destroyed := stands(seam.AnswerApproved, seam.StateDone)
	destroyed.Run.Verb = config.VerbDestroy
	planned := stands("", seam.StateDone)
	planned.Run.Verb, planned.Applies = config.VerbPlan, false
	tests := []struct {
		name string
		b    flow.Brief
		want string
	}{
		{"standing", k7f2, "planned 14:02 · plan expires 15:02 · needs " + flow.NeedWords(seam.NeedClickAndSignin)},
		{"approved, applying", stands(seam.AnswerApproved, seam.StateApplying), "planned 14:02 · approved 14:10"},
		{"approved, waiting for the delete sign-in", stands(seam.AnswerApproved, seam.StateSigningIn),
			"planned 14:02 · approved 14:10 · waiting for your delete sign-in · plan expires 15:02"},
		{"approved, held for the apply login", held, "planned 14:02 · approved 14:10 · apply login logged out · plan expires 15:02"},
		{"applied", stands(seam.AnswerApproved, seam.StateDone), "planned 14:02 · approved 14:10 · applied 14:22"},
		{"destroyed", destroyed, "planned 14:02 · approved 14:10 · destroyed 14:22"},
		{"a plan done", planned, "planned 14:02"},
		{"failed", stands(seam.AnswerApproved, seam.StateFailed), "planned 14:02 · approved 14:10 · failed 14:22"},
		{"cancelled", stands("", seam.StateCancelled), "planned 14:02 · cancelled 14:22"},
		{"rejected", stands(seam.AnswerRejected, seam.StateRejected), "planned 14:02 · rejected 14:22"},
		{"expired, not approved", expired(seam.LapseUnapproved), "planned 14:02 · expired 15:02, not approved"},
		{"expired, approved", expired(seam.LapseApproved), "planned 14:02 · expired 15:02 · approved, not applied"},
		{"expired, waiting for the delete sign-in", expired(seam.LapseSigningIn),
			"planned 14:02 · expired 15:02 · waiting for the delete sign-in"},
		{"a plan expired", expired(seam.LapsePlan), "planned 14:02 · plan expired 15:02, not applied"},
		{"no longer standing, unanswered", gone, "planned 14:02"},
		{"with no delete sign-in set up", unset, "planned 14:02 · plan expires 15:02 · can't be approved: no delete sign-in was set up"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := strings.Split(flow.Compact(tt.b), "\n")[1]; got != tt.want {
				t.Errorf("Compact()'s line 2 = %q, want %q", got, tt.want)
			}
		})
	}
}

// 86.8: where the run waits on the person once approved, the compact
// summary sends them where they act, watch, never to see the run.
func TestTheCompactSummaryEndsWhereThePersonActs(t *testing.T) {
	t.Parallel()
	k7f2 := briefOf(t, seamtest.K7F2())
	k7f2.Standing, k7f2.Answer = false, seam.AnswerApproved
	signingIn, held := k7f2, k7f2
	signingIn.State = seam.StateSigningIn
	held.State, held.Held = seam.StateWaiting, "acme-prod-apply"
	tests := []struct {
		name string
		b    flow.Brief
		want string
	}{
		{"waiting for the delete sign-in", signingIn, "\nto give your delete sign-in:\nterrace watch k7f2\n"},
		{"held for the apply login", held, "\nlog in to profile acme-prod-apply, then watch it go on:\nterrace watch k7f2\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := flow.Compact(tt.b); !strings.HasSuffix(got, tt.want) {
				t.Errorf("Compact() =\n%s\nwant it to end %q", got, tt.want)
			}
		})
	}
}

// 86.3: the compact summary counts the units that will change, and those
// that won't where any won't, each count with its noun.
func TestTheCompactSummaryCountsTheUnitsThatWillChange(t *testing.T) {
	t.Parallel()
	b := briefOf(t, seamtest.K7F2())
	one := b
	one.Summary.Units, one.Summary.Unchanged = b.Summary.Units[:1], b.Summary.Unchanged[:1]
	none := b
	none.Summary.Units, none.Summary.Unchanged = nil, b.Summary.Unchanged[:2]
	ended, endedNone := b, none
	ended.State, endedNone.State, ended.Standing, endedNone.Standing = seam.StateDone, seam.StateFailed, false, false
	tests := []struct {
		name string
		b    flow.Brief
		want string
	}{
		{"one of each", one, "\n1 unit will change, 1 won't\n"},
		{"none changing", none, "\nno units will change, 2 won't\n"},
		{"ended", ended, "\nits plan: 24 units to change, 16 unchanged\n"},
		{"ended, none changing", endedNone, "\nits plan: no units to change, 2 unchanged\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := flow.Compact(tt.b); !strings.Contains(got, tt.want) {
				t.Errorf("Compact() =\n%s\nwant it to hold %q", got, tt.want)
			}
		})
	}
}

// 86.8: the one-line summary says what Yes does, as the question's own
// sentence does: the apply's changes and where, what it destroys, and the
// delete sign-in it then waits for; and where nothing can approve the run,
// that it can't be approved, in place of a Yes that does nothing.
func TestTheOneLineSummarySaysWhatYesDoes(t *testing.T) {
	t.Parallel()
	k7f2 := briefOf(t, seamtest.K7F2())
	click, unset, outputs := k7f2, k7f2, k7f2
	click.Needs, unset.SignInMissing = seam.NeedClick, true
	outputs.Needs, outputs.Summary.Units, outputs.Summary.Flags = seam.NeedClick, nil, nil
	destroy := briefOf(t, seamtest.R6D9())
	destroy.Needs = seam.NeedClick
	tests := []struct {
		name string
		b    flow.Brief
		want string
	}{
		{"needing the delete sign-in", k7f2, " · Yes applies 39 changes across 23 units; 3 resources will be destroyed; then your delete sign-in, in terrace watch k7f2"},
		{"needing the approval alone", click, " · Yes applies 39 changes across 23 units; 3 resources will be destroyed"},
		{"with no delete sign-in set up", unset, " · it can't be approved: no delete sign-in was set up when it started"},
		{"a destroy across several units", destroy, " · Yes destroys 28 resources across 4 units"},
		{"output changes alone, in no unit", outputs, " · Yes applies the output changes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := flow.OneLine(tt.b); !strings.HasSuffix(got, tt.want) {
				t.Errorf("OneLine() = %q, want it to end %q", got, tt.want)
			}
		})
	}
}

// 86.3, 86.11: the one-line summary counts amber flags verb first, each
// count with its noun, its destroys "other" resources only beside a red
// flag that deletes one already.
func TestTheOneLineSummaryCountsAmberFlagsByWhatTheyDo(t *testing.T) {
	t.Parallel()
	k7f2 := briefOf(t, seamtest.K7F2())
	amberOnly := k7f2
	amberOnly.Summary.Flags = slices.DeleteFunc(slices.Clone(k7f2.Summary.Flags), func(f seam.Flag) bool { return f.Level == seam.FlagLevelRed })
	tests := []struct {
		name string
		b    flow.Brief
		want string
	}{
		{"beside a red replace", k7f2, " · ▲ destroys 2 other resources, reverts 1 resource changed outside OpenTofu · "},
		{"alone", amberOnly, " · ▲ destroys 2 resources, reverts 1 resource changed outside OpenTofu · "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := flow.OneLine(tt.b); !strings.Contains(got, tt.want) {
				t.Errorf("OneLine() = %q, want it to hold %q", got, tt.want)
			}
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
