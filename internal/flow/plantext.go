package flow

import (
	"regexp"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/ink"
)

// The lines OpenTofu bounds a plan's sections with, at their start
// (decision 70.6): what it found changed outside it, the actions it will
// take, and, where it takes none, the changes to the outputs; and the rule
// that ends each section. Terraform names itself where OpenTofu does.
var (
	sectionOpens = []string{
		"Note: Objects have changed outside of OpenTofu",
		"Note: Objects have changed outside of Terraform",
		outputsHeading,
	}
	sectionOpensAfter = []string{
		"OpenTofu will perform the following actions:",
		"Terraform will perform the following actions:",
	}
	planRule = regexp.MustCompile(`^─+$`)
	idSuffix = regexp.MustCompile(`\s*\[id=[^\]]*\]$`)
)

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
// how to save or apply it, which terrace does itself.
func planText(lines []string) []string {
	var out []string
	in := false
	for _, l := range lines {
		switch {
		case in && planRule.MatchString(l):
			in = false
			continue
		case !in && slices.Contains(sectionOpensAfter, l):
			in = true
			continue
		case !in:
			in = slices.Contains(sectionOpens, l)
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
	return slices.Contains(sectionOpens, line) || strings.HasPrefix(line, "Plan:") ||
		strings.HasPrefix(line, "  # ") && !strings.HasPrefix(line, "  # (")
}

// resourceBlocks are the blocks of a unit's plan text that OpenTofu heads
// with address, in order (decision 72.3): each from its heading, `# ` and
// the address, to the next heading at its indent, or to the first line at
// a shallower one, which ends its section. A deposed object's heading, a
// drift's and a move's name the address too. A comment deeper in a block,
// as in a heredoc, is the block's own, and so is a closing brace at the
// section's indent, where OpenTofu ends a block it forgets.
func resourceBlocks(plan []string, address string) []string {
	var out []string
	in, indent := false, 0
	for _, l := range plan {
		head, at := heading(l)
		switch {
		case head && (!in || at <= indent):
			in, indent = names(l[at+len("# "):], address), at
		case in && !blank(l) && at < indent && strings.TrimSpace(l) != "}":
			in = false
		}
		if in {
			out = append(out, l)
		}
	}
	for len(out) > 0 && blank(out[len(out)-1]) {
		out = out[:len(out)-1]
	}
	return out
}

// heading reports whether line heads a resource's block, a comment but for
// one in brackets, such as why, and is the indent it's at.
func heading(line string) (bool, int) {
	body := strings.TrimLeft(line, " ")
	return strings.HasPrefix(body, "# ") && !strings.HasPrefix(body, "# ("), len(line) - len(body)
}

// names reports whether a heading's text names address: as the address it
// opens with, or the one a move's heading says it has moved to.
func names(text, address string) bool {
	if headingAddress(text) == address {
		return true
	}
	_, to, moved := strings.Cut(text, " has moved to ")
	return moved && to == address
}

// headingAddress is the address a heading's text names: the text up to its
// first space outside a key's quotes.
func headingAddress(text string) string {
	quoted, escaped := false, false
	for i, r := range text {
		switch {
		case escaped:
			escaped = false
		case quoted && r == '\\':
			escaped = true
		case r == '"':
			quoted = !quoted
		case r == ' ' && !quoted:
			return text[:i]
		}
	}
	return text
}
