package engine

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// OpenTofu's own lines that say what a unit's command did, as OpenTofu and
// Terraform write them:
//   - a resource finished: aws_db_instance.main: Creation complete after 4s [id=…]
//   - an apply or destroy finished: Apply complete! Resources: 1 added, 0 changed, 0 destroyed.
//   - the plan an apply with no saved plan makes: Plan: 1 to add, 0 to change, 0 to destroy.
//   - a saved plan's end: No changes. … or Saved the plan to:
var (
	resourceDone = regexp.MustCompile(`^(.+): (Creation|Modifications|Destruction) complete after `)
	deposedOf    = regexp.MustCompile(`^(.+) \(deposed object (\S+)\)$`)
	runComplete  = regexp.MustCompile(`^(?:Apply|Destroy) complete! Resources: (.+)\.$`)
	planCounts   = regexp.MustCompile(`^Plan: (.+)\.$`)
	countOf      = regexp.MustCompile(`^(\d+) (?:to )?(\w+)$`)
)

const (
	planNoChanges = "No changes."
	planSaved     = "Saved the plan to:"
)

// finish is a resource OpenTofu said it finished changing: created,
// modified or destroyed.
type finish struct {
	kind    seam.ChangeKind
	address string
	deposed string
}

// tofuLines are what OpenTofu's own lines said of each unit's command, as
// the run read them.
type tofuLines struct {
	finished map[unit.Path][]finish
	// complete are the counts of each unit's apply or destroy, as its last
	// line of them says.
	complete map[unit.Path]seam.Totals
	// planned is how many changes an apply with no saved plan planned, as
	// its last plan's line says: a retried unit's attempt plans again.
	planned map[unit.Path]int
}

func newTofuLines() *tofuLines {
	return &tofuLines{finished: map[unit.Path][]finish{}, complete: map[unit.Path]seam.Totals{}, planned: map[unit.Path]int{}}
}

// unitEnd is how a line ends a unit's command: not at all, with a plan
// saved, with a plan of no changes, or with an apply or destroy done.
type unitEnd int

const (
	unitEndNone unitEnd = iota
	unitEndPlanned
	unitEndUnchanged
	unitEndApplied
)

// read reads line, one of OpenTofu's for u, and is how it ends u's
// command.
func (t *tofuLines) read(u unit.Path, line string) unitEnd {
	switch {
	case line == planSaved:
		return unitEndPlanned
	case strings.HasPrefix(line, planNoChanges):
		return unitEndUnchanged
	}
	if m := resourceDone.FindStringSubmatch(line); m != nil {
		t.finished[u] = append(t.finished[u], finishOf(m[1], m[2]))
		return unitEndNone
	}
	if m := planCounts.FindStringSubmatch(line); m != nil {
		planned := counts(m[1])
		t.planned[u] = planned.Add + planned.Change + planned.Destroy + planned.Import + planned.Forget
		return unitEndNone
	}
	if m := runComplete.FindStringSubmatch(line); m != nil {
		t.complete[u] = counts(m[1])
		return unitEndApplied
	}
	return unitEndNone
}

func finishOf(address, verb string) finish {
	f := finish{address: address, kind: seam.ChangeKindDestroy}
	switch verb {
	case "Creation":
		f.kind = seam.ChangeKindAdd
	case "Modifications":
		f.kind = seam.ChangeKindChange
	}
	if m := deposedOf.FindStringSubmatch(address); m != nil {
		f.address, f.deposed = m[1], m[2]
	}
	return f
}

// counts reads OpenTofu's list of counts, as "1 imported, 2 added" or "1 to
// add, 0 to change": a word it doesn't count, it passes over.
func counts(list string) seam.Totals {
	var t seam.Totals
	for item := range strings.SplitSeq(list, ", ") {
		m := countOf.FindStringSubmatch(item)
		if m == nil {
			continue
		}
		n, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		switch m[2] {
		case "added", "add":
			t.Add = n
		case "changed", "change":
			t.Change = n
		case "destroyed", "destroy":
			t.Destroy = n
		case "imported", "import":
			t.Import = n
		case "forgotten", "forget":
			t.Forget = n
		}
	}
	return t
}

// changes are the changes OpenTofu said u's command finished, each as the
// kind its line names.
func (t *tofuLines) changes(u unit.Path) []seam.Change {
	var out []seam.Change
	for _, f := range t.finished[u] {
		out = append(out, seam.Change{Kind: f.kind, Address: f.address, Deposed: f.deposed})
	}
	return out
}

// told is what OpenTofu's lines say of a planned change: applied, not
// applied, or nothing, as of a move, a removal from state or a clean
// import, which no line finishes.
type told int

const (
	toldNothing told = iota
	toldApplied
	toldNotApplied
)

// finishes are the lines a planned change of each kind needs to have
// applied: a replacement needs both its creation and its destruction.
var finishes = map[seam.ChangeKind][]seam.ChangeKind{
	seam.ChangeKindAdd:     {seam.ChangeKindAdd},
	seam.ChangeKindChange:  {seam.ChangeKindChange},
	seam.ChangeKindDestroy: {seam.ChangeKindDestroy},
	seam.ChangeKindReplace: {seam.ChangeKindAdd, seam.ChangeKindDestroy},
}

// tell is what OpenTofu's lines of u say of c, and whether the resource
// stands as it was where c didn't apply: none of its lines finished. A
// replacement that creates before it destroys destroys its old object
// deposed, under a key no plan holds: a deposed object of its address that
// no planned change claims counts as its own.
func (t *tofuLines) tell(u unit.Path, c seam.Change, claimed map[string]bool) (told, bool) {
	needs := finishes[c.Kind]
	if len(needs) == 0 {
		return toldNothing, false
	}
	var seen []seam.ChangeKind
	for _, f := range t.finished[u] {
		deposedOfIt := c.Kind == seam.ChangeKindReplace && f.kind == seam.ChangeKindDestroy && f.deposed != "" && !claimed[f.deposed]
		if f.address == c.Address && (f.deposed == c.Deposed || deposedOfIt) {
			seen = append(seen, f.kind)
		}
	}
	for _, kind := range needs {
		if !slices.Contains(seen, kind) {
			return toldNotApplied, c.Kind != seam.ChangeKindAdd && len(seen) == 0
		}
	}
	return toldApplied, false
}
