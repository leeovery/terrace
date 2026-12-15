package flow

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// The renderer owns every word a run's view says: the events carry facts,
// and these word them (design/terminal-ui.md, "The output seam").

// Duration reads a duration as the views give one: 4.1s under a minute, to
// a tenth; 1m 22s from a minute, the seconds in two digits; 1h 05m from an
// hour. A part is never rounded up.
func Duration(d time.Duration) string {
	d = max(d, 0)
	switch {
	case d < time.Minute:
		tenths := d / (100 * time.Millisecond)
		return fmt.Sprintf("%d.%ds", tenths/10, tenths%10)
	case d < time.Hour:
		return fmt.Sprintf("%dm %02ds", d/time.Minute, d%time.Minute/time.Second)
	}
	return fmt.Sprintf("%dh %02dm", d/time.Hour, d%time.Hour/time.Minute)
}

// Elapsed reads how long a unit or a run has taken, as its row and its
// close give it (decision 70): whole seconds under a minute, the clock
// standing still between them, then as Duration.
func Elapsed(d time.Duration) string {
	if d = max(d, 0); d < time.Minute {
		return fmt.Sprintf("%ds", d/time.Second)
	}
	return Duration(d)
}

// Countdown reads how long is left until a time, as the views count down
// to one: 40s under a minute, 52m under an hour, then 1h 05m. A part is
// never rounded up.
func Countdown(d time.Duration) string {
	d = max(d, 0)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", d/time.Second)
	case d < time.Hour:
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return fmt.Sprintf("%dh %02dm", d/time.Hour, d%time.Hour/time.Minute)
}

// Age reads how long ago something was, d: in minutes under an hour, hours
// under a day, days under two weeks but for a whole week, as the frames
// read seven days, then weeks, each whole and never rounded up.
func Age(d time.Duration) string {
	const day, week = 24 * time.Hour, 7 * 24 * time.Hour
	d = max(d, 0)
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", d/time.Minute)
	case d < day:
		return fmt.Sprintf("%dh ago", d/time.Hour)
	case d < 2*week && d/day != 7:
		return fmt.Sprintf("%dd ago", d/day)
	}
	return fmt.Sprintf("%dw ago", d/week)
}

// clockLayout is a clock time: the local 24-hour clock.
const clockLayout = "15:04"

// Clock reads t as a clock time in zone.
func Clock(t time.Time, zone *time.Location) string { return t.In(zone).Format(clockLayout) }

// ClockOn reads t as a clock time in zone, with its day where it isn't
// on's, the day it's read against: a time to come is never an age.
func ClockOn(t, on time.Time, zone *time.Location) string {
	ty, tm, td := t.In(zone).Date()
	ny, nm, nd := on.In(zone).Date()
	if ty == ny && tm == nm && td == nd {
		return Clock(t, zone)
	}
	return t.In(zone).Format("Mon 2 Jan " + clockLayout)
}

// Lead is what a next step of kind k is for, after a run that ended as end,
// having applied as many changes as applied (design/terminal-ui.md,
// "Next", "The close").
func Lead(end seam.State, k seam.StepKind, applied int) string {
	switch k {
	case seam.StepKindShow:
		if end == seam.StateCancelled && applied > 0 {
			return "see what applied, and the log"
		}
		return "see each unit's changes, and the log"
	case seam.StepKindLog:
		return "read the whole log"
	case seam.StepKindWatch:
		return "watch the run"
	case seam.StepKindPlan:
		return "plan it again, to apply it"
	case seam.StepKindAgain:
		return againLead(end)
	}
	return ""
}

func againLead(end seam.State) string {
	switch end {
	case seam.StateFailed:
		return "once it's fixed, run it again: it plans the whole target afresh"
	case seam.StateCancelled:
		return "run it again: it plans the whole target afresh"
	case seam.StateRejected:
		return "once the change is reworked, run it again"
	case seam.StateExpired:
		return "run it again, to plan afresh"
	case seam.StatePlanning, seam.StatePlanned, seam.StateWaiting, seam.StateSigningIn, seam.StateApplying,
		seam.StateDestroying, seam.StateCancelling, seam.StateDone:
	}
	return "run it again"
}

// Applied is how many changes results applied, a change for each
// resource, as the question asked and each unit's result counts them.
func Applied(results []seam.Result) int {
	n := 0
	for _, r := range results {
		n += r.Applied
	}
	return n
}

// Who is who started a run, or answered it, as a view says it.
func Who(by seam.By) string {
	if by == seam.ByAgent {
		return "the agent"
	}
	return "you"
}

// Plural is n of a thing, its word one or many by n.
func Plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// SignInMissing says a run's question can't be approved: the delete
// sign-in its tier names wasn't set up when it started (5.1.6).
const SignInMissing = "can't be approved: its delete sign-in wasn't set up"

// signInMissingSteps are what get past SignInMissing for run, whose target
// commands write as target: where to see how to set the sign-in up, then
// the command that plans it again.
func signInMissingSteps(run seam.RunStarted, target string) []step {
	return []step{
		{"see how to set it up", "terrace accounts"},
		{"then plan it again", seam.StepCommand(seam.StepKindAgain, run, target)},
	}
}

// purpose is what st is for, as a line above its command says it: to see
// how, or then, to plan again.
func (st step) purpose() string {
	if rest, ok := strings.CutPrefix(st.lead, "then "); ok {
		return "then, to " + rest
	}
	return "to " + st.lead
}

// Destroyed is what approving the round sum sums up destroys, which every
// approval leads with: the resources its apply deletes, replacements
// among them, counted; empty where it deletes none.
func Destroyed(sum seam.Summary) string {
	gone := len(sum.Applying().Deletions())
	if gone == 0 {
		return ""
	}
	return Plural(gone, "resource", "resources") + " will be destroyed"
}

func itoa(n int) string { return strconv.Itoa(n) }

// andList is items as a sentence lists them: a, b and c.
func andList(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// ChangeMark is a change's mark, and the pen it's drawn in.
func ChangeMark(k seam.ChangeKind) ink.Span {
	switch k {
	case seam.ChangeKindAdd:
		return ink.S("+", ink.GreenPen)
	case seam.ChangeKindChange:
		return ink.S("~", ink.Plain)
	case seam.ChangeKindReplace:
		return ink.S("±", ink.RedPen)
	case seam.ChangeKindDestroy:
		return ink.S("-", ink.RedPen)
	case seam.ChangeKindImport:
		return ink.S("←", ink.CyanPen)
	case seam.ChangeKindMove:
		return ink.S("→", ink.CyanPen)
	case seam.ChangeKindForget:
		return ink.S("⊖", ink.CyanPen)
	}
	return ink.S("?", ink.Plain)
}

// notDone is what a change that didn't apply left undone, as a failed
// unit's words say it.
func notDone(k seam.ChangeKind) string {
	switch k {
	case seam.ChangeKindAdd:
		return "not created"
	case seam.ChangeKindChange:
		return "not changed"
	case seam.ChangeKindReplace:
		return "not replaced"
	case seam.ChangeKindDestroy:
		return "not destroyed"
	case seam.ChangeKindImport:
		return "not imported"
	case seam.ChangeKindMove:
		return "not moved"
	case seam.ChangeKindForget:
		return "not removed from state"
	}
	return "not applied"
}

// waits is why a unit waits for the next round, as a view says it: the
// facts of its reason, with the units it names.
func waits(w *seam.Wait, name func(unit.Path) string) string {
	from := make([]string, len(w.From))
	for i, p := range w.From {
		from[i] = name(p)
	}
	units := andList(from)
	switch w.Reason {
	case seam.WaitReasonMockOutputs:
		return "needs " + units + " applied first"
	case seam.WaitReasonOutputChange:
		return "reads the new outputs of " + units
	case seam.WaitReasonDependency:
		if len(from) > 1 {
			return "needs " + units + ", which wait"
		}
		return "needs " + units + ", which waits"
	case seam.WaitReasonStale:
		return "OpenTofu found its plan stale"
	}
	return "waits for " + units
}
