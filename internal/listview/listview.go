// Package listview draws the lists, which print and exit
// (design/terminal-ui.md, "The lists", "Per command"): runs, accounts, ls
// and output, and the lines cancel and note print. Each is rows laid out in
// the flow's form at a terminal's width, from the facts the lists gather,
// drawn with the flow's elements, so a run, a mark or a count reads the
// same in a list as in a run's view. Outside a terminal the same rows print
// at the flow's widest, with no colour.
package listview

import (
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
)

// When is the moment a list is drawn at, and the zone its clock times read
// in, nil for UTC.
type When struct {
	Now  time.Time
	Zone *time.Location
}

func (w When) zone() *time.Location {
	if w.Zone == nil {
		return time.UTC
	}
	return w.Zone
}

// today reports whether t is on Now's day, in the zone.
func (w When) today(t time.Time) bool {
	y, m, d := w.Now.In(w.zone()).Date()
	ty, tm, td := t.In(w.zone()).Date()
	return y == ty && m == tm && d == td
}

// clock is t as a clock time where it's today, and empty where it's an
// earlier day's, whose rows read an age instead.
func (w When) clock(t time.Time) string {
	if !w.today(t) {
		return ""
	}
	return flow.Clock(t, w.zone())
}

// age is how long before Now t was.
func (w When) age(t time.Time) string { return flow.Age(w.Now.Sub(t)) }

// ahead is t, a time to come, as a clock time, with its day where it isn't
// Now's; empty where it's unknown, zero.
func (w When) ahead(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return flow.ClockOn(t, w.Now, w.zone())
}

// when is t as a row reads it: its clock time where it's today's, else its
// age; empty where it's unknown, zero.
func (w When) when(t time.Time) string {
	switch {
	case t.IsZero():
		return ""
	case w.today(t):
		return w.clock(t)
	}
	return w.age(t)
}

func faint(text string) []ink.Span { return []ink.Span{ink.S(text, ink.Faint)} }

// header writes a list's header on p: its name bold, then what follows,
// and on the right the first of rights that fits; a blank row follows.
func header(p *flow.Page, left []ink.Span, rights ...[]ink.Span) {
	p.Header(left, rights...)
	p.Gap(1)
}

// head is a list's header alone, at a terminal width columns wide, as
// header writes it with rights.
func head(width int, left []ink.Span, rights ...[]ink.Span) []ink.Row {
	p := flow.NewPage(width)
	p.Header(left, rights...)
	return p.Rows()
}
