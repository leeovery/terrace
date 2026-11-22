package listview_test

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/rivo/uniseg"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// applied2d is a unit at p, in production, last applied two days ago.
func applied2d(p string) lists.Unit {
	return lists.Unit{Path: path(p), Tier: "production",
		LastApply: &runs.Apply{At: listedAt.Now.Add(-ago("2d")), Run: "b81c", Verb: config.VerbApply, State: seam.StateDone}}
}

// A unit at the folder listed is the tree's top row, named as unit.Names
// names a unit that is the folder: by its own folder's name, the root by
// the repo's; the units under it, below it.
func TestAUnitAtTheFolderListedIsTheTopRow(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		from  string
		units []lists.Unit
		want  []string
	}{
		{"a unit alone", "acme-prod/production/api", []lists.Unit{applied2d("acme-prod/production/api")},
			[]string{"   api", "2d ago"}},
		{"the root, a unit beside others", ".", []lists.Unit{applied2d("."), applied2d("acme-prod/vpc")},
			[]string{"   infra", "   └─ acme-prod", "      └─ vpc"}},
		{"a folder that's a unit, with units under it", "acme-prod", []lists.Unit{applied2d("acme-prod"), applied2d("acme-prod/vpc")},
			[]string{"   acme-prod", "   └─ vpc"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := text(listview.Tree{From: path(tt.from), RootName: "infra", Units: tt.units, When: listedAt}.Rows(120))
			for _, want := range tt.want {
				if lineWith(got, want) == "" {
					t.Errorf("tree reads\n%s\nwant a line with %q", got, want)
				}
			}
			if top := strings.Split(got, "\n")[1]; !strings.Contains(top, "2d ago") {
				t.Errorf("tree reads\n%s\nwant the unit listed as its top row", got)
			}
		})
	}
}

// A unit no unit sits under the folder listed of is named from the folder
// they share, as unit.Names falls back.
func TestUnitsOutsideTheFolderListedAreNamedFromTheFolderTheyShare(t *testing.T) {
	t.Parallel()
	got := text(listview.Tree{From: path("acme-staging"), RootName: "infra",
		Units: []lists.Unit{applied2d("acme-prod/api"), applied2d("acme-prod/web")}, When: listedAt}.Rows(120))

	if !strings.HasPrefix(lineWith(got, "api"), "   api ") || !strings.HasPrefix(lineWith(got, "web"), "   web ") || strings.Contains(got, "acme-staging") {
		t.Errorf("tree reads\n%s\nwant api and web, from acme-prod, their shared folder", got)
	}
}

// heldLive is a unit planned by m3q9 as it's listed, drifted, and held by
// k7f2's question too.
func heldLive() lists.Unit {
	u := applied2d("acme-prod/production/api/database")
	u.Holding = []runs.Holding{
		{Run: "k7f2", Verb: config.VerbApply, State: seam.StateWaiting},
		{Run: "m3q9", Verb: config.VerbPlan, State: seam.StatePlanning},
	}
	u.Drift = &runs.Drift{Resources: []string{"aws_security_group.db"}, Run: "k7f2", At: listedAt.Now}
	return u
}

// A run under way in a unit's row keeps its code whole, and the unit's
// drift and the other runs that hold it follow it, at every width.
func TestARunUnderWayKeepsItsCodeAndTheFlagsAfterIt(t *testing.T) {
	t.Parallel()
	for _, width := range []int{52, 73, 108} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			tree := text(listview.Tree{From: path("acme-prod/production"), Units: []lists.Unit{heldLive()}, When: listedAt}.Rows(width))
			got := tree[strings.Index(tree, "database"):]
			live := strings.Index(got, "⠋ planning in m3q9")
			drift, held := strings.Index(got, "▲ drift"), strings.Index(got, "? k7f2")
			if live < 0 || drift < live || held < drift {
				t.Errorf("at %d the tree reads\n%s\nwant database's run under way whole, then its drift and k7f2", width, tree)
			}
		})
	}
}

// The tree's form comes from the width alone: one long name puts its own
// row's parts under it, from its name's column, and leaves every other
// row, and the headings, as they are.
func TestALongNamePutsItsOwnRowsPartsUnderIt(t *testing.T) {
	t.Parallel()
	long := "transit-gateway-attachments-and-route-tables-for-every-region"
	units := []lists.Unit{applied2d("acme-prod/production/api/database"), applied2d("acme-prod/production/api/" + long)}
	short := text(listview.Tree{From: path("acme-prod/production"), Units: units[:1], When: listedAt}.Rows(108))
	got := text(listview.Tree{From: path("acme-prod/production"), Units: units, When: listedAt}.Rows(108))

	from := func(line string) string { return line[strings.Index(line, "database"):] }
	if want := from(lineWith(short, "database")); from(lineWith(got, "database")) != want || !strings.Contains(got, "tier") {
		t.Errorf("tree reads\n%s\nwant database's row as alone,\n%s\nunder the full form's headings", got, want)
	}
	lines := strings.Split(got, "\n")
	for i, line := range lines {
		if !strings.Contains(line, long) {
			continue
		}
		if strings.Contains(line, "2d ago") || i+1 == len(lines) {
			t.Fatalf("%q holds its parts, want them on the line under it", line)
		}
		at := strings.Index(line, long)
		if under := lines[i+1]; uniseg.StringWidth(under[:strings.Index(under, "production")]) != uniseg.StringWidth(line[:at]) {
			t.Errorf("its parts read %q, want them from its name's column, under %q", under, line)
		}
		return
	}
	t.Errorf("tree reads\n%s\nwant %s whole", got, long)
}

// A deep tree at the narrowest width keeps its names and its guides: no
// part is drawn over either.
func TestADeepTreeKeepsItsNamesAtTheNarrowestWidth(t *testing.T) {
	t.Parallel()
	deep := "acme-prod/a/b/c/d/e/f/g/h/i/j/k"
	units := []lists.Unit{heldLive(), applied2d(deep + "/vpc"), applied2d(deep + "/l/cluster")}
	got := text(listview.Tree{From: path("acme-prod"), Units: units, When: listedAt}.Rows(52))

	for _, want := range []string{"├─ vpc", "└─ cluster", "└─ database"} {
		if lineWith(got, want) == "" {
			t.Errorf("tree reads\n%s\nwant %q whole on its guide", got, want)
		}
	}
	for line := range strings.Lines(got) {
		if w := uniseg.StringWidth(strings.TrimRight(line, "\n")); w > 51 {
			t.Errorf("%q is %d cells, past the page's end", line, w)
		}
	}
}

// manyUnits are n units in folders of ten, two folders deep.
func manyUnits(n int) []lists.Unit {
	out := make([]lists.Unit, n)
	for i := range out {
		out[i] = applied2d(fmt.Sprintf("acme-prod/production/folder%d/eu-west-1/unit%d", i/10, i))
	}
	return out
}

// fastest is the least time of three lays of a tree of units.
func fastest(units []lists.Unit) time.Duration {
	least := time.Duration(math.MaxInt64)
	tree := listview.Tree{From: unit.Root(), Units: units, When: listedAt}
	for range 3 {
		start := time.Now()
		tree.Rows(120)
		least = min(least, time.Since(start))
	}
	return least
}

// A tree is laid out in time near linear in its units: four times as many
// take under ten times as long, where reading every unit for each folder
// would take sixteen; a tree laid quickly either way passes, as the time a
// machine under load loses to others swamps it.
func TestATreeIsLaidOutInTimeNearLinearInItsUnits(t *testing.T) {
	short, long := fastest(manyUnits(1000)), fastest(manyUnits(4000))
	if long > slowdown*50*time.Millisecond && long > 10*short {
		t.Errorf("Rows took %v of 4000 units against %v of 1000, want under ten times as long", long, short)
	}
}

func BenchmarkTreeRows(b *testing.B) {
	tree := listview.Tree{From: unit.Root(), Units: manyUnits(1000), When: listedAt}
	for b.Loop() {
		tree.Rows(120)
	}
}
