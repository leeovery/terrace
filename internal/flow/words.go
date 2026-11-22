package flow

import (
	"fmt"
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

// estimate reads the engine's estimate of what's left, as coarse as an
// estimate is: whole seconds under a minute, else whole minutes.
func estimate(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("about %ds left", d.Round(time.Second)/time.Second)
	}
	return fmt.Sprintf("about %dm left", d.Round(time.Minute)/time.Minute)
}

// quietFor reads how long a running unit has written nothing: whole
// seconds under a minute, then as Duration.
func quietFor(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("quiet %ds", d/time.Second)
	}
	return "quiet " + Duration(d)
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

// Lead is what a next step of kind k is for, after a run that ended as end
// (design/terminal-ui.md, "Next", "The close").
func Lead(end seam.State, k seam.StepKind) string {
	switch k {
	case seam.StepKindShow:
		if end == seam.StateCancelled {
			return "what applied, and its log"
		}
		return "every unit, its changes and its log"
	case seam.StepKindLog:
		return "the whole log"
	case seam.StepKindWatch:
		return "follow the run"
	case seam.StepKindPlan:
		return "plan again to apply it"
	case seam.StepKindAgain:
		return againLead(end)
	}
	return ""
}

func againLead(end seam.State) string {
	switch end {
	case seam.StateFailed:
		return "once it's fixed, plan what's left and ask again"
	case seam.StateCancelled:
		return "plan what's left and ask again"
	case seam.StateRejected:
		return "once it's changed, plan and ask again"
	case seam.StateExpired:
		return "plan again and ask again"
	case seam.StatePlanning, seam.StatePlanned, seam.StateWaiting, seam.StateSigningIn, seam.StateApplying,
		seam.StateDestroying, seam.StateCancelling, seam.StateDone:
	}
	return "run it again"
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

func units(n int) string { return Plural(n, "unit", "units") }

// mark is a change's mark, and the pen it's drawn in.
func mark(k seam.ChangeKind) ink.Span {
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
	units := strings.Join(from, ", ")
	switch w.Reason {
	case seam.WaitReasonMockOutputs:
		return "planned against mock outputs from " + units
	case seam.WaitReasonOutputChange:
		return "reads outputs the apply of " + units + " changes"
	case seam.WaitReasonDependency:
		return "needs " + units + ", which waits"
	case seam.WaitReasonStale:
		return "OpenTofu found its plan stale"
	}
	return "waits for " + units
}
