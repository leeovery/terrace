package record

import (
	"reflect"
	"testing"

	"github.com/leeovery/terrace/internal/seam"
)

// tallies says of every event type what Take does with it, so the record's
// close of a dead run reads every event a Tally takes, and decodes no
// other.
func TestTalliesAgreesWithTake(t *testing.T) {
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
			tally := NewTally()

			tally.Take(ev)

			if got, want := tallies(typ), !reflect.DeepEqual(tally, NewTally()); got != want {
				t.Errorf("tallies(%s) = %v, want %v, as Take has it", typ, got, want)
			}
		})
	}
}
