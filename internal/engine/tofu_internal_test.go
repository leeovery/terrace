package engine

import (
	"testing"

	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

func testPath(t *testing.T) unit.Path {
	t.Helper()
	p, err := unit.ParsePath("acme-prod/production/api/database")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A unit's command ends at OpenTofu's own last line of it: a plan saved, a
// plan of no changes, and an apply's or destroy's count, of nothing or
// not.
func TestReadEndsAUnitAtOpenTofusLastLine(t *testing.T) {
	tests := []struct {
		line string
		want unitEnd
	}{
		{"Saved the plan to:", unitEndPlanned},
		{"No changes. Your infrastructure matches the configuration.", unitEndUnchanged},
		{"No changes. No objects need to be destroyed.", unitEndUnchanged},
		{"Apply complete! Resources: 1 added, 0 changed, 0 destroyed.", unitEndApplied},
		{"Apply complete! Resources: 0 added, 0 changed, 0 destroyed.", unitEndApplied},
		{"Destroy complete! Resources: 2 destroyed.", unitEndApplied},
		{"Plan: 1 to add, 0 to change, 0 to destroy.", unitEndNone},
		{"aws_db_instance.main: Creation complete after 4s [id=acme-prod]", unitEndNone},
		{"/private/tmp/run/plans/acme-prod/tfplan.tfplan", unitEndNone},
	}
	for _, tt := range tests {
		t.Run(tt.line, func(t *testing.T) {
			if got := newTofuLines().read(testPath(t), tt.line); got != tt.want {
				t.Errorf("read(%q) = %v, want %v", tt.line, got, tt.want)
			}
		})
	}
}

// OpenTofu's counts read with or without "to", any order, and a word it
// doesn't count passes over.
func TestCountsReadOpenTofusLists(t *testing.T) {
	tests := []struct {
		list string
		want seam.Totals
	}{
		{"1 added, 2 changed, 3 destroyed", seam.Totals{Add: 1, Change: 2, Destroy: 3}},
		{"2 to add, 1 to change, 0 to destroy", seam.Totals{Add: 2, Change: 1}},
		{"1 imported, 1 added, 0 changed, 0 destroyed", seam.Totals{Import: 1, Add: 1}},
		{"1 to import, 0 to add, 0 to change, 0 to destroy, 1 to forget", seam.Totals{Import: 1, Forget: 1}},
		{"4 destroyed", seam.Totals{Destroy: 4}},
		{"3 frobnicated, 1 added", seam.Totals{Add: 1}},
	}
	for _, tt := range tests {
		t.Run(tt.list, func(t *testing.T) {
			if got := counts(tt.list); got != tt.want {
				t.Errorf("counts(%q) = %+v, want %+v", tt.list, got, tt.want)
			}
		})
	}
}

// What a failed unit applied of a planned change is only what OpenTofu's
// per-resource lines say: a change with all its lines applied, one missing
// any not, and one no line finishes, nothing either way. A change not
// applied stands as it was where none of its lines finished.
func TestTellSaysOnlyWhatOpenTofusLinesSay(t *testing.T) {
	const db = "aws_db_instance.main"
	tests := []struct {
		name      string
		change    seam.Change
		lines     []string
		wantTold  told
		wantStand bool
	}{
		{"an add created", seam.Change{Kind: seam.ChangeKindAdd, Address: db}, []string{db + ": Creation complete after 1s"}, toldApplied, false},
		{"an add not created", seam.Change{Kind: seam.ChangeKindAdd, Address: db}, nil, toldNotApplied, false},
		{"a change modified", seam.Change{Kind: seam.ChangeKindChange, Address: db}, []string{db + ": Modifications complete after 1s"}, toldApplied, false},
		{"a change not modified", seam.Change{Kind: seam.ChangeKindChange, Address: db}, nil, toldNotApplied, true},
		{"a destroy destroyed", seam.Change{Kind: seam.ChangeKindDestroy, Address: db}, []string{db + ": Destruction complete after 1s"}, toldApplied, false},
		{"a destroy not destroyed", seam.Change{Kind: seam.ChangeKindDestroy, Address: db}, nil, toldNotApplied, true},
		{
			"a replacement destroyed and created", seam.Change{Kind: seam.ChangeKindReplace, Address: db},
			[]string{db + ": Destruction complete after 1s", db + ": Creation complete after 9s"}, toldApplied, false,
		},
		{"a replacement destroyed alone", seam.Change{Kind: seam.ChangeKindReplace, Address: db}, []string{db + ": Destruction complete after 1s"}, toldNotApplied, false},
		{
			"a replacement created before it destroyed its deposed object", seam.Change{Kind: seam.ChangeKindReplace, Address: db},
			[]string{db + ": Creation complete after 9s", db + " (deposed object 1a2b3c4d): Destruction complete after 1s"}, toldApplied, false,
		},
		{"a replacement created alone", seam.Change{Kind: seam.ChangeKindReplace, Address: db}, []string{db + ": Creation complete after 9s"}, toldNotApplied, false},
		{"a replacement untouched", seam.Change{Kind: seam.ChangeKindReplace, Address: db}, nil, toldNotApplied, true},
		{
			"a replacement whose deposed object another change claims", seam.Change{Kind: seam.ChangeKindReplace, Address: db},
			[]string{db + ": Creation complete after 9s", db + " (deposed object 9f8e7d6c): Destruction complete after 1s"}, toldNotApplied, false,
		},
		{
			"a deposed object's destroy", seam.Change{Kind: seam.ChangeKindDestroy, Address: db, Deposed: "9f8e7d6c"},
			[]string{db + " (deposed object 9f8e7d6c): Destruction complete after 1s"}, toldApplied, false,
		},
		{"another resource's line", seam.Change{Kind: seam.ChangeKindChange, Address: db}, []string{"aws_db_instance.replica: Modifications complete after 1s"}, toldNotApplied, true},
		{"a move, which no line finishes", seam.Change{Kind: seam.ChangeKindMove, Address: db}, nil, toldNothing, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u, lines := testPath(t), newTofuLines()
			for _, line := range tt.lines {
				lines.read(u, line)
			}

			got, stands := lines.tell(u, tt.change, map[string]bool{"9f8e7d6c": true})

			if got != tt.wantTold || stands != tt.wantStand {
				t.Errorf("tell(%+v) = %v, standing %t, want %v, %t", tt.change, got, stands, tt.wantTold, tt.wantStand)
			}
		})
	}
}
