package seamtest

import (
	"strconv"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// planned is a unit planned: OpenTofu's lines as it plans changes, from
// start, as the record keeps them, then the plan settled at its end.
func (s *script) planned(start time.Time, ev seam.UnitPlanned) {
	refresh, plan := tofuPlan(ev.Changes)
	for _, l := range refresh {
		s.at(start, seam.UnitOutput{Unit: ev.Unit, Line: l})
	}
	end := start.Add(ev.Duration)
	for _, l := range plan {
		s.at(end, seam.UnitOutput{Unit: ev.Unit, Line: l})
	}
	s.at(end, ev)
}

// plannedAt is unit u planned in round 1 from start, changes taking took.
func (s *script) plannedAt(u unit.Path, start time.Time, took time.Duration, changes []seam.Change) {
	s.planned(start, seam.UnitPlanned{Unit: u, Round: 1, Changes: changes, Duration: took})
}

// tofuPlan is OpenTofu's text of a plan of changes, as it writes it with
// -no-color, less the blank lines the record leaves out: the lines
// refreshing what's there, then the plan, its Plan line, and the hints
// after it on saving and applying it. A plan of nothing says so.
func tofuPlan(changes []seam.Change) (refresh, plan []string) {
	if len(changes) == 0 {
		return nil, []string{
			"No changes. Your infrastructure matches the configuration.",
			"OpenTofu has compared your real infrastructure against your configuration and",
			"found no differences, so no changes are needed.",
		}
	}
	plan = []string{
		"OpenTofu used the selected providers to generate the following execution",
		"plan. Resource actions are indicated with the following symbols:",
		"OpenTofu will perform the following actions:",
	}
	var counts seam.Totals
	for _, c := range changes {
		if c.Kind != seam.ChangeKindAdd {
			refresh = append(refresh, c.Address+": Refreshing state... [id="+nameOf(c.Address)+"]")
		}
		plan = append(plan, tofuChange(c)...)
		counts = counts.Plus(seam.Count([]seam.Change{c}))
	}
	plan = append(plan, planLine(counts),
		strings.Repeat("─", 77),
		"Saved the plan to: tfplan",
		"To perform exactly these actions, run the following command to apply:",
		`    tofu apply "tfplan"`)
	return refresh, plan
}

// tofuChange is a change's block, as OpenTofu writes it.
func tofuChange(c seam.Change) []string {
	typ, name := typeOf(c.Address), nameOf(c.Address)
	resource := `resource "` + typ + `" "` + name + `" {`
	switch c.Kind {
	case seam.ChangeKindAdd:
		out := []string{"  # " + c.Address + " will be created", "  + " + resource}
		if len(c.Attributes) == 0 {
			out = append(out, "      + id = (known after apply)")
		}
		for _, a := range c.Attributes {
			out = append(out, "      + "+a.Name+" = (known after apply)")
		}
		return append(out, "    }")
	case seam.ChangeKindChange:
		out := []string{"  # " + c.Address + " will be updated in-place", "  ~ " + resource, `        id = "` + name + `"`}
		for _, a := range c.Attributes {
			out = append(out, "      ~ "+a.Name+" = "+values(a))
		}
		return append(out, "    }")
	case seam.ChangeKindReplace:
		out := []string{"  # " + c.Address + " must be replaced", "-/+ " + resource}
		for _, a := range c.Attributes {
			line := "      ~ " + a.Name + " = " + values(a)
			if a.Why == seam.AttributeWhyForcesReplacement {
				line += " # forces replacement"
			}
			out = append(out, line)
		}
		return append(out, "    }")
	case seam.ChangeKindDestroy:
		return []string{"  # " + c.Address + " will be destroyed", "  - " + resource, `      - id = "` + name + `" -> null`, "    }"}
	case seam.ChangeKindImport:
		return []string{"  # " + c.Address + " will be imported", "    " + resource, `        id = "` + name + `"`, "    }"}
	case seam.ChangeKindMove:
		return []string{"  # " + c.From + " has moved to " + c.Address, "    " + resource, `        id = "` + name + `"`, "    }"}
	case seam.ChangeKindForget:
	}
	return []string{"  # " + c.Address + " will be removed from the OpenTofu state but will not be destroyed", "  . " + resource, "    }"}
}

// values are an attribute's values before and after, as OpenTofu writes
// a change to it.
func values(a seam.Attribute) string {
	before, after := "(known after apply)", "(known after apply)"
	if len(a.Before) > 0 {
		before = string(a.Before)
	}
	if len(a.After) > 0 && !a.KnownAfterApply {
		after = string(a.After)
	}
	if len(a.Before) == 0 {
		return after
	}
	return before + " -> " + after
}

// planLine is OpenTofu's Plan line for counts: a replacement both adds and
// destroys.
func planLine(t seam.Totals) string {
	replaces := t.Of(seam.ChangeKindReplace)
	line := "Plan: "
	if n := t.Of(seam.ChangeKindImport); n > 0 {
		line += strconv.Itoa(n) + " to import, "
	}
	line += strconv.Itoa(t.Of(seam.ChangeKindAdd)+replaces) + " to add, " +
		strconv.Itoa(t.Of(seam.ChangeKindChange)) + " to change, " +
		strconv.Itoa(t.Of(seam.ChangeKindDestroy)+replaces) + " to destroy"
	if n := t.Of(seam.ChangeKindForget); n > 0 {
		line += ", " + strconv.Itoa(n) + " to forget"
	}
	return line + "."
}

func typeOf(address string) string {
	typ, _, _ := strings.Cut(address, ".")
	return typ
}

func nameOf(address string) string {
	_, name, _ := strings.Cut(address, ".")
	return name
}
