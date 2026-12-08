package engine

import (
	"testing"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// The reasons the record keeps for a unit left out are Terragrunt's, as the
// report reader names them, and the run view words each it knows in its
// own: the two lists can't drift apart.
func TestTheViewWordsEachReasonTheRecordKeepsForAUnitLeftOut(t *testing.T) {
	t.Parallel()
	u, err := unit.ParsePath("acme-prod/production/network/transit")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		res  terragrunt.Result
		want string
	}{
		{"its exclude block", terragrunt.Result{Status: terragrunt.StatusExcluded, Reason: terragrunt.ReasonExcludeBlock},
			"left out by its exclude block"},
		// Terragrunt's report names --queue-exclude-dir as its reason, a
		// value the report reader keeps as written, with no name of its own.
		{"--queue-exclude-dir", terragrunt.Result{Status: terragrunt.StatusExcluded, Reason: "--queue-exclude-dir"},
			"left out by --queue-exclude-dir"},
		{"an error ignored", terragrunt.Result{Status: terragrunt.StatusErrorIgnored, Reason: terragrunt.ReasonErrorIgnored},
			"its Terragrunt config ignores this error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			tt.res.Unit = u
			ex := excludedOf(tt.res)
			if got := flow.ExcludedWhy(ex.Reason); got != tt.want {
				t.Errorf("a unit left out for %q reads %q, want %q", tt.res.Reason, got, tt.want)
			}
		})
	}
}
