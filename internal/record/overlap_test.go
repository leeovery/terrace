package record_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// k7f2 is the agent's apply of acme-prod/production, at the point events
// leave it.
func k7f2(events ...seam.Event) []record.RunState {
	return []record.RunState{fold(append([]seam.Event{apply(api, database)}, events...)...)}
}

func TestOverlap(t *testing.T) {
	click := []seam.Event{summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick)}
	signin := []seam.Event{summary(1, 1, seam.NeedClickAndSignin, api), asks(1, seam.NeedClickAndSignin), approved}
	offer := []record.RunState{fold(plan(api, database), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick))}
	taken := []record.RunState{fold(plan(api, database), summary(1, 1, seam.NeedClick, api), asks(1, seam.NeedClick), approved)}
	tests := []struct {
		name     string
		runs     []record.RunState
		verb     seam.Verb
		units    []string
		inTheWay bool
	}{
		{"4.S1 an apply overlapping a waiting apply is refused", k7f2(click...), seam.VerbApply, []string{api}, true},
		{"4.S2 a plan overlapping a waiting apply runs", k7f2(click...), seam.VerbPlan, []string{api}, false},
		{"4.S3 a plan overlapping an applying apply is refused", k7f2(append(click, approved)...), seam.VerbPlan, []string{api}, true},
		{"4.S5 an apply overlapping a planning apply is refused", k7f2(), seam.VerbApply, []string{api, database}, true},
		{"4.S5 a plan overlapping a planning apply runs", k7f2(), seam.VerbPlan, []string{api, database}, false},
		{"a destroy overlapping a waiting apply is refused", k7f2(click...), seam.VerbDestroy, []string{database}, true},
		{"an apply overlapping a run waiting for the sign-in is refused", k7f2(signin...), seam.VerbApply, []string{api}, true},
		{"a plan overlapping a run waiting for the sign-in runs", k7f2(signin...), seam.VerbPlan, []string{api}, false},
		{"a plan overlapping a cancelling apply is refused",
			k7f2(append(click, approved, cancel)...), seam.VerbPlan, []string{api}, true},
		{"a plan overlapping a destroy that's destroying is refused",
			[]record.RunState{fold(allowed(destroy(api)))}, seam.VerbPlan, []string{api}, true},
		{"an apply of other units runs", k7f2(click...), seam.VerbApply, []string{etl}, false},
		{"an apply overlapping an apply that's done runs",
			k7f2(append(click, approved, finished(seam.StateDone))...), seam.VerbApply, []string{api}, false},
		{"an apply overlapping a plan's open offer runs", offer, seam.VerbApply, []string{api}, false},
		{"an apply overlapping a planning plan runs", []record.RunState{fold(plan(api))}, seam.VerbApply, []string{api}, false},
		{"an apply overlapping a taken offer is refused", taken, seam.VerbApply, []string{api}, true},
		{"a plan overlapping a taken offer that's applying is refused", taken, seam.VerbPlan, []string{api}, true},
		{"units are compared by their clean paths", k7f2(click...), seam.VerbApply, []string{api + "/"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			other, got := record.Overlap(tt.runs, tt.verb, tt.units)
			if got != tt.inTheWay {
				t.Fatalf("Overlap(%s %v) = %v, want %v", tt.verb, tt.units, got, tt.inTheWay)
			}
			if got && other.Code != "k7f2" {
				t.Errorf("Overlap(%s %v) names run %q, want k7f2", tt.verb, tt.units, other.Code)
			}
		})
	}
}
