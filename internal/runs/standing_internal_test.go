package runs

import (
	"errors"
	"testing"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// A close or expiry that took while what followed it failed is the run's
// state all the same; any other error stands.
func TestStandingTakesARecordedEvent(t *testing.T) {
	st := record.RunState{State: seam.StateFailed}
	if got, err := standing(st, &record.RecordedError{Run: st, Err: errors.New("disk full")}); err != nil || got.State != seam.StateFailed {
		t.Errorf("standing(a recorded close) = %s, %v; want failed, no error", got.State, err)
	}
	other := errors.New("no such folder")
	if _, err := standing(st, other); !errors.Is(err, other) {
		t.Errorf("standing(another error) = %v, want it", err)
	}
}
