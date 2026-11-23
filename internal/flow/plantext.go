package flow

import (
	"regexp"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/ink"
)

// The sections of a plan, in the order OpenTofu writes them (decision
// 73.1): what it found changed outside it; the actions it will take, or
// planned before it met a problem; and, where it takes none, the changes
// to its outputs.
const (
	sectionDrift = iota
	sectionActions
	sectionOutputs
)

// section is the lines OpenTofu opens a section with, at their start, and
// whether it begins on the line after.
type section struct {
	opens []string
	after bool
}

// sections are each section's lines, and planRule the rule that ends each.
// Terraform names itself where OpenTofu does.
var (
	sections = []section{
		sectionDrift: {opens: []string{
			"Note: Objects have changed outside of OpenTofu",
			"Note: Objects have changed outside of Terraform",
		}},
		sectionActions: {after: true, opens: []string{
			"OpenTofu will perform the following actions:",
			"Terraform will perform the following actions:",
			"OpenTofu planned the following actions, but then encountered a problem:",
			"Terraform planned the following actions, but then encountered a problem:",
		}},
		sectionOutputs: {opens: []string{outputsHeading}},
	}
	planRule = regexp.MustCompile(`^─+$`)
	idSuffix = regexp.MustCompile(`\s*\[id=[^\]]*\]$`)
)

// sectionOpenedBy is the section line opens, false for a line that opens
// none.
func sectionOpenedBy(line string) (int, bool) {
	i := slices.IndexFunc(sections, func(s section) bool { return slices.Contains(s.opens, line) })
	return i, i >= 0
}

// outputsHeading opens the changes a plan makes to its outputs.
const outputsHeading = "Changes to Outputs:"

// latestLine is an OpenTofu line as a unit's status shows it, the id it
// names a resource by left off; false for one that says nothing of
// progress. Progress is a resource's own line, `aws_vpc.main: Creating...`;
// the plan's own text, the lines that sum it or the apply up, which the
// unit's status says a moment later, the hints, warnings and outputs are
// not.
func latestLine(line string) (string, bool) {
	if !resourceProgress.MatchString(line) {
		return "", false
	}
	return idSuffix.ReplaceAllString(strings.TrimSpace(line), ""), true
}

// resourceProgress is a resource's own line of progress: its address, its
// keys' quotes holding what they will, a deposed object's or a
// provisioner's words in brackets where there are any, then a colon.
var resourceProgress = regexp.MustCompile(`^[A-Za-z0-9_](?:[^\s:"]|"[^"]*")*\.(?:[^\s:"]|"[^"]*")+( \([^)]+\))?: `)

// planText is OpenTofu's plan text among a unit's lines, every line as
// it wrote it, but for runs of blank lines, which close up to one: what it
// found changed outside it, each resource's block, the Plan line and the
// changes to the outputs. Each section runs from the line OpenTofu opens it
// with to the rule it ends it with, or to the unit's last line; what lies
// outside them is the refresh lines, how to read the plan's symbols, and
// how to save or apply it, which terrace does itself. A section opened
// while one is open, but for the outputs within the actions, or no later
// in OpenTofu's order than one already read, begins another attempt's
// plan, as Terragrunt's retry does: the text starts over from it.
func planText(lines []string) []string {
	var out []string
	in, last := false, -1
	for _, l := range lines {
		sec, opens := sectionOpenedBy(l)
		switch {
		case in && planRule.MatchString(l):
			in = false
			continue
		case opens && in && sec == sectionOutputs && last == sectionActions:
			last = sec
		case opens:
			if in || sec <= last {
				out = nil
			}
			in, last = true, sec
			if sections[sec].after {
				continue
			}
		}
		if in && (!blank(l) || len(out) > 0 && !blank(out[len(out)-1])) {
			out = append(out, l)
		}
	}
	for len(out) > 0 && blank(out[len(out)-1]) {
		out = out[:len(out)-1]
	}
	return out
}

func blank(line string) bool { return strings.TrimSpace(line) == "" }

// planMarks are OpenTofu's action marks, longest first, and the pens of
// their characters.
var planMarks = []struct {
	mark string
	pens []ink.Pen
}{
	{"-/+", []ink.Pen{ink.RedPen, ink.Plain, ink.GreenPen}},
	{"+/-", []ink.Pen{ink.GreenPen, ink.Plain, ink.RedPen}},
	{"<=", []ink.Pen{ink.CyanPen}},
	{"+", []ink.Pen{ink.GreenPen}},
	{"-", []ink.Pen{ink.RedPen}},
	{"~", []ink.Pen{ink.YellowPen}},
}

// planSpans are a plan line in OpenTofu's colours: its mark coloured; a
// section's first line, a resource's heading and the Plan line bold; and
// what forces a replacement red. Colour is all it reads a line for, so a
// line it misreads is drawn in the wrong pen, never lost.
func planSpans(line string) []ink.Span {
	body := strings.TrimLeft(line, " ")
	indent := ink.S(line[:len(line)-len(body)], ink.Plain)
	if bold(line) {
		return []ink.Span{indent, ink.S(body, ink.Bold)}
	}
	spans := []ink.Span{indent}
	for _, m := range planMarks {
		if !strings.HasPrefix(body, m.mark+" ") {
			continue
		}
		for i, r := range m.mark {
			spans = append(spans, ink.S(string(r), m.pens[min(i, len(m.pens)-1)]))
		}
		body = body[len(m.mark):]
		break
	}
	if i := strings.Index(body, "# forces replacement"); i >= 0 {
		return append(spans, ink.S(body[:i], ink.Plain), ink.S(body[i:], ink.RedPen))
	}
	return append(spans, ink.S(body, ink.Plain))
}

// bold reports whether OpenTofu draws line bold: a section's first line,
// the Plan line, or a resource's heading, a comment at the resources'
// indent, but for one in brackets under it, such as why.
func bold(line string) bool {
	sec, opens := sectionOpenedBy(line)
	return opens && !sections[sec].after || strings.HasPrefix(line, "Plan:") ||
		strings.HasPrefix(line, "  # ") && !strings.HasPrefix(line, "  # (")
}
