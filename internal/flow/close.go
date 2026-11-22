package flow

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// The columns of a close's rows: a label, and its value, which wraps
// under itself.
const (
	closeLabel = 3
	closeValue = 16
)

// closeRow is a row of a run's close: a faint label, and its value as
// groups.
type closeRow struct {
	label string
	value []group
}

// close settles the run's close, then its next steps (design/terminal-ui.md,
// "The close").
func (v *View) close(s *sheet, ev seam.RunFinished, at time.Time) {
	if !v.blankAbove {
		s.gap(1)
	}
	head, rows := v.closing(ev, at, s.f)
	head.write(s)
	for _, r := range rows {
		s.line().Put(closeLabel, r.label, ink.Faint)
		s.groups(closeValue, r.value)
	}
	v.next(s, ev)
}

// closeHead is a close's first line: its mark, the code and how the run
// ended, and the run's time at the right edge where anything ran.
type closeHead struct {
	mark   ink.Span
	groups []group
	time   string
}

func (h closeHead) write(s *sheet) {
	row := s.line()
	row.Put(1, h.mark.Text, h.mark.Pen)
	end := s.f.end()
	if h.time != "" {
		row.Right(end, ink.S(h.time, ink.Faint))
		end -= ink.Width(h.time) + 2
	}
	s.groups(3, h.groups, FirstEnd(end))
}

// closing is the close's head and rows for how the run ended.
func (v *View) closing(ev seam.RunFinished, at time.Time, f form) (closeHead, []closeRow) {
	code := string(v.run.Code)
	took := Duration(ev.Duration)
	round := v.roundOf(ev)
	switch ev.End {
	case seam.StateDone:
		if v.run.Verb == config.VerbPlan && !v.offerTaken() {
			head := []group{{ink.S(code+" planned", ink.Bold)}}
			if !v.changesPlanned() {
				head = append(head, group{ink.S("no changes", ink.Plain)})
			}
			return closeHead{markApplied, head, took}, v.unchangedRow(ev)
		}
		head := []group{{ink.S(code+" done", ink.Bold)}}
		if ev.Rounds > 1 {
			head = append(head, group{ink.S(strconv.Itoa(ev.Rounds)+" rounds", ink.Plain)})
		}
		return closeHead{markApplied, head, took}, v.resultRows(ev, f)
	case seam.StateFailed:
		head := append([]group{{ink.S(code+" failed", ink.RedBold)}}, round...)
		return closeHead{ink.S("✗", ink.RedBold), head, took}, v.resultRows(ev, f)
	case seam.StateCancelled:
		when, by := at, seam.By("")
		if v.cancel != nil {
			when = v.cancel.Time
			if c, ok := v.cancel.Event.(seam.CancelRequested); ok {
				by = c.By
			}
		}
		head := append([]group{{ink.S(code+" cancelled "+v.byAt(when, by), ink.Bold)}}, round...)
		return closeHead{ink.S("■", ink.Faint), head, took}, v.resultRows(ev, f)
	case seam.StateRejected:
		head := []group{{ink.S(code+" rejected "+v.byAt(v.answeredAt(at)), ink.Bold)}}
		return closeHead{mark: ink.S("■", ink.Faint), groups: head}, v.notApplied(ev, f)
	case seam.StateExpired:
		head := []group{{ink.S(code+" expired "+Clock(at, v.opt.Zone), ink.Bold)}}
		if v.run.Verb != config.VerbPlan {
			head = append(head, group{ink.S("not approved", ink.Plain)})
		}
		return closeHead{mark: ink.S("◷", ink.Faint), groups: head}, v.notApplied(ev, f)
	case seam.StatePlanning, seam.StatePlanned, seam.StateWaiting, seam.StateSigningIn, seam.StateApplying,
		seam.StateDestroying, seam.StateCancelling:
	}
	return closeHead{mark: ink.S("·", ink.Faint), groups: []group{{ink.S(code+" "+string(ev.End), ink.Bold)}}, time: took}, nil
}

// changesPlanned reports whether any unit's plan has changes to apply.
func (v *View) changesPlanned() bool {
	for _, p := range v.planned {
		if len(p.Changes) > 0 || len(p.Outputs) > 0 {
			return true
		}
	}
	return false
}

// roundOf is the round a close names, where the run has more than one.
func (v *View) roundOf(ev seam.RunFinished) []group {
	if ev.Rounds <= 1 {
		return nil
	}
	return []group{{ink.S("round "+strconv.Itoa(ev.Round)+" of "+strconv.Itoa(ev.Rounds), ink.Plain)}}
}

// byAt is when, and by whom where it's known, as a close says it.
func (v *View) byAt(when time.Time, by seam.By) string {
	if by == "" {
		return Clock(when, v.opt.Zone)
	}
	return Clock(when, v.opt.Zone) + " by " + Who(by)
}

// answeredAt is when the run's last question was answered and by whom,
// at where none was.
func (v *View) answeredAt(at time.Time) (time.Time, seam.By) {
	if v.answer == nil {
		return at, ""
	}
	a, _ := v.answer.Event.(seam.Answered)
	return v.answer.Time, a.By
}

// offerTaken reports whether the run is a plan whose offer was taken,
// which applies as an apply does.
func (v *View) offerTaken() bool { return v.run.Verb == config.VerbPlan && v.taken }

// resultRows are a close's rows from the run's results: what applied,
// what failed, what didn't run and wasn't reached, and what's unchanged.
func (v *View) resultRows(ev seam.RunFinished, f form) []closeRow {
	by := map[seam.Outcome][]seam.Result{}
	for _, r := range ev.Results {
		by[r.Outcome] = append(by[r.Outcome], r)
	}
	var rows []closeRow
	if r, ok := v.appliedRow(by[seam.OutcomeApplied], by[seam.OutcomeFailed], ev.Totals, f); ok {
		rows = append(rows, r)
	}
	rows = append(rows, labelled("failed", v.failedValues(by[seam.OutcomeFailed]))...)
	rows = append(rows, labelled("didn't run", v.didntRun(by[seam.OutcomeSkipped], by[seam.OutcomeCancelled]))...)
	rows = append(rows, labelled("not reached", v.notReached(by[seam.OutcomeNotReached]))...)
	rows = append(rows, labelled("unknown", v.unknown(by[seam.OutcomeUnknown]))...)
	return append(rows, v.unchangedRow(ev)...)
}

// labelled is a row for each value, the label on the first alone.
func labelled(label string, values [][]group) []closeRow {
	rows := make([]closeRow, len(values))
	for i, val := range values {
		rows[i] = closeRow{value: val}
		if i == 0 {
			rows[i].label = label
		}
	}
	return rows
}

// appliedRow is how many units applied in full, those that applied in part
// by name, and the totals of what applied: on one line where it fits.
func (v *View) appliedRow(full, failed []seam.Result, totals seam.Totals, f form) (closeRow, bool) {
	var part []string
	for _, r := range failed {
		if r.Applied > 0 {
			part = append(part, v.name(r.Unit))
		}
	}
	if len(full) == 0 && len(part) == 0 {
		return closeRow{}, false
	}
	counted := CountSpans(totals)
	two := ink.S("  ", ink.Plain)
	if len(part) == 0 {
		one := append(group{ink.S(units(len(full)), ink.Plain), two}, counted...)
		if closeValue+ink.SpansWidth(one) <= f.end() {
			return closeRow{"applied", []group{one}}, true
		}
		return closeRow{"applied", []group{{ink.S(units(len(full)), ink.Plain)}, counted}}, true
	}
	names := strings.Join(part, ", ")
	one := append(group{
		ink.S(units(len(full)), ink.Plain), ink.S(" in full, ", ink.Faint), ink.S(names, ink.Plain),
		ink.S(" in part", ink.Faint), two,
	}, counted...)
	if closeValue+ink.SpansWidth(one) <= f.end() {
		return closeRow{"applied", []group{one}}, true
	}
	return closeRow{"applied", []group{
		{ink.S(units(len(full)), ink.Plain), ink.S(" in full", ink.Faint)},
		{ink.S(names, ink.Plain), ink.S(" in part", ink.Faint)},
		counted,
	}}, true
}

// failedValues are each failed unit, red, and what it left: the changes
// that didn't apply, and where a replacement didn't, that the old resource
// stands.
func (v *View) failedValues(failed []seam.Result) [][]group {
	var out [][]group
	for _, r := range failed {
		var said []string
		for _, c := range r.NotApplied {
			words := ink.Verbatim(c.Address) + " " + notDone(c.Kind)
			if c.Kind == seam.ChangeKindReplace && slices.Contains(r.Standing, c.Address) {
				words += "; the old one is in place"
			}
			said = append(said, words)
		}
		if len(said) == 0 && r.Planned > 0 {
			said = append(said, appliedOf(r.Applied, r.Planned))
		}
		val := []group{{ink.S(v.name(r.Unit), ink.RedPen)}}
		if len(said) > 0 {
			val = append(val, group{ink.S(strings.Join(said, "; "), ink.Plain)})
		}
		out = append(out, val)
	}
	return out
}

// didntRun are the units that didn't run: those that needed a failed unit,
// by the unit they needed, and those cancelled before they started.
func (v *View) didntRun(skipped, cancelled []seam.Result) [][]group {
	var out [][]group
	for _, needs := range firstSeen(skipped, func(r seam.Result) unit.Path { return r.Needs }) {
		var names []string
		for _, r := range skipped {
			if r.Needs == needs {
				names = append(names, v.name(r.Unit))
			}
		}
		why := "needs " + v.name(needs)
		if len(names) > 1 {
			why = "each " + why
		}
		out = append(out, []group{{ink.S(strings.Join(names, ", "), ink.Plain)}, {ink.S(why, ink.Faint)}})
	}
	if len(cancelled) > 0 {
		out = append(out, []group{{ink.S(units(len(cancelled)), ink.Plain)}, {ink.S("cancelled before they started", ink.Faint)}})
	}
	return out
}

// notReached are the units in a round the run never reached, by why.
func (v *View) notReached(results []seam.Result) [][]group {
	why := func(r seam.Result) string {
		switch {
		case r.Mocks != nil:
			return "its plan read mock outputs no round makes real"
		case r.Unreached == seam.StateCancelled:
			return "cancelled before round " + strconv.Itoa(r.Round)
		case r.Unreached == seam.StateFailed && r.Round > 1:
			return "round " + strconv.Itoa(r.Round) + " starts only after a clean round " + strconv.Itoa(r.Round-1)
		}
		return "the run ended " + string(r.Unreached) + " before it"
	}
	var out [][]group
	for _, reason := range firstSeen(results, why) {
		var names []string
		for _, r := range results {
			if why(r) == reason {
				names = append(names, v.name(r.Unit))
			}
		}
		out = append(out, []group{{ink.S(strings.Join(names, ", "), ink.Plain)}, {ink.S(reason, ink.Faint)}})
	}
	return out
}

// unknown are the units a run that didn't end cleanly can't say the
// outcome of, which may have applied.
func (v *View) unknown(results []seam.Result) [][]group {
	if len(results) == 0 {
		return nil
	}
	names := make([]string, len(results))
	killed := false
	for i, r := range results {
		names[i] = v.name(r.Unit)
		killed = killed || r.Why == seam.UnknownWhyKilled
	}
	why := "may have applied"
	if killed {
		why = "the run was killed, so they may have applied"
	}
	return [][]group{{{ink.S(strings.Join(names, ", "), ink.Plain)}, {ink.S(why, ink.Faint)}}}
}

// notApplied are a close's rows where the run ended before it applied:
// what its plan would have applied, and what's unchanged.
func (v *View) notApplied(ev seam.RunFinished, f form) []closeRow {
	var rows []closeRow
	if v.summary != nil && len(v.summary.Units) > 0 {
		one := append(group{ink.S(units(len(v.summary.Units)), ink.Plain), ink.S("  ", ink.Plain)},
			CountSpans(v.summary.Totals())...)
		val := []group{one}
		if closeValue+ink.SpansWidth(one) > f.end() {
			val = []group{{ink.S(units(len(v.summary.Units)), ink.Plain)}, CountSpans(v.summary.Totals())}
		}
		rows = append(rows, closeRow{"not applied", val})
	}
	return append(rows, v.unchangedRow(ev)...)
}

// unchangedRow is how many units are unchanged, faint, where any are.
func (v *View) unchangedRow(ev seam.RunFinished) []closeRow {
	n := len(ev.Unchanged)
	if n == 0 && v.summary != nil {
		n = len(v.summary.Unchanged)
	}
	if n == 0 {
		return nil
	}
	return []closeRow{{"unchanged", []group{{ink.S(units(n), ink.Faint)}}}}
}

// firstSeen are the keys of results in the order each is first seen.
func firstSeen[K comparable](results []seam.Result, keyOf func(seam.Result) K) []K {
	var out []K
	for _, r := range results {
		if k := keyOf(r); !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

// next settles a close's next steps: what each is for, then its command,
// cyan, alone on its line, never cut or wrapped.
func (v *View) next(s *sheet, ev seam.RunFinished) {
	steps := make([]step, len(ev.Next))
	run := v.run
	if v.offerTaken() {
		run.Verb = config.VerbApply
	}
	for i, st := range ev.Next {
		steps[i] = step{Lead(ev.End, st.Kind), seam.StepCommand(st.Kind, run, v.target(v.run.Target))}
	}
	writeSteps(s, steps)
}

// step is a next step: what it's for, and its command.
type step struct {
	lead, command string
}

// writeSteps writes next steps after a blank row, where there are any.
func writeSteps(s *sheet, steps []step) {
	if len(steps) == 0 {
		return
	}
	if s.y == 0 || s.at(s.y-1).Width() > 0 {
		s.gap(1)
	}
	s.line().Put(1, "next", ink.Bold)
	s.next()
	for _, st := range steps {
		for _, line := range ink.Wrap(st.lead, s.f.end()-3) {
			s.line().Put(3, line, ink.Plain)
			s.next()
		}
		s.line().Put(5, st.command, ink.CyanPen)
		s.next()
	}
}

// Detach is the rows that settle as the person detaches at at: the live
// block cleared to a line saying the run goes on, then where to follow it;
// or where the run waits on the person, what it waits for, and where to
// approve it.
func (v *View) Detach(at time.Time, width int) []ink.Row {
	s := newSheet(v.form(width))
	defer func() { v.detaching = false }()
	if v.waitsOnPerson() {
		v.detachWaiting(s, &at)
		return v.settled(s)
	}
	if !v.blankAbove {
		s.gap(1)
	}
	code := string(v.run.Code)
	s.groups(1, []group{{ink.S(code+" still running", ink.Faint)}, {ink.S("detached "+Clock(at, v.opt.Zone), ink.Faint)}})
	what := string(v.run.Verb)
	switch {
	case v.phase.kind == seam.PhasePlan:
		what = "plan"
	case v.offerTaken():
		what = string(config.VerbApply)
	}
	writeSteps(s, []step{{"follow the " + what, seam.StepCommand(seam.StepKindWatch, v.run, "")}})
	v.detaching = false
	v.phase.live = false
	return v.settled(s)
}

// waitsOnPerson reports whether the run waits on a person now: for the
// answer to its question, or for the sign-in after the click.
func (v *View) waitsOnPerson() bool { return (v.question != nil || v.signingIn) && !v.finished }

// Waiting reports whether the run waits on a person this view can't ask,
// as where it reads no keys.
func (v *View) Waiting() bool { return v.waitsOnPerson() && v.opt.KeysUnread }

// Waits is the rows that settle where the run waits on a person and this
// view can't ask: what it waits for and until when, then where to see it
// in full and approve it.
func (v *View) Waits(width int) []ink.Row {
	s := newSheet(v.form(width))
	if !v.blankAbove {
		s.gap(1)
	}
	v.waitsLine(s, nil)
	return v.settled(s)
}

// NeedWords is what a question waits for.
func NeedWords(n seam.Need) string {
	switch n {
	case seam.NeedClickAndSignin:
		return "your click and sign-in"
	case seam.NeedClick, seam.NeedNone:
	}
	return "your click"
}

// settled is the rows s laid out, as they settle.
func (v *View) settled(s *sheet) []ink.Row {
	rows := s.done()
	if len(rows) > 0 {
		v.blankAbove = rows[len(rows)-1].Width() == 0
	}
	return rows
}
