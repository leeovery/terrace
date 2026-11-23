package flow

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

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
// how to save or apply it, which terrace does itself. Another attempt's
// plan, as Terragrunt's retry makes, starts the text over: a section no
// later in OpenTofu's order than one already read, but for the outputs
// within the actions, starts it over from itself; and a resource's line of
// progress, which OpenTofu writes before its sections and never in them,
// starts it over from nothing, as a record that doesn't say the unit
// started again needs.
func planText(lines []string) []string {
	var out []string
	in, last := false, -1
	for _, l := range lines {
		sec, opens := sectionOpenedBy(l)
		switch {
		case last >= 0 && resourceProgress.MatchString(l):
			out, in, last = nil, false, -1
			continue
		case in && planRule.MatchString(l):
			in = false
			continue
		case opens && in && sec == sectionOutputs && last == sectionActions:
			last = sec
		case opens:
			if sec <= last {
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
// the Plan line, or a resource's heading.
func bold(line string) bool {
	sec, opens := sectionOpenedBy(line)
	return opens && !sections[sec].after || strings.HasPrefix(line, "Plan:") || resourceHeading(line)
}

// resourceHeading reports whether line heads a resource's block: a comment
// at the two spaces OpenTofu writes every heading at, but for one in
// brackets under it, such as why. A comment deeper, as in a heredoc, is a
// block's own line.
func resourceHeading(line string) bool {
	return strings.HasPrefix(line, headingIndent+"# ") && !strings.HasPrefix(line, headingIndent+"# (")
}

// headingIndent is the indent OpenTofu writes a resource's heading at.
const headingIndent = "  "

// resourceBlocks are the blocks of a unit's plan text that OpenTofu heads
// with address, in order (decision 72.3): each from its heading to the
// next resource's heading, or to a line OpenTofu writes at the section's
// margin, which starts with a letter at column 0: the Plan line, the
// outputs' heading, the drift's closing words, a warning. A resource's
// body never starts with a letter there, though a replacement's `-/+` and
// a forget's closing brace sit at column 0. A deposed object's heading and
// a drift's name the address too, and a move's names where it moves to.
func resourceBlocks(plan []string, address string) []string {
	var out []string
	in := false
	for _, l := range plan {
		switch {
		case resourceHeading(l):
			in = names(l[len(headingIndent+"# "):], address)
		case in && atMargin(l):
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

// atMargin reports whether line starts with a letter at column 0, as the
// lines that end a section's resources do.
func atMargin(line string) bool {
	r, _ := utf8.DecodeRuneInString(line)
	return unicode.IsLetter(r)
}

// names reports whether a heading's text names address: as the address it
// opens with, or for a move, only as the address it has moved to.
func names(text, address string) bool {
	head := headingAddress(text)
	if to, moved := strings.CutPrefix(text[len(head):], " has moved to "); moved {
		return to == address
	}
	return head == address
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
