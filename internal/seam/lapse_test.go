package seam_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/seam"
)

// 87.6: one rule reads how far an expired round had come from its plain
// facts, for the record and the run's view alike.
func TestLapseFactsReadOneRule(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		facts seam.LapseFacts
		want  seam.Lapse
	}{
		{"a plan's offer not taken", seam.LapseFacts{Plan: true}, seam.LapsePlan},
		{"a plan's offer not taken, whatever else", seam.LapseFacts{Plan: true, Approved: true, AwaitingSignIn: true}, seam.LapsePlan},
		{"a taken offer's round not approved", seam.LapseFacts{Plan: true, OfferTaken: true}, seam.LapseUnapproved},
		{"not approved", seam.LapseFacts{}, seam.LapseUnapproved},
		{"approved, not applied", seam.LapseFacts{Approved: true}, seam.LapseApproved},
		{"approved, waiting for the delete sign-in", seam.LapseFacts{Approved: true, AwaitingSignIn: true}, seam.LapseSigningIn},
		{"a taken offer approved", seam.LapseFacts{Plan: true, OfferTaken: true, Approved: true}, seam.LapseApproved},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := tt.facts.Lapse()
			if got != tt.want {
				t.Errorf("%+v.Lapse() = %d, want %d", tt.facts, got, tt.want)
			}
			if approved := tt.want == seam.LapseApproved || tt.want == seam.LapseSigningIn; got.Approved() != approved {
				t.Errorf("%+v.Lapse().Approved() = %v, want %v", tt.facts, got.Approved(), approved)
			}
		})
	}
}
