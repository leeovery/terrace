package flow

import (
	"regexp"
	"strings"

	"github.com/leeovery/terrace/internal/ink"
)

// OpenTofu's lines as a unit's plan writes them (decision 70.6): a
// resource's heading, the rule under its plan, the id it names a resource
// by, and the lines around the plan that say how to read or apply it.
var (
	resourceHeading = regexp.MustCompile(`^\s+# \S+ (will|must|has|is) `)
	planRule        = regexp.MustCompile(`^─+$`)
	idSuffix        = regexp.MustCompile(`\s*\[id=[^\]]*\]$`)
	hintPrefixes    = []string{
		"Saved the plan to:",
		"To perform exactly these actions",
		`tofu apply "`,
		`terraform apply "`,
		"Note: You didn't use the -out option",
		"Acquiring state lock",
		"Releasing state lock",
		"OpenTofu used the selected providers",
		"plan. Resource actions are indicated",
		"OpenTofu will perform the following actions",
		"You can apply this plan to save",
		"state, without changing any real infrastructure",
	}
)

// outputsHeading opens the changes a plan makes to its outputs.
const outputsHeading = "Changes to Outputs:"

// hint reports whether an OpenTofu line is noise around the plan: blank,
// a rule, a path, how to read the plan's symbols, and how to save or
// apply it, which terrace does itself.
func hint(line string) bool {
	t := strings.TrimSpace(line)
	if t == "" || planRule.MatchString(t) || strings.HasPrefix(t, "/") {
		return true
	}
	for _, p := range hintPrefixes {
		if strings.HasPrefix(t, p) {
			return true
		}
	}
	return false
}

// latestLine is an OpenTofu line as a unit's status shows it, the id it
// names a resource by left off; false for one that says nothing of
// progress. Progress is a resource's own line, `aws_vpc.main: Creating...`,
// or the line that sums the plan or the apply up; the plan's own text,
// the hints, warnings and outputs are not.
func latestLine(line string) (string, bool) {
	progress := resourceProgress.MatchString(line)
	for _, p := range sumPrefixes {
		progress = progress || strings.HasPrefix(line, p)
	}
	if !progress {
		return "", false
	}
	return idSuffix.ReplaceAllString(strings.TrimSpace(line), ""), true
}

// resourceProgress is a resource's own line of progress: its address, a
// provisioner's name in brackets where one speaks, then a colon.
var resourceProgress = regexp.MustCompile(`^[A-Za-z0-9_][^\s:]*\.[^\s:]+( \([^)]+\))?: `)

// sumPrefixes open the lines that sum a plan or an apply up.
var sumPrefixes = []string{"Plan: ", "No changes.", "Apply complete!", "Destroy complete!"}

// isReplaceMark reports whether line opens a replaced resource's block,
// which OpenTofu writes at the line's start.
func isReplaceMark(line string) bool {
	return strings.HasPrefix(line, "-/+ ") || strings.HasPrefix(line, "+/- ")
}

// planText is OpenTofu's plan text among a unit's lines, as it wrote it:
// each resource's block, the Plan line and the changes to its outputs.
// The refresh lines, the hints and blank lines are left out. What OpenTofu
// found changed outside it comes before a rule of its own, ahead of the
// plan, and is left out too: the drift's flag says it.
func planText(lines []string) []string {
	var out []string
	in, planned := false, false
	for _, l := range lines {
		t := strings.TrimSpace(l)
		switch {
		case planRule.MatchString(t) && planned:
			return out
		case planRule.MatchString(t):
			out, in = nil, false
			continue
		case !in && (resourceHeading.MatchString(l) || l == outputsHeading):
			in = true
		}
		if !in || !partOfPlan(l) {
			continue
		}
		planned = planned || strings.HasPrefix(l, "Plan:") || l == outputsHeading
		out = append(out, strings.TrimRight(l, " "))
	}
	return out
}

// partOfPlan reports whether l is a line of the plan's own text: indented,
// a replacement's mark, the Plan line, or the outputs' heading.
func partOfPlan(l string) bool {
	if hint(l) {
		return false
	}
	return strings.HasPrefix(l, " ") || isReplaceMark(l) || strings.HasPrefix(l, "Plan:") || l == outputsHeading
}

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

// planSpans are a plan line in OpenTofu's colours: its mark coloured, a
// resource's heading and the Plan line bold, and what forces a
// replacement red.
func planSpans(line string) []ink.Span {
	body := strings.TrimLeft(line, " ")
	indent := ink.S(line[:len(line)-len(body)], ink.Plain)
	switch {
	case resourceHeading.MatchString(line):
		return []ink.Span{indent, ink.S(body, ink.Bold)}
	case strings.HasPrefix(body, "Plan:"):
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
