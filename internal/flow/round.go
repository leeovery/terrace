package flow

import (
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
)

// printRound settles a round's plan as it prints at its question, once
// (decision 70.2): the run's title where it hasn't settled, and the line
// under it; each unit of the round with changes, with OpenTofu's own text
// of its plan, whole, and those that wait for a later round or failed;
// the units with no changes on one line, and those left out; then the
// risks, where there are any, and the agent's notes held for it.
func (v *View) printRound(s *sheet, sum seam.Summary, now time.Time) {
	facts := v.plannedFacts(sum)
	if v.titled {
		factsLine(s, facts)
	} else {
		v.space(s)
		v.title(s, facts)
		v.titled = v.showing()
	}
	s.gap(1)
	t := Tick{Now: now}
	us := v.shown()
	nameW := nameColumn(s.f, v.nameOf, us)
	for _, u := range us {
		*s.line() = v.row(s.f, u, t, false, nameW)
		s.next()
		if u.status != statusPlanned || len(u.plan) == 0 {
			continue
		}
		for _, l := range u.plan {
			s.line().Run(3, planSpans(l)...)
			s.next()
		}
		s.gap(1)
	}
	v.space(s)
	v.noChangesRow(s, v.phase.units)
	for _, x := range sum.Excluded {
		v.excludedRow(s, x)
	}
	v.space(s)
	v.risks(s, sum)
}

// title is the run's title, once (decision 70.1): terrace, its verb and
// target, and its code at the right edge; then facts, faint, on the line
// under it.
func (v *View) title(s *sheet, facts []string) {
	code := ink.S(string(v.run.Code), ink.Bold)
	row := s.line()
	row.Right(s.f.end(), code)
	x := row.Run(1, ink.S("terrace", ink.AccentBold), ink.S("  ", ink.Plain))
	verb := string(v.run.Verb)
	room := s.f.end() - x - ink.Width(verb) - 1 - 2 - ink.Width(code.Text)
	row.Run(x, ink.S(verb, ink.Bold), ink.S(" "+ink.CutPath(v.target(v.run.Target), room), ink.Plain))
	s.next()
	factsLine(s, facts)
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
	facts := v.roundFacts()
	facts = append(facts, "tier "+ink.Verbatim(string(v.run.Tier)))
	if r := ink.Verbatim(v.run.Region); r != "" {
		facts = append(facts, r)
	}
	return append(facts, "started "+Clock(v.started, v.opt.Zone))
}

// plannedFacts are the line over a round's plan: the round, where there's
// more than one, the region its units' names leave out (decision 32), when
// it was planned, and when it expires.
func (v *View) plannedFacts(sum seam.Summary) []string {
	facts := v.roundFacts()
	if r := ink.Verbatim(v.run.Region); r != "" {
		facts = append(facts, r)
	}
	facts = append(facts, "planned "+Clock(sum.PlannedAt, v.opt.Zone))
	if !sum.ExpiresAt.IsZero() {
		facts = append(facts, "expires "+Clock(sum.ExpiresAt, v.opt.Zone))
	}
	return facts
}

func (v *View) roundFacts() []string {
	if v.rounds <= 1 {
		return nil
	}
	return []string{"round " + itoa(v.round) + " of " + itoa(v.rounds)}
}

// excludedRow is a unit its exclude block leaves out, and why.
func (v *View) excludedRow(s *sheet, x seam.UnitExcluded) {
	s.line().Put(1, "◌", ink.Faint)
	s.groups(3, []group{
		{ink.S(ink.CutPath(v.name(x.Unit), s.f.end()-3-ink.Width("  excluded")), ink.Plain), ink.S("  ", ink.Plain), ink.S("excluded", ink.Plain)},
		{ink.S(ink.Verbatim(x.Reason), ink.Faint)},
	}, indent(5))
}

// risks are the round's flags, most serious first, each on a line of its
// own as decision 22 words it, wrapping under itself: its mark, what it
// says, its unit, and its detail. A unit waiting for the next round says
// so on its own row, so its flag isn't repeated. A blank row follows them.
func (v *View) risks(s *sheet, sum seam.Summary) {
	n := 0
	for _, f := range sorted(sum.Flags) {
		if f.Kind == seam.FlagKindNextRound {
			continue
		}
		v.risk(s, say(f, sum, v.name))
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
	for _, line := range ink.HardWrap(text, s.f.end()-3) {
		s.line().Put(3, line, pen)
		s.next()
	}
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

// wrapped writes text from column x in pen, wrapping within the line, a
// word longer than the line cut at its end.
func wrapped(s *sheet, x int, text string, pen ink.Pen) {
	if text == "" {
		return
	}
	for _, line := range ink.Wrap(text, s.f.end()-x) {
		s.line().Put(x, ink.Cut(line, s.f.end()-x), pen)
		s.next()
	}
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
