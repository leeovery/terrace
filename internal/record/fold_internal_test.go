package record

import (
	"testing"

	"github.com/leeovery/terrace/internal/seam"
)

// folds says of every event type what Fold does with it: a type the state
// folds from has a transition, and one that leaves it as it was has none.
// A checkpoint built on folds keeps every line Fold needs.
func TestFoldsAgreesWithTransition(t *testing.T) {
	samples := map[seam.Type]seam.Event{}
	for _, ev := range []seam.Event{
		seam.RunStarted{}, seam.UnitStarted{}, seam.UnitOutput{}, seam.UnitPlanned{}, seam.UnitApplied{},
		seam.UnitFailed{}, seam.UnitSkipped{}, seam.UnitExcluded{}, seam.Progress{}, seam.Summary{},
		seam.NoteAttached{}, seam.ApprovalWaiting{}, seam.ApplyStarted{}, seam.Answered{}, seam.ClickHeld{}, seam.CancelRequested{},
		seam.SignInStarted{}, seam.SignedIn{}, seam.RoundFinished{}, seam.RunFinished{},
	} {
		samples[ev.Type()] = ev
	}
	for _, typ := range seam.Types() {
		t.Run(string(typ), func(t *testing.T) {
			ev, ok := samples[typ]
			if !ok {
				t.Fatalf("no sample of %s", typ)
			}
			if got, want := folds(typ), transition(seam.Entry{Event: ev}) != nil; got != want {
				t.Errorf("folds(%s) = %v, want %v, as Fold has it", typ, got, want)
			}
		})
	}
}
