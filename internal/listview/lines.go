package listview

import (
	"time"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/seam"
)

// Cancel is what terrace cancel prints once the run's running units have
// finished (design/terminal-ui.md, "Per command"): a header naming the
// run, then its close as the run's own view draws it.
type Cancel struct {
	// Entries are the run's record, its close among them.
	Entries []seam.Entry
	// Options word the run as its view does: the zone, and how commands
	// write its target.
	Options flow.Options
}

// Rows are the lines laid out at a terminal width columns wide.
func (c Cancel) Rows(width int) []ink.Row {
	view := flow.NewView(c.Options)
	var run seam.RunStarted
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
	target := run.Target.String()
	if c.Options.Target != nil {
		target = c.Options.Target(run.Target)
	}
	p := flow.NewPage(width)
	header(p, []ink.Span{ink.S("cancel", ink.Bold), ink.S(" "+string(run.Code), ink.Plain)},
		faint(string(run.Verb)+" "+ink.Verbatim(target)))
	p.Write(closing)
	return p.Rows()
}

// Note is the line terrace note prints (design/terminal-ui.md, "Per
// command"): the note attached to its run, and when.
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
		{ink.S("note attached to ", ink.Plain), ink.S(string(n.Code), ink.Bold), ink.S(" at "+flow.Clock(n.At, at), ink.Plain)},
		faint("it shows in watch and at approval"),
	})
	return p.Rows()
}
