package flow

import (
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
)

// close settles the run's close (decision 70.3): a blank row, one line for
// how the run ended, the tools' diagnostic where a unit failed and its
// round's risks didn't print it, then its next steps.
func (v *View) close(s *sheet, ev seam.RunFinished, at time.Time) {
	v.space(s)
	mark, facts, pen := v.closing(ev, at)
	gs := make([]group, len(facts))
	for i, f := range facts {
		gs[i] = group{ink.S(f, pen)}
	}
	s.line().Put(1, mark.Text, mark.Pen)
	s.groups(3, gs, PartedBy(ink.S(" · ", pen)))
	if ev.End == seam.StateFailed {
		for _, u := range v.units {
			if u.failure != nil && len(u.failure.Diagnostic) > 0 && !u.diagnosed {
				s.gap(1)
				diagnostic(s, trimBlank(u.failure.Diagnostic))
			}
		}
	}
	v.commands(s, ev)
}

// closing is a close's mark, facts and pen for how the run ended: when,
// what applied, and the run's time. What applied counts a change for each
// resource (Applied), where the run's totals count each kind: a resource
// moved and changed is one change, as OpenTofu's Plan line says.
func (v *View) closing(ev seam.RunFinished, at time.Time) (ink.Span, []string, ink.Pen) {
	took := Elapsed(ev.Duration)
	n := Applied(ev.Results)
	switch ev.End {
	case seam.StateDone:
		if v.run.Verb == config.VerbPlan && !v.offerTaken() {
			return markApplied, v.doneFacts("planned", at, v.plannedWords(), took), ink.Plain
		}
		verb := "applied"
		if v.run.Verb == config.VerbDestroy {
			verb = "destroyed"
		}
		return markApplied, v.doneFacts(verb, at, v.appliedChanges(n), took), ink.Plain
	case seam.StateFailed:
		return markFailed, append(v.failedFacts(ev, at, n), took), ink.RedBold
	case seam.StateCancelled:
		when, by := at, seam.By("")
		if v.cancel != nil {
			when = v.cancel.Time
			if c, ok := v.cancel.Event.(seam.CancelRequested); ok {
				by = c.By
			}
		}
		return ink.S("■", ink.YellowPen), []string{"cancelled " + v.byAt(when, by), appliedWords(n), took}, ink.Plain
	case seam.StateRejected:
		return ink.S("■", ink.YellowPen), []string{"rejected " + v.byAt(v.answeredAt(at)), appliedWords(n), took}, ink.Plain
	case seam.StateExpired:
		return ink.S("◷", ink.Faint), append(v.expiredFacts(at, n), took), ink.Plain
	case seam.StatePlanning, seam.StatePlanned, seam.StateWaiting, seam.StateSigningIn, seam.StateApplying,
		seam.StateDestroying, seam.StateCancelling:
	}
	return markQuiet, []string{string(ev.End) + " " + Clock(at, v.opt.Zone), took}, ink.Plain
}

// expiredFacts are an expired run's facts but its time: when and how far
// its round had come, with what applied before it where its round wasn't
// approved, or where any did.
func (v *View) expiredFacts(at time.Time, n int) []string {
	l := v.lapsed
	if v.run.Verb == config.VerbPlan && !v.offerTaken() {
		l = seam.LapsePlan
	}
	facts := Expired(Clock(at, v.opt.Zone), l)
	if l == seam.LapseUnapproved || l != seam.LapsePlan && n > 0 {
		facts = append(facts, appliedWords(n))
	}
	return facts
}

// Expired are an expired round's facts, the same wherever one is told: it
// expired, at at where at isn't empty, and how far it had come (decision
// 87.6).
func Expired(at string, l seam.Lapse) []string {
	expired := "expired"
	if at != "" {
		expired += " " + at
	}
	switch l {
	case seam.LapsePlan:
		return []string{"plan " + expired + ", not applied"}
	case seam.LapseApproved:
		return []string{expired, "approved, not applied"}
	case seam.LapseSigningIn:
		return []string{expired, "waiting for the delete sign-in"}
	case seam.LapseUnapproved:
	}
	return []string{expired + ", not approved"}
}

// lapseOf is how far the round had come as answer a came to a question
// already answered: an expiry after its approval.
func (v *View) lapseOf(a seam.Answer) seam.Lapse {
	switch {
	case a != seam.AnswerExpired:
		return seam.LapseUnapproved
	case v.signingIn:
		return seam.LapseSigningIn
	}
	return seam.LapseApproved
}

// failedFacts are a failed run's facts but its time: when, the units that
// failed or else what the run was doing as its process stopped, and how
// many changes applied where any did.
func (v *View) failedFacts(ev seam.RunFinished, at time.Time, n int) []string {
	var names []string
	for _, u := range v.units {
		if u.status == statusFailed {
			names = append(names, v.name(u.path))
		}
	}
	facts := []string{"failed " + Clock(at, v.opt.Zone)}
	switch {
	case len(names) > 0:
		facts = append(facts, andList(names)+" failed")
	case ev.StoppedWhile != "":
		facts = append(facts, "the run stopped while "+stoppedWords(ev.StoppedWhile))
	}
	if n > 0 {
		facts = append(facts, appliedWords(n))
	}
	return facts
}

// stoppedWords are what a run was doing, in state, as its process stopped.
func stoppedWords(state seam.State) string {
	switch state {
	case seam.StatePlanned:
		return "its plan could still be applied"
	case seam.StateWaiting:
		return "waiting for approval"
	case seam.StateSigningIn:
		return "waiting for the delete sign-in"
	case seam.StatePlanning, seam.StateApplying, seam.StateDestroying, seam.StateCancelling, seam.StateDone,
		seam.StateFailed, seam.StateCancelled, seam.StateRejected, seam.StateExpired:
	}
	return string(state)
}

// doneFacts are a done run's facts: what it did and when, how much, and
// its time.
func (v *View) doneFacts(verb string, at time.Time, much, took string) []string {
	return []string{verb + " " + Clock(at, v.opt.Zone), much, took}
}

// plannedWords are how much a plan that ended planned: how many changes,
// a change for each resource, as its question counts them, its outputs'
// changes where it has no other, or no changes.
func (v *View) plannedWords() string {
	n, outputs := 0, false
	for _, u := range v.units {
		n += len(u.changes)
		outputs = outputs || u.outputs
	}
	return changesWords(n, outputs)
}

// appliedChanges are how much a done apply applied: its n changes, the
// outputs' changes of the units it applied where it has no other, or no
// changes.
func (v *View) appliedChanges(n int) string {
	outputs := false
	for _, u := range v.units {
		outputs = outputs || u.status == statusApplied && u.outputs
	}
	return changesWords(n, outputs)
}

// changesWords are n changes as a close counts them: none as output
// changes where outputs change, else as no changes.
func changesWords(n int, outputs bool) string {
	switch {
	case n > 0:
		return Plural(n, "change", "changes")
	case outputs:
		return "output changes"
	}
	return "no changes"
}

// appliedWords are how many changes a run that ended early applied.
func appliedWords(n int) string {
	if n == 0 {
		return "nothing applied"
	}
	return Plural(n, "change", "changes") + " applied"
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

// commands are a close's next steps, each its lead and its command, as
// every ending writes them (decision 86).
func (v *View) commands(s *sheet, ev seam.RunFinished) {
	run := v.run
	if v.offerTaken() {
		run.Verb = config.VerbApply
	}
	steps := make([]step, len(ev.Next))
	for i, st := range ev.Next {
		steps[i] = step{Lead(ev.End, st.Kind, Applied(ev.Results)), seam.StepCommand(st.Kind, run, v.target(v.run.Target))}
	}
	writeSteps(s, steps)
}

// trimBlank is lines without the blank lines at either end.
func trimBlank(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// step is a next step: what it's for, and its command.
type step struct {
	lead, command string
}

// writeSteps writes next steps after a blank row, where there are any:
// next, each step's lead, then its command, cyan, alone on its line.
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
// rows as they stand, then a line saying the run goes on, and where to
// follow it; or where the run waits on the person, in the question's
// place, what it waits for, and where to approve it.
func (v *View) Detach(at time.Time, width int) []ink.Row {
	defer func() { v.detaching = false }()
	if v.waitsOnPerson() {
		s := newSheet(v.form(width))
		v.space(s)
		v.waitsLine(s, &at)
		return v.settled(s)
	}
	return v.goesOn(at, width, group{ink.S("you stopped watching at "+Clock(at, v.opt.Zone), ink.Faint)})
}

// goesOn is the rows that settle where the view stops following a run
// still going, at at: the live rows as they stand, then a line saying,
// after before, that the run goes on, and where to watch it.
func (v *View) goesOn(at time.Time, width int, before ...group) []ink.Row {
	s := newSheet(v.form(width))
	if v.phase.live {
		v.settleBlock(s, Tick{Now: at})
	}
	v.space(s)
	code := string(v.run.Code)
	s.groups(1, append(before, group{ink.S(code+" is still running", ink.Faint)}))
	what := string(v.run.Verb)
	switch {
	case v.phase.kind == seam.PhasePlan && !v.roundApproved():
		what = "plan"
	case v.offerTaken():
		what = string(config.VerbApply)
	}
	writeSteps(s, []step{{"watch the " + what, seam.StepCommand(seam.StepKindWatch, v.run, "")}})
	v.phase.live = false
	return v.settled(s)
}

// roundApproved reports whether the round under way has its question
// approved, its sign-in done where it needed one: the apply comes next,
// though it hasn't started.
func (v *View) roundApproved() bool {
	if v.answer == nil || v.signingIn {
		return false
	}
	a, ok := v.answer.Event.(seam.Answered)
	return ok && a.Answer == seam.AnswerApproved && a.Question.Round == v.round
}

// waitsOnPerson reports whether the run waits on a person now: for the
// answer to its question, or for the delete sign-in after its approval.
func (v *View) waitsOnPerson() bool { return (v.question != nil || v.signingIn) && !v.finished }

// Waiting reports whether the run waits on a person this view can't ask,
// as where it reads no keys.
func (v *View) Waiting() bool { return v.waitsOnPerson() && v.opt.KeysUnread }

// Waits is the rows that settle where the run waits on a person and this
// view can't ask: what it waits for and until when, then where to see it
// in full and approve it.
func (v *View) Waits(width int) []ink.Row {
	s := newSheet(v.form(width))
	v.space(s)
	v.waitsLine(s, nil)
	return v.settled(s)
}

// NeedWords is what a question waits for.
func NeedWords(n seam.Need) string {
	switch n {
	case seam.NeedClickAndSignin:
		return "your approval, then your delete sign-in"
	case seam.NeedClick, seam.NeedNone:
	}
	return "your approval"
}

// settled is the rows s laid out, as they settle.
func (v *View) settled(s *sheet) []ink.Row {
	rows := s.done()
	if len(rows) > 0 {
		v.blankAbove = rows[len(rows)-1].Width() == 0
	}
	return rows
}
