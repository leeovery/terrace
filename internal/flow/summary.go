package flow

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
)

// summarise settles a round's summary as it prints when the round's plan
// ends (design/terminal-ui.md, "The summary"): its header and line, its
// flags, totals, what it destroys or replaces, and its units. A plan with
// nothing to change prints none. now is when it prints, which its expiry
// counts down from.
func (v *View) summarise(s *sheet, sum seam.Summary, now time.Time) {
	if len(sum.Units) == 0 && len(sum.Flags) == 0 {
		return
	}
	if !v.blankAbove {
		s.gap(1)
	}
	v.summaryHead(s, sum, now)
	s.gap(1)
	v.flagRows(s, sum)
	totalsRow(s, sum)
	s.gap(1)
	v.deletionRows(s, sum)
	s.gap(1)
	v.unitRows(s, sum)
}

// summaryHead is the run's header, or a later round's title in its place
// inside the run's flow, then the line under it: when it was planned and
// expires, its tier, and the approval it needs, which takes a line of its
// own short of room.
func (v *View) summaryHead(s *sheet, sum seam.Summary, now time.Time) {
	var rest []group
	if sum.Round > 1 && v.opt.From == 0 {
		s.groups(1, v.roundTitle(sum))
	} else {
		rest = v.runHeader(s)
	}
	meta := []group{{ink.S("planned "+Clock(sum.PlannedAt, v.opt.Zone), ink.Plain)}}
	if !sum.ExpiresAt.IsZero() {
		expires := "expires " + Clock(sum.ExpiresAt, v.opt.Zone)
		if left := sum.ExpiresAt.Sub(now); left > 0 {
			expires += ", in " + countdown(left)
		}
		meta = append(meta, group{ink.S(expires, ink.Plain)})
	}
	meta = append(append(meta, group{ink.S("tier "+string(v.run.Tier), ink.Plain)}), rest...)
	if sum.Needs == seam.NeedNone || sum.Needs == "" {
		s.groups(1, meta)
		return
	}
	need := group{ink.S("needs "+needWords(sum.Needs), ink.YellowBold)}
	if s.f.short {
		s.groups(1, meta)
		s.groups(1, []group{need})
		return
	}
	s.groups(1, append(meta, need))
}

// roundTitle is a later round's title: which round, the units it planned
// again, and whose real outputs it planned them against.
func (v *View) roundTitle(sum seam.Summary) []group {
	title := []group{{ink.S("round "+strconv.Itoa(sum.Round)+" of "+strconv.Itoa(max(sum.Rounds, sum.Round)), ink.Bold)}}
	var names, from []string
	for _, w := range v.nextRound {
		names = append(names, v.name(w.Unit))
		if w.Reason != seam.WaitReasonMockOutputs && w.Reason != seam.WaitReasonOutputChange {
			continue
		}
		for _, p := range w.From {
			if n := v.name(p); !slices.Contains(from, n) {
				from = append(from, n)
			}
		}
	}
	if len(names) > 0 {
		title = append(title, group{ink.S(strings.Join(names, ", ")+" planned again", ink.Plain)})
	}
	if len(from) > 0 {
		title = append(title, group{ink.S("against real outputs from "+strings.Join(from, ", "), ink.Plain)})
	}
	return title
}

// flagRows are the summary's flags, most serious first: each its mark, what
// it says, bold where it's red, its unit faint at the right edge, and its
// detail faint under it. Below the narrow width, what it says wraps, and
// its unit leads its detail under it. A blank row follows them.
func (v *View) flagRows(s *sheet, sum seam.Summary) {
	flags := sorted(sum.Flags)
	for _, f := range flags {
		v.flagRow(s, say(f, sum, v.name))
	}
	if len(flags) > 0 {
		s.gap(1)
	}
}

func (v *View) flagRow(s *sheet, f said) {
	e := s.f.end()
	pen := ink.Plain
	switch f.level {
	case seam.FlagLevelRed:
		pen = ink.Bold
	case seam.FlagLevelError:
		pen = ink.RedBold
	case seam.FlagLevelAmber, seam.FlagLevelNote:
	}
	detail := strings.Join(f.detail, " · ")
	s.line().Put(1, f.mark.Text, f.mark.Pen)
	if s.f.narrow {
		for _, line := range ink.Wrap(f.what, e-3) {
			s.line().Put(3, line, pen)
			s.next()
		}
		under := strings.Join(slices.DeleteFunc([]string{f.unit, detail}, func(p string) bool { return p == "" }), " · ")
		wrapped(s, 5, under, ink.Faint)
	} else {
		row := s.line()
		room := e - 3
		if f.unit != "" {
			row.Right(e, ink.S(f.unit, ink.Faint))
			room -= ink.Width(f.unit) + 2
		}
		row.Put(3, ink.Cut(f.what, room), pen)
		s.next()
		wrapped(s, 5, detail, ink.Faint)
	}
	diagnostic(s, f.diagnostic)
}

// wrapped writes text from column x in pen, wrapping within the line.
func wrapped(s *sheet, x int, text string, pen ink.Pen) {
	if text == "" {
		return
	}
	for _, line := range ink.Wrap(text, s.f.end()-x) {
		s.line().Put(x, line, pen)
		s.next()
	}
}

// totalKinds are the kinds the totals always count; the others join them
// only where there are any.
var totalKinds = []seam.ChangeKind{
	seam.ChangeKindAdd, seam.ChangeKindChange, seam.ChangeKindReplace, seam.ChangeKindDestroy, seam.ChangeKindImport,
}

// kindName is what the totals call changes of kind k.
func kindName(k seam.ChangeKind) string {
	if k == seam.ChangeKindForget {
		return "removed"
	}
	return string(k)
}

// totalsRow is the round's totals, each count in its kind's pen, or faint
// where it's 0, and its name faint, three spaces between, wrapping as whole
// groups. Where they take one line, with room on the right and units
// unchanged, how many units change and how many don't sit at the right
// edge.
func totalsRow(s *sheet, sum seam.Summary) {
	t := sum.Totals()
	var parts []group
	for _, k := range seam.ChangeKinds() {
		n := t.Of(k)
		if n == 0 && !slices.Contains(totalKinds, k) {
			continue
		}
		pen := mark(k).Pen
		if n == 0 {
			pen = ink.Faint
		}
		parts = append(parts, group{ink.S(mark(k).Text+strconv.Itoa(n), pen), ink.S(" ", ink.Plain), ink.S(kindName(k), ink.Faint)})
	}
	three := ink.S("   ", ink.Plain)
	at := s.y
	s.groups(1, parts, partedBy(three))
	if len(sum.Unchanged) == 0 || s.f.short || s.y != at+1 {
		return
	}
	side := []ink.Span{
		ink.S(plural(len(sum.Units), "unit", "units")+" change", ink.Plain), sep,
		ink.S(strconv.Itoa(len(sum.Unchanged))+" unchanged", ink.Faint),
	}
	width := 0
	for i, p := range parts {
		width += ink.SpansWidth(p)
		if i > 0 {
			width += ink.Width(three.Text)
		}
	}
	if 1+width+2+ink.SpansWidth(side) <= s.f.end() {
		s.at(at).Right(s.f.end(), side...)
	}
}

// deletionRows are what the round destroys or replaces, a row each,
// replacements first, then destroys, by unit: its mark, its address with
// the provider's prefix kept, and its unit, lined up three spaces after
// the longest address, or at the right edge where that doesn't fit. From
// the short width, why a replacement is forced follows, where it fits.
// With none, the line says so, so the check is seen.
func (v *View) deletionRows(s *sheet, sum seam.Summary) {
	gone := sum.Deletions()
	slices.SortStableFunc(gone, func(a, b seam.Deletion) int {
		if a.Change.Kind != b.Change.Kind {
			return slices.Index(listOrder, a.Change.Kind) - slices.Index(listOrder, b.Change.Kind)
		}
		return cmp.Compare(v.name(a.Unit), v.name(b.Unit))
	})
	count := "none"
	if len(gone) > 0 {
		count = strconv.Itoa(len(gone))
	}
	s.line().Run(1, ink.S("destroyed or replaced", ink.Bold), ink.S("  ", ink.Plain), ink.S(count, ink.Faint))
	s.next()
	addrW, unitW := 0, 0
	for _, d := range gone {
		addrW = max(addrW, ink.Width(ink.Verbatim(d.Change.Address)))
		unitW = max(unitW, ink.Width(v.name(d.Unit)))
	}
	e := s.f.end()
	aligned := 3+addrW+3+unitW <= e
	for _, d := range gone {
		row := s.line()
		m := mark(d.Change.Kind)
		row.Put(1, m.Text, m.Pen)
		addr, name := ink.Verbatim(d.Change.Address), v.name(d.Unit)
		if !aligned {
			row.Put(3, cutAddress(addr, e-3-ink.Width(name)-2), ink.Plain)
			row.Right(e, ink.S(name, ink.Faint))
			s.next()
			continue
		}
		row.Put(3, addr, ink.Plain)
		x := 3 + addrW + 3
		row.Put(x, name, ink.Faint)
		if why := forcedWhy(d.Change); why != "" && !s.f.short && x+unitW+3+ink.Width(why) <= e {
			row.Put(x+unitW+3, why, ink.Faint)
		}
		s.next()
	}
}

// forcedWhy is why a replacement is forced, where the plan names the
// attributes that force it.
func forcedWhy(c seam.Change) string {
	forced := c.ForcedBy()
	if c.Kind != seam.ChangeKindReplace || len(forced) == 0 {
		return ""
	}
	for i, n := range forced {
		forced[i] = ink.Verbatim(n)
	}
	if len(forced) > 1 {
		return strings.Join(forced, ", ") + " force replacement"
	}
	return forced[0] + " forces replacement"
}

// unitRows are the round's units with changes, sorted by name: each its
// name in a column two wider than the longest (one, short of room), its
// counts, and its changes, which go under it below the narrow width. Then
// how many units are unchanged, and each unit left out, with why.
func (v *View) unitRows(s *sheet, sum seam.Summary) {
	s.line().Run(1, ink.S("units", ink.Bold), ink.S("  ", ink.Plain), ink.S(strconv.Itoa(len(sum.Units))+" change", ink.Faint))
	s.next()
	us := slices.Clone(sum.Units)
	slices.SortStableFunc(us, func(a, b seam.UnitChanges) int { return cmp.Compare(v.name(a.Unit), v.name(b.Unit)) })
	nameW, countW := 0, counts
	for _, u := range us {
		nameW = max(nameW, ink.Width(v.name(u.Unit)))
	}
	if s.f.short {
		nameW, countW = nameW+1, counts-1
	} else {
		nameW += 2
	}
	e := s.f.end()
	for _, u := range us {
		row := s.line()
		row.Put(1, v.name(u.Unit), ink.Plain)
		row.Run(1+nameW, countSpans(u.Totals())...)
		x := 1 + nameW + countW
		if s.f.narrow {
			s.next()
			row, x = s.line(), 3
		}
		row.Run(x, unitChanges(u, e-x, s.f)...)
		s.next()
	}
	if n := len(sum.Unchanged); n > 0 {
		s.line().Put(1, plural(n, "unit", "units")+" unchanged", ink.Faint)
		s.next()
	}
	for _, x := range sum.Excluded {
		s.line().Put(1, "◌", ink.Faint)
		s.groups(3, []group{
			{ink.S(v.name(x.Unit), ink.Plain), ink.S("  ", ink.Plain), ink.S("excluded", ink.Plain)},
			{ink.S(ink.Verbatim(x.Reason), ink.Faint)},
		}, indent(5))
	}
}

// unitChanges are a unit's changes as items in room cells, or where it
// changes its outputs alone, that.
func unitChanges(u seam.UnitChanges, room int, f form) []ink.Span {
	if len(u.Changes) == 0 && len(u.Outputs) > 0 {
		return []ink.Span{ink.S("changes its outputs", ink.Plain)}
	}
	return items(u.Changes, room, f)
}

// note settles the agent's note, attached at at: its title and time, then
// its text behind a faint gutter, wrapped within the right edge.
func (v *View) note(s *sheet, text string, at time.Time) {
	if !v.blankAbove {
		s.gap(1)
	}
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
}
