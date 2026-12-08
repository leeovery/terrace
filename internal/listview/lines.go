package listview

import (
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// Cancel is what terrace cancel prints once the run's running units have
// finished (design/terminal-ui.md, "Per command"): a header naming the
// run, then its close as the run's own view draws it; or where its record
// holds no close, a line for how it stands.
type Cancel struct {
	// Entries are the run's record, its close among them where it has one.
	Entries []seam.Entry
	// State is the run as it stands, which words it where its record holds
	// no close.
	State record.RunState
	// Options word the run as its view does: the zone, and how commands
	// write its target.
	Options flow.Options
	When    When
}

// Head is the header as it's known while the run's running units finish,
// laid out at a terminal width columns wide, from State: the same as once
// its close is in (decision 85).
func (c Cancel) Head(width int) []ink.Row {
	left, right := c.title(c.State.RunStarted)
	return head(width, left, right)
}

// title is what the header says of run: cancel and its code, and on the
// right its verb and target.
func (c Cancel) title(run seam.RunStarted) (left, right []ink.Span) {
	target := run.Target.String()
	if c.Options.Target != nil {
		target = c.Options.Target(run.Target)
	}
	return []ink.Span{ink.S("cancel", ink.Bold), ink.S(" "+string(run.Code), ink.Plain)}, faint(string(run.Verb) + " " + ink.Verbatim(target))
}

// Rows are the lines laid out at a terminal width columns wide.
func (c Cancel) Rows(width int) []ink.Row {
	view := flow.NewView(c.Options)
	run := c.State.RunStarted
	var closing []ink.Row
	for _, e := range c.Entries {
		rows := view.Settle(e, width)
		switch ev := e.Event.(type) {
		case seam.RunStarted:
			run = ev
		case seam.RunFinished:
			closing = rows
		}
	}
	for len(closing) > 0 && closing[0].Width() == 0 {
		closing = closing[1:]
	}
	p := flow.NewPage(width)
	left, right := c.title(run)
	header(p, left, right)
	if len(closing) == 0 {
		c.stands(p)
		return p.Rows()
	}
	p.Write(closing)
	return p.Rows()
}

// stands writes the run's line where its record holds no close: its mark,
// its code, and how it stands, as its row in runs words it.
func (c Cancel) stands(p *flow.Page) {
	mark, _ := flow.RunMark(c.State.State)
	what, pen := Run{RunState: c.State}.Stands(c.When)
	p.Line().Put(1, mark.Text, mark.Pen)
	p.Groups(3, [][]ink.Span{{ink.S(string(c.State.Code), ink.Bold), ink.S(" "+what, pen)}})
}

// Note is the line terrace note prints (design/terminal-ui.md, "Per
// command"): the note added to its run, and when.
type Note struct {
	Code seam.Code
	At   time.Time
	Zone *time.Location
}

// Rows are the line laid out at a terminal width columns wide: what it
// says wraps as a whole.
func (n Note) Rows(width int) []ink.Row {
	p := flow.NewPage(width)
	p.Line().Put(1, "✓", ink.GreenPen)
	at := When{Zone: n.Zone}.zone()
	p.Groups(3, [][]ink.Span{
		{ink.S("note added to run ", ink.Plain), ink.S(string(n.Code), ink.Bold), ink.S(" at "+flow.Clock(n.At, at), ink.Plain)},
		faint("you'll see it in watch and when you approve"),
	})
	return p.Rows()
}
