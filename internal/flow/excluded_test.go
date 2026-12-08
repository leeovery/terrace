package flow_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/flow"
)

// Decision 86: a unit Terragrunt's report gives a reason for reads in
// terrace's words, from that reason: one whose error its config ignores ran,
// so isn't excluded, and a reason terrace doesn't word is Terragrunt's.
func TestAUnitWithAReasonReadsInTerracesWords(t *testing.T) {
	t.Parallel()
	tests := []struct {
		reason string
		want   string
	}{
		{"exclude block", "excluded · left out by its exclude block"},
		{"--queue-exclude-dir", "excluded · left out by --queue-exclude-dir"},
		{"error ignored", "error ignored · its Terragrunt config ignores this error"},
		{"excluded", "excluded · left out by Terragrunt"},
		{"", "excluded · left out by Terragrunt"},
	}
	for _, tt := range tests {
		t.Run(tt.reason, func(t *testing.T) {
			t.Parallel()
			if got := flow.ExcludedLabel(tt.reason) + " · " + flow.ExcludedWhy(tt.reason); got != tt.want {
				t.Errorf("a unit for reason %q reads %q, want %q", tt.reason, got, tt.want)
			}
		})
	}
}
