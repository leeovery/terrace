package flow_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/flow"
)

// Decision 86: a unit Terragrunt left out reads in terrace's words, from
// the reason its report gave, and one terrace doesn't word is Terragrunt's.
func TestAnExcludedUnitReadsWhyInTerracesWords(t *testing.T) {
	t.Parallel()
	tests := []struct {
		reason string
		want   string
	}{
		{"exclude block", "left out by its exclude block"},
		{"--queue-exclude-dir", "left out by --queue-exclude-dir"},
		{"error ignored", "ran, and its error was ignored"},
		{"excluded", "left out by Terragrunt"},
		{"", "left out by Terragrunt"},
	}
	for _, tt := range tests {
		t.Run(tt.reason, func(t *testing.T) {
			t.Parallel()
			if got := flow.ExcludedWhy(tt.reason); got != tt.want {
				t.Errorf("ExcludedWhy(%q) = %q, want %q", tt.reason, got, tt.want)
			}
		})
	}
}
