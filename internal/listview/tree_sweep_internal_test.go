package listview

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// sweptAt is when the swept trees are listed.
var sweptAt = When{Now: time.Date(2026, 11, 17, 14, 11, 0, 0, time.UTC)}

// The sweep's size: trees, and the widths each is laid at.
const (
	sweptTrees            = 160
	leastSwept, mostSwept = 40, 140
	// deepestSwept is the most folders a swept unit sits below its top:
	// the deepest a tree's names keep room at the least width.
	deepestSwept = 6
)

// sweptPath is p as a path, which the generator makes valid.
func sweptPath(p string) unit.Path {
	u, err := unit.ParsePath(p)
	if err != nil {
		panic(err)
	}
	return u
}

// folderName is a folder's name of r's: short mostly, long at times.
func folderName(r *rand.Rand) string {
	words := []string{"api", "web", "data", "platform", "eu-west-1", "us-east-1", "transit-gateway-attachments",
		"network", "observability-and-alerting-pipelines", "x", "db"}
	return words[r.IntN(len(words))]
}

// holders are up to three runs of r's that hold a unit: waiting, under way
// or planned, with counts or none, or unreadable; their codes are the
// tree's own, numbered from next.
func holders(r *rand.Rand, next *int) []runs.Holding {
	states := []seam.State{seam.StateWaiting, seam.StateSigningIn, seam.StatePlanned, seam.StatePlanning,
		seam.StateApplying, seam.StateDestroying, seam.StateCancelling}
	var out []runs.Holding
	for range r.IntN(4) {
		*next++
		h := runs.Holding{Run: seam.Code(fmt.Sprintf("h%03d", *next%1000)), Verb: config.VerbApply, State: states[r.IntN(len(states))]}
		switch r.IntN(4) {
		case 0:
			h.Unreadable = fmt.Errorf("unreadable")
		case 1, 2:
			h.Totals = &seam.Totals{Add: r.IntN(30), Change: r.IntN(300), Replace: r.IntN(3), Destroy: r.IntN(12), Import: r.IntN(2)}
		}
		out = append(out, h)
	}
	return out
}

// sweptTree is the i'th tree of r's: from deep to many holders, with
// drift, exclusions and long names; and, by turns, a root unit beside
// others, the tree of a unit with units under it, a folder that is a unit,
// and a zero From.
func sweptTree(r *rand.Rand, i int) Tree {
	tiers := []config.TierName{"production", "staging", "production-critical-workloads", "shared"}
	next := 0
	var units []lists.Unit
	add := func(p unit.Path) {
		u := lists.Unit{Path: p, Tier: tiers[r.IntN(len(tiers))],
			Holding: holders(r, &next)}
		if r.IntN(5) == 0 {
			u.Drift = &runs.Drift{Run: "d000", At: sweptAt.Now}
		}
		if r.IntN(6) == 0 {
			u.Excluded = &runs.Excluded{Reason: "exclude block", Run: "e000"}
		}
		if r.IntN(3) > 0 {
			u.LastApply = &runs.Apply{At: sweptAt.Now.Add(-time.Duration(r.IntN(2000)) * time.Hour), Run: "a000", State: seam.StateDone}
		}
		units = append(units, u)
	}
	for n := range 1 + r.IntN(24) {
		names := []string{fmt.Sprintf("acct%d", r.IntN(3))}
		for range r.IntN(deepestSwept - 1) {
			names = append(names, folderName(r))
		}
		names = append(names, fmt.Sprintf("%s-u%d", folderName(r), n))
		add(sweptPath(strings.Join(names, "/")))
	}
	tree := Tree{From: unit.Root(), RootName: "infra", When: sweptAt}
	switch i % 5 {
	case 0:
		add(unit.Root())
	case 1:
		add(sweptPath("acct0"))
		tree.From = sweptPath("acct0")
	case 2:
		add(sweptPath("acct1/platform"))
	case 3:
		tree.From = unit.Path{}
	}
	tree.Units = units
	return tree
}

// sweptText is rows' text, a line a row.
func sweptText(rows []ink.Row) string {
	lines := make([]string, len(rows))
	for i := range rows {
		lines[i] = rows[i].Text()
	}
	return strings.Join(lines, "\n")
}

// partText is spans' text.
func partText(spans []ink.Span) string {
	var b strings.Builder
	for _, s := range spans {
		b.WriteString(s.Text)
	}
	return b.String()
}

// TestATreeKeepsItsRulesAtEveryWidth lays trees of a fixed seed's at every
// width from 40 to 140 and holds each row to the tree's rules: no row
// passes the page's end; every unit's name is shown, cut only from its
// start, marked; every run that holds a unit has its code whole on the
// unit's row or the lines under it, its counts cut only where marked; and
// every run a folder's rollup names is whole.
func TestATreeKeepsItsRulesAtEveryWidth(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(17, 11))
	widths := sweptWidths()
	var checked atomic.Int64
	t.Cleanup(func() {
		if checked.Load() == 0 {
			t.Error("the sweep checked no rows")
		}
		t.Logf("%d trees at %d widths, %d rows checked", sweptTrees, len(widths), checked.Load())
	})
	for i := range sweptTrees {
		tree := sweptTree(r, i)
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			checked.Add(int64(sweepTree(t, i, tree, widths)))
		})
	}
}

// sweepTree holds tree, the i-th swept, to the rules at each of widths,
// and is how many rows it checked.
func sweepTree(t *testing.T, i int, tree Tree, widths []int) int {
	t.Helper()
	checked := 0
	nodes := tree.nodes()
	for _, width := range widths {
		end := width - 1
		c := columns(nodes, formAt(width), end)
		for _, row := range tree.Rows(width) {
			if row.Width() > end {
				t.Fatalf("tree %d at %d: %q passes column %d", i, width, row.Text(), end)
			}
		}
		for _, n := range nodes {
			rows := tree.row(n, c, end)
			checked += len(rows)
			where := fmt.Sprintf("tree %d at %d, %v", i, width, n.chain)
			checkName(t, where, n, rows[0].Text())
			checkHolders(t, where, n, sweptText(rows))
		}
	}
	return checked
}

// sweptWidths are the widths the sweep lays each tree at: every one from
// leastSwept to mostSwept; under the race detector, which runs it some ten
// times slower, every one to 60, those each side of the tree's
// breakpoints, 70 and 100, and of 108, and every seventh between.
func sweptWidths() []int {
	var out []int
	for w := leastSwept; w <= mostSwept; w++ {
		if !raced || w <= 60 || w%7 == 0 || w == mostSwept || slices.Contains([]int{69, 70, 71, 99, 100, 101, 107, 108, 109}, w) {
			out = append(out, w)
		}
	}
	return out
}

// checkName holds a node's name line to the rules: its name whole, or a
// unit's cut from its start, marked, its end kept.
func checkName(t *testing.T, where string, n node, line string) {
	t.Helper()
	name := partText(n.label())
	if strings.Contains(line, name) {
		return
	}
	_, after, ok := strings.CutLast(line, ink.Ellipsis)
	if !ok {
		t.Fatalf("%s: %q cuts its name, %q, unmarked", where, line, name)
	}
	if n.unit == nil {
		return
	}
	kept := strings.TrimRight(after, " ")
	if kept == "" || !strings.HasSuffix(name, kept) {
		t.Fatalf("%s: %q cuts its name, %q, other than from its start", where, line, name)
	}
}

// checkHolders holds a node's lines to the rules for the runs that hold
// it: for a unit, each run's code whole, and its counts whole or cut,
// marked; for a folder, each run its rollup names whole.
func checkHolders(t *testing.T, where string, n node, text string) {
	t.Helper()
	if n.unit == nil {
		for _, h := range n.holding() {
			if !strings.Contains(text, string(h.Run)) {
				t.Fatalf("%s: %q leaves out %s, which its rollup names", where, text, h.Run)
			}
		}
		return
	}
	for _, h := range n.unit.Holding {
		code := string(h.Run)
		if !strings.Contains(text, code) {
			t.Fatalf("%s: %q leaves out %s, which holds it", where, text, code)
		}
		full := partText(holdingPart(0, h).spans)
		if h.Unreadable != nil || strings.Contains(text, full) || strings.Contains(text, "in "+code) {
			continue
		}
		for line := range strings.Lines(text) {
			if at := strings.Index(line, code); at >= 0 && !strings.Contains(line[at:], ink.Ellipsis) {
				t.Fatalf("%s: %q cuts %q unmarked", where, line, full)
			}
		}
	}
}
