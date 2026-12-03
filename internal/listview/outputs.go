package listview

import (
	"errors"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/terragrunt"
)

// Outputs is terrace output (design/terminal-ui.md, "Per command"): a unit
// at a time, each output's name and its value lined up after the longest
// name, wrapping under itself.
type Outputs struct {
	// Target is the target as it was given, and Region what its units all
	// sit in at the same depth, which their names leave out.
	Target, Region string
	Units          []UnitOutputs
}

// UnitOutputs is a unit's read, and the unit named from the target, as a
// run's views name it.
type UnitOutputs struct {
	Name string
	terragrunt.UnitOutputs
}

// valueRoom is the least room a value keeps beside the names; with less,
// values go under their names.
const valueRoom = 20

// Head is the list's header as it's known before its outputs are read,
// laid out at a terminal width columns wide: the target alone, the region
// its units sit in to come (decision 85).
func (o Outputs) Head(width int) []ink.Row {
	p := flow.NewPage(width)
	p.Header(o.title(p))
	return p.Rows()
}

// title is what the header says the list is, on p: output, and its
// target.
func (o Outputs) title(p *flow.Page) []ink.Span {
	return []ink.Span{ink.S("output", ink.Bold), ink.S(" "+ink.CutPath(ink.Verbatim(o.Target), p.TitleRoom()-len("output ")), ink.Plain)}
}

// Rows are the list laid out at a terminal width columns wide. Below 70
// columns each value goes under its name.
func (o Outputs) Rows(width int) []ink.Row {
	p := flow.NewPage(width)
	var rights [][]ink.Span
	if o.Region != "" {
		rights = append(rights, faint(ink.Verbatim(o.Region)))
	}
	header(p, o.title(p), rights...)
	valueX := 3 + 2
	for _, u := range o.Units {
		for _, out := range u.Outputs {
			valueX = max(valueX, 3+ink.Width(ink.Verbatim(out.Name))+2)
		}
	}
	under := p.Narrow() || p.End()-valueX < valueRoom
	for i, u := range o.Units {
		if i > 0 {
			p.Gap(1)
		}
		p.Line().Put(1, ink.CutPath(ink.Verbatim(u.Name), p.End()-1), ink.Bold)
		p.Next()
		if !u.read(p) {
			continue
		}
		for _, out := range u.Outputs {
			p.Line().Put(3, ink.Cut(ink.Verbatim(out.Name), p.End()-3), ink.Plain)
			x := valueX
			if under {
				p.Next()
				x = 5
			}
			text, pen := value(out)
			for _, line := range ink.WrapValue(text, p.End()-x) {
				p.Line().Put(x, line, pen)
				p.Next()
			}
		}
	}
	return p.Rows()
}

// read writes what of u's read isn't outputs: why it has none, at column 3.
// It reports whether u has outputs to list.
func (u UnitOutputs) read(p *flow.Page) bool {
	var said [][]ink.Span
	switch {
	case u.Err != nil:
		said = [][]ink.Span{faint(unreadableWords(u.Err))}
	case u.Status != terragrunt.StatusSucceeded:
		said = resultSpans(u.Result)
	case len(u.Outputs) == 0:
		said = [][]ink.Span{faint("no outputs")}
	default:
		return true
	}
	p.Groups(3, said)
	return false
}

// resultSpans are a read that didn't succeed: its result, red where it
// failed, why, and what Terragrunt said of it.
func resultSpans(r terragrunt.Result) [][]ink.Span {
	pen := ink.Faint
	if r.Status == terragrunt.StatusFailed {
		pen = ink.RedPen
	}
	out := [][]ink.Span{{ink.S(ink.Verbatim(string(r.Status)), pen)}}
	if r.Reason != "" {
		out = append(out, faint(ink.Verbatim(string(r.Reason))))
	}
	if said := strings.Join(strings.Fields(r.Cause), " "); said != "" {
		out = append(out, []ink.Span{ink.S(ink.Verbatim(said), ink.Plain)})
	}
	return out
}

// unreadableWords are why err, a read that succeeded, holds no outputs.
func unreadableWords(err error) string {
	switch {
	case errors.Is(err, terragrunt.ErrCutOutputs):
		return "its outputs couldn't be read whole: Terragrunt's log cut a character in them"
	case errors.Is(err, terragrunt.ErrNoOutputsPrinted):
		return "its output command printed nothing"
	}
	return "its outputs printed JSON terrace can't read"
}

// value is an output's value as the list shows it, and its pen: masked
// where it's sensitive, and else its JSON on one line.
func value(o terragrunt.Output) (string, ink.Pen) {
	if o.Sensitive {
		return "(sensitive)", ink.YellowPen
	}
	v := slices.Clone(o.Value)
	_ = v.Compact() // it's JSON as OpenTofu wrote it; where it can't compact, it shows as written
	return ink.Verbatim(string(v)), ink.Faint
}
