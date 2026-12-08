package flow_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/seam"
)

// 7.3.6, decision 86: a destroy's folded flag leads with its verb, and
// counts other resources where a flag of its own above it names a destroy,
// so the two never read as one count.
func TestAFoldedDestroyCountsTheResourcesNoOtherFlagNames(t *testing.T) {
	t.Parallel()
	folded := seam.Flag{Level: seam.FlagLevelAmber, Kind: seam.FlagKindDestroy, Count: 24}
	bucket := seam.Flag{Level: seam.FlagLevelRed, Kind: seam.FlagKindDestroy, Address: "aws_s3_bucket.logs", HoldsData: true}
	replace := seam.Flag{Level: seam.FlagLevelRed, Kind: seam.FlagKindReplace, Address: "aws_db_instance.main"}
	tests := []struct {
		name  string
		flags []seam.Flag
		want  string
	}{
		{"alone", []seam.Flag{folded}, "destroys 24 resources"},
		{"under a replace", []seam.Flag{replace, folded}, "destroys 24 resources"},
		{"under a destroy of its own", []seam.Flag{bucket, folded}, "destroys 24 other resources"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := flow.FlagWhat(folded, seam.Summary{Round: 1, Flags: tt.flags}); got != tt.want {
				t.Errorf("the folded flag among %d reads %q, want %q", len(tt.flags), got, tt.want)
			}
		})
	}
}
