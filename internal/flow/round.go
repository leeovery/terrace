package flow

import (
	"slices"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// printRound settles a round's plan as it prints at its question, once
// (decision 70.2): the run's title where it hasn't settled, and the line
// under it; each unit of the round with changes, with OpenTofu's own text
// of its plan, whole, and those that wait for a later round or failed;
// the units with no changes on one line, and those left out; then the
// risks, where there are any, and the agent's notes held for it.
func (v *View) printRound(s *sheet, sum seam.Summary, now time.Time) {
	v.space(s)
	if v.titled {
		factsLine(s, append(v.roundFacts(), v.plannedFacts(sum)...))
	} else {
		v.title(s, slices.Concat(v.roundFacts(), v.regionFacts(), v.plannedFacts(sum)))
		v.titled = v.showing()
	}
	s.gap(1)
	t := Tick{Now: now}
	us := v.shown()
	nameW := nameColumn(s.f, v.nameOf, us)
	for _, u := range us {
		v.settledRow(s, u, t, nameW)
		if u.status != statusPlanned {
			continue
		}
		v.planLines(s, u)
		s.gap(1)
	}
	v.space(s)
	v.noChangesSettled(s)
	for _, x := range sum.Excluded {
		v.excludedRow(s, x.Unit, x.Reason)
	}
	v.space(s)
	v.risks(s, sum)
}

// planLines are OpenTofu's text of a planned unit's plan, under its row;
// where it couldn't be read whole from what OpenTofu wrote, a faint line
// says so, and where to read it, so no unit with changes prints with
// nothing, or part of its plan, under it.
func (v *View) planLines(s *sheet, u *unitState) {
	if !u.planRead() {
		s.groups(3, []group{
			{ink.S("couldn't read this unit's plan from OpenTofu's output", ink.Faint)},
			{ink.S("read the whole log: terrace show "+string(v.run.Code)+" --log", ink.Faint)},
		})
		return
	}
	textLines(s, u.plan)
}

// textLines are lines of OpenTofu's plan text, in its colours, from
// column 3.
func textLines(s *sheet, lines []string) {
	for _, l := range lines {
		s.line().Run(3, planSpans(l)...)
		s.next()
	}
}

// title is the run's title, once (decision 70.1): terrace, its verb and
// target, and its code at the right edge; then facts, faint, on the line
// under it.
func (v *View) title(s *sheet, facts []string) {
	titleRow(s, v.run.Verb, v.target(v.run.Target), v.run.Code)
	factsLine(s, facts)
}

// titleRow writes a run's title on the sheet's row (decision 70):
// terrace, two spaces, the verb bold and the target, cut from its start
// where it doesn't fit, and the code bold at the right edge, where the run
// has one yet; a run being started has none until it's made (decision
// 85).
func titleRow(s *sheet, verb config.Verb, target string, code seam.Code) {
	row := s.line()
	x := row.Run(1, ink.S("terrace", ink.AccentBold), ink.S("  ", ink.Plain))
	room := s.f.end() - x - ink.Width(string(verb)) - 1
	if code != "" {
		row.Right(s.f.end(), ink.S(string(code), ink.Bold))
		room -= 2 + ink.Width(string(code))
	}
	row.Run(x, ink.S(string(verb), ink.Bold), ink.S(" "+ink.CutPath(target, room), ink.Plain))
	s.next()
}

// Title is the title of a run of verb over target, as the command that
// starts it writes the target, while its start's checks run: the run's
// title with no code, which it has once it's made (decision 85).
func Title(verb config.Verb, target string, width int) []ink.Row {
	s := newSheet(formAt(width))
	titleRow(s, verb, ink.Verbatim(target), "")
	return s.done()
}

// factsLine is facts, faint, parted by " · ", a fact that won't fit
// starting the next line.
func factsLine(s *sheet, facts []string) {
	gs := make([]group, len(facts))
	for i, f := range facts {
		gs[i] = group{ink.S(f, ink.Faint)}
	}
	s.groups(1, gs)
}

// startFacts are the line under the title before the round's plan is
// known: the round, where there's more than one, the tier, the region and
// when the run started.
func (v *View) startFacts() []string {
	return append(v.roundFacts(), v.runFacts()...)
}

// runFacts are the line under the title of the run as a whole: its tier,
// the region and when it started.
func (v *View) runFacts() []string {
	return slices.Concat([]string{"tier " + ink.Verbatim(string(v.run.Tier))}, v.regionFacts(),
		[]string{"started " + Clock(v.started, v.opt.Zone)})
}

// regionFacts are the folder every unit shares, which their names leave
// out (decision 32), where they leave one out, said once, on the line under
// the title. It's named a folder they're under, not a region: nothing says
// the folder is one.
func (v *View) regionFacts() []string {
	if r := ink.Verbatim(v.run.Region); r != "" {
		return []string{"under " + r}
	}
	return nil
}

// plannedFacts are when a round was planned, and when its plan expires,
// on the line over its plan after the round, where there's more than one:
// the title's line has the region too.
func (v *View) plannedFacts(sum seam.Summary) []string {
	facts := []string{"planned " + Clock(sum.PlannedAt, v.opt.Zone)}
	if !sum.ExpiresAt.IsZero() {
		facts = append(facts, "expires "+ClockOn(sum.ExpiresAt, sum.PlannedAt, v.opt.Zone))
	}
	return facts
}

func (v *View) roundFacts() []string {
	if v.rounds <= 1 {
		return nil
	}
	return []string{"round " + itoa(v.round) + " of " + itoa(v.rounds)}
}

// excludedRow is unit p, which Terragrunt gave reason for, what that made
// it and why, as the view shows it.
func (v *View) excludedRow(s *sheet, p unit.Path, reason string) {
	s.line().Put(1, "◌", ink.Faint)
	s.wrapSpans(3, 5, s.f.end(), []ink.Span{
		ink.S(v.name(p)+"  "+ExcludedLabel(reason), ink.Plain), sep, ink.S(ExcludedWhy(reason), ink.Faint),
	})
}

// risks are the round's flags it raises, most serious first, each on a
// line of its own as decision 22 words it, wrapping under itself: its
// mark, what it says, its unit, and its detail. A blank row follows them.
func (v *View) risks(s *sheet, sum seam.Summary) {
	n := 0
	raised := raises(sum)
	for _, f := range sorted(sum.Flags) {
		if !raised(f) {
			continue
		}
		v.risk(s, say(f, sum, v.name, raised))
		if u, ok := v.byPath[f.Unit]; ok && len(f.Diagnostic) > 0 {
			u.diagnosed = true
		}
		n++
	}
	if n > 0 {
		s.gap(1)
	}
}

func (v *View) risk(s *sheet, f said) {
	text := f.what
	if f.unit != "" {
		text += " (" + f.unit + ")"
	}
	if len(f.detail) > 0 {
		text += " · " + strings.Join(f.detail, " · ")
	}
	pen := ink.Plain
	switch f.level {
	case seam.FlagLevelRed, seam.FlagLevelError:
		pen = ink.RedPen
	case seam.FlagLevelAmber:
		pen = ink.YellowPen
	case seam.FlagLevelNote:
	}
	s.line().Put(1, f.mark.Text, f.mark.Pen)
	s.wrapSpans(3, 3, s.f.end(), []ink.Span{ink.S(text, pen)})
	diagnostic(s, f.diagnostic)
}

// diagnostic writes the tools' diagnostic as they wrote it, from column 3,
// every character kept, wrapping at a space where it can.
func diagnostic(s *sheet, lines []string) {
	for _, line := range lines {
		for _, part := range ink.HardWrap(ink.Verbatim(line), s.f.end()-3) {
			s.line().Put(3, part, ink.Plain)
			s.next()
		}
	}
}

// wrapped writes text from column x in pen, wrapping at its spaces within
// the line, a word longer than the line broken as a value is.
func wrapped(s *sheet, x int, text string, pen ink.Pen) {
	if text == "" {
		return
	}
	s.lay(x, x, s.f.end(), s.f.end(), []fact{{spans: []ink.Span{ink.S(text, pen)}}})
}

// note settles the agent's note, attached at at, where it lands, or holds
// it for the round's plan where none has printed yet: approve's view
// prints every note before the plan it opens at with that plan (9.3.1).
func (v *View) note(s *sheet, text string, at time.Time) {
	if v.holdsNotes() {
		v.notes = append(v.notes, heldNote{text, at})
		return
	}
	v.noteRows(s, text, at)
}

// holdsNotes reports whether a note attached now waits for the round's
// plan: the run plans with none printed yet, or the view hasn't come to
// the one it opens at. A run that applies with no approval prints no plan,
// and its notes print where they land.
func (v *View) holdsNotes() bool {
	return v.summary == nil && v.phase.kind == seam.PhasePlan || v.opt.From > 0 && !v.opened
}

// releaseNotes prints the notes held: with the plan they waited for, or
// where the plan ends, as the apply starts or the run closes, with no
// plan to print them with. approve's view, before the plan it opens at,
// prints none: it holds them for that one.
func (v *View) releaseNotes(s *sheet) {
	if v.opt.From > 0 && !v.opened {
		return
	}
	for _, n := range v.notes {
		v.noteRows(s, n.text, n.at)
	}
	v.notes = nil
}

// heldNote is a note held for the round's plan, and when it was attached.
type heldNote struct {
	text string
	at   time.Time
}

// noteRows are the agent's note, attached at at: its title and time, then
// its text behind a faint gutter, wrapped within the right edge, and a
// blank row.
func (v *View) noteRows(s *sheet, text string, at time.Time) {
	v.space(s)
	s.line().Run(1, ink.S("the agent's note", ink.Bold), ink.S("  ", ink.Plain), ink.S(Clock(at, v.opt.Zone), ink.Faint))
	s.next()
	for para := range strings.SplitSeq(text, "\n") {
		for _, line := range ink.Wrap(ink.Verbatim(para), s.f.end()-4) {
			row := s.line()
			row.Put(1, "│", ink.Faint)
			row.Put(3, line, ink.Plain)
			s.next()
		}
	}
	s.gap(1)
}

// raises reports which of round sum's flags its risks raise: not a unit's
// wait for the next round, which says so on its own row, nor the changes
// of a unit the round doesn't apply, raised with the round that does.
func raises(sum seam.Summary) func(seam.Flag) bool {
	applies := sum.Applies
	if len(applies) == 0 && sum.Needs != seam.NeedNone {
		applies = sum.ApplyUnits()
	}
	return func(f seam.Flag) bool {
		return f.Kind != seam.FlagKindNextRound && (!f.Kind.OfChange() || f.Unit.IsZero() || slices.Contains(applies, f.Unit))
	}
}
