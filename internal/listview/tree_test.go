package listview_test

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"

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
			if lines := strings.Split(got, "\n"); len(lines) < 2 || !strings.Contains(lines[1], "2d ago") {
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

// A unit whose name fits but whose flags run past the end keeps its tier
// and last apply in their columns on its row, and its flags that don't fit
// go on the lines under it from a column past them, never under its name.
func TestFlagsThatDontFitGoUnderTheirColumn(t *testing.T) {
	t.Parallel()
	u := applied2d("acme-prod/production/web/cdn")
	u.LastApply = nil
	u.Holding = []runs.Holding{{Run: "x9q2", Unreadable: errors.New("bad")}}
	u.Excluded = &runs.Excluded{Reason: "exclude block", Run: "x9q2"}
	lines := strings.Split(text(listview.Tree{From: path("acme-prod/production"), Units: []lists.Unit{u}, When: listedAt}.Rows(108)), "\n")

	row := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "cdn") })
	if row < 0 || row+2 >= len(lines) || !strings.Contains(lines[row], "production    —") {
		t.Fatalf("tree reads\n%s\nwant cdn's tier and last apply beside it, its flags under it", strings.Join(lines, "\n"))
	}
	record, excluded := lines[row+1], lines[row+2]
	at := strings.Index(record, "· x9q2's record can't be read")
	if at < 0 || strings.TrimSpace(record[:at]) != "" || uniseg.StringWidth(record[:at]) <= uniseg.StringWidth(lines[row][:strings.Index(lines[row], "—")]) ||
		strings.Index(excluded, "◌ excluded from runs") != at {
		t.Errorf("tree reads\n%s\nwant the flags under cdn in a column past its last apply", strings.Join(lines, "\n"))
	}
}

// A unit whose error its config ignored is flagged so, not as left out.
func TestAUnitWhoseErrorWasIgnoredIsFlaggedSo(t *testing.T) {
	t.Parallel()
	u := applied2d("acme-prod/production/api/database")
	u.Excluded = &runs.Excluded{Reason: "error ignored", Run: "x9q2"}

	got := text(listview.Tree{From: path("acme-prod/production"), Units: []lists.Unit{u}, When: listedAt}.Rows(108))

	if line := lineWith(got, "database"); !strings.HasSuffix(line, "◌ error ignored") || strings.Contains(got, "excluded") {
		t.Errorf("database reads %q, want it flagged ◌ error ignored", line)
	}
}

// The full form's headings name the run that last applied a unit; a unit
// no kept run applied reads a dash, claiming nothing.
func TestTheHeadingsNameTheRunAndANeverAppliedUnitReadsADash(t *testing.T) {
	t.Parallel()
	u := applied2d("acme-prod/production/api/database")
	u.LastApply = nil
	got := text(listview.Tree{From: path("acme-prod/production"), Units: []lists.Unit{applied2d("acme-prod/production/api/cache"), u}, When: listedAt}.Rows(108))

	if heading, _, _ := strings.Cut(got, "\n"); !strings.HasSuffix(heading, "applied  run") {
		t.Errorf("the headings read %q, want them to end with applied, then run", heading)
	}
	if line := lineWith(got, "database"); !strings.HasSuffix(line, "production    —") {
		t.Errorf("database reads %q, want a dash for its last apply", line)
	}
}

// A second run under way in a unit's row is one of its flags, its code
// whole, after the first, which takes the last apply's place.
func TestASecondRunUnderWayIsAFlag(t *testing.T) {
	t.Parallel()
	u := applied2d("acme-prod/production/api/database")
	u.Holding = []runs.Holding{
		{Run: "m3q9", Verb: config.VerbPlan, State: seam.StatePlanning},
		{Run: "p4r7", Verb: config.VerbApply, State: seam.StateApplying},
	}
	got := text(listview.Tree{From: path("acme-prod/production"), Units: []lists.Unit{u}, When: listedAt}.Rows(108))

	if line := lineWith(got, "database"); !strings.Contains(line, "⠋ planning in m3q9") || !strings.Contains(line, "⠋ p4r7") {
		t.Errorf("database reads %q, want m3q9 under way, then p4r7", line)
	}
}

// The lines under a name keep the tree's stems: a stem for the folder it's
// in where a sibling follows it.
func TestTheLinesUnderANameKeepTheStems(t *testing.T) {
	t.Parallel()
	long := "transit-gateway-attachments-and-route-tables-for-every-region"
	units := []lists.Unit{applied2d("acme-prod/production/api/" + long), applied2d("acme-prod/production/api/database")}
	lines := strings.Split(text(listview.Tree{From: path("acme-prod/production"), Units: units, When: listedAt}.Rows(108)), "\n")

	for i, line := range lines {
		if strings.Contains(line, long) && (i+1 == len(lines) || !strings.HasPrefix(lines[i+1], "   │  production")) {
			t.Errorf("under %q reads %q, want its stem, then its parts from its name's column", line, lines[min(i+1, len(lines)-1)])
		}
	}
}

// The tree takes its medium form from 70 columns, the last apply's column
// added, and its full form from 100, the tier's added.
func TestTheTreesFormComesFromTheWidth(t *testing.T) {
	t.Parallel()
	tree := listview.Tree{From: path("acme-prod/production"), Units: []lists.Unit{applied2d("acme-prod/production/api/database")}, When: listedAt}
	heading := func(width int) string { return strings.Split(text(tree.Rows(width)), "\n")[0] }
	tests := []struct {
		width         int
		applied, tier bool
	}{{69, false, false}, {70, true, false}, {99, true, false}, {100, true, true}}
	for _, tt := range tests {
		got := heading(tt.width)
		if strings.Contains(got, "applied") != tt.applied || strings.Contains(got, "tier") != tt.tier {
			t.Errorf("at %d the headings read %q, want applied %t and tier %t", tt.width, got, tt.applied, tt.tier)
		}
	}
}

// At 100 columns the full form draws its tier column in, so a drift and a
// run with its counts fit on the unit's row.
func TestTheFullFormKeepsADriftAndARunOnTheRowAt100(t *testing.T) {
	t.Parallel()
	u := applied2d("acme-prod/production/api/database")
	totals := seam.Totals{Add: 1, Change: 2, Replace: 1}
	u.Holding = []runs.Holding{{Run: "k7f2", Verb: config.VerbApply, State: seam.StateWaiting, Totals: &totals}}
	u.Drift = &runs.Drift{Resources: []string{"aws_security_group.db"}, Run: "k7f2", At: listedAt.Now}
	got := text(listview.Tree{From: path("acme-prod/production"), Units: []lists.Unit{u}, When: listedAt}.Rows(100))

	if line := lineWith(got, "database"); !strings.Contains(line, "production") || !strings.Contains(line, "▲ drift  ? k7f2 +1 ~2 ±1") {
		t.Errorf("tree reads\n%s\nwant database's tier, drift and k7f2 on its row", got)
	}
}

// A unit at the top of the tree shows its own tier, and the folders
// directly under it roll up as top folders do: every run that holds any of
// their units, and below 70 columns no count.
func TestAUnitAtTheTopShowsItsTierAndItsFoldersRollUpAsTopFolders(t *testing.T) {
	t.Parallel()
	held := applied2d("acme-prod/api/database")
	held.Tier = "staging"
	held.Holding = []runs.Holding{{Run: "k7f2", Verb: config.VerbApply, State: seam.StateWaiting}}
	units := []lists.Unit{applied2d("acme-prod"), held, applied2d("acme-prod/api/cache")}
	tree := listview.Tree{From: path("acme-prod"), Units: units, When: listedAt}

	if top := strings.Split(text(tree.Rows(120)), "\n")[1]; !strings.Contains(top, "production") {
		t.Errorf("the top row reads %q, want its own tier, production", top)
	}
	if api := lineWith(text(tree.Rows(52)), "api"); !strings.Contains(api, "? k7f2") || strings.Contains(api, "units") {
		t.Errorf("api reads %q, want k7f2, which holds one of its units, and no count", api)
	}
}

// A tree from no folder is the root's.
func TestATreeFromNoFolderIsTheRoots(t *testing.T) {
	t.Parallel()
	units := []lists.Unit{applied2d("acme-prod/vpc"), applied2d("acme-staging/vpc")}
	root := text(listview.Tree{From: path("."), Units: units, When: listedAt}.Rows(120))

	if got := text(listview.Tree{Units: units, When: listedAt}.Rows(120)); got != root {
		t.Errorf("the tree from no folder reads\n%s\nwant the root's\n%s", got, root)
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

// allocated is how many bytes a lay of a tree of units allocates, as the
// runtime counts them, whatever the machine's load.
func allocated(units []lists.Unit) uint64 {
	tree := listview.Tree{From: unit.Root(), Units: units, When: listedAt}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	tree.Rows(120)
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// A tree is laid out in work near linear in its units: four times as many
// allocate under eight times as much, where reading every unit for each
// folder would allocate sixteen.
func TestATreeIsLaidOutInWorkNearLinearInItsUnits(t *testing.T) {
	short, long := allocated(manyUnits(1000)), allocated(manyUnits(4000))
	if long > 8*short {
		t.Errorf("Rows allocated %d bytes of 4000 units against %d of 1000, want under eight times as many", long, short)
	}
}

func BenchmarkTreeRows(b *testing.B) {
	tree := listview.Tree{From: unit.Root(), Units: manyUnits(1000), When: listedAt}
	for b.Loop() {
		tree.Rows(120)
	}
}
