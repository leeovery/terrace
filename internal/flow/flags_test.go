package flow_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// 7.3.6, decision 86: a destroy's folded flag leads with its verb, and
// counts other resources where the round raises a flag of its own that
// names a destroy, so the two never read as one count.
func TestAFoldedDestroyCountsTheResourcesNoOtherFlagNames(t *testing.T) {
	t.Parallel()
	data, other := pathOf(t, "acme-prod/production/data"), pathOf(t, "acme-prod/production/web")
	folded := seam.Flag{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDestroy, Count: 24}
	bucket := seam.Flag{Level: seam.FlagLevelRed, Kind: seam.FlagKindDestroy, Address: "aws_s3_bucket.logs", Unit: data, HoldsData: true}
	replace := seam.Flag{Level: seam.FlagLevelRed, Kind: seam.FlagKindReplace, Address: "aws_db_instance.main", Unit: data}
	tests := []struct {
		name    string
		flags   []seam.Flag
		applies []unit.Path
		want    string
	}{
		{"alone", []seam.Flag{folded}, []unit.Path{data}, "destroys 24 resources"},
		{"under a replace", []seam.Flag{replace, folded}, []unit.Path{data}, "destroys 24 resources"},
		{"under a destroy of its own", []seam.Flag{bucket, folded}, []unit.Path{data}, "destroys 24 other resources"},
		{"beside a destroy the round doesn't raise", []seam.Flag{bucket, folded}, []unit.Path{other}, "destroys 24 resources"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			sum := seam.Summary{Round: 1, Needs: seam.NeedClick, Flags: tt.flags, Applies: tt.applies}
			if got := flow.FlagWhat(folded, sum); got != tt.want {
				t.Errorf("the folded flag among %d reads %q, want %q", len(tt.flags), got, tt.want)
			}
		})
	}
}

// The compact summary prints every flag, a destroy the round doesn't
// raise among them, so its folded destroy counts other resources beside it.
func TestTheCompactSummarysFoldedDestroyCountsWhatItPrints(t *testing.T) {
	t.Parallel()
	data, other := pathOf(t, "acme-prod/production/data"), pathOf(t, "acme-prod/production/web")
	folded := seam.Flag{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDestroy, Count: 24}
	bucket := seam.Flag{Level: seam.FlagLevelRed, Kind: seam.FlagKindDestroy, Address: "aws_s3_bucket.logs", Unit: data}
	sum := seam.Summary{Round: 1, Needs: seam.NeedClick, Flags: []seam.Flag{bucket, folded}, Applies: []unit.Path{other}}
	if got, want := flow.CompactFlagWhat(folded, sum), "destroys 24 other resources"; got != want {
		t.Errorf("the compact summary's folded flag reads %q, want %q", got, want)
	}
}

// pathOf is the unit at s.
func pathOf(t *testing.T, s string) unit.Path {
	t.Helper()
	p, err := unit.ParsePath(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
