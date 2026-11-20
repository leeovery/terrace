package record_test

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"
	"testing"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
)

// Apart takes what the record gave beside no entry apart, through the
// joins and the *StateError it holds them in: the events it recorded
// first whose aftermath failed, and what the event met, once each. Each
// part is the state folder failing only where it holds the system's
// failure, so a refusal alone keeps its own kind. Where nothing was
// recorded, the event met the error whole; where only that, nothing else.
func TestApartTellsTheEventsRecordedFromWhatTheEventMet(t *testing.T) {
	refused := &record.RefusedError{Event: seam.TypeApplyStarted, Run: record.RunState{State: seam.StateExpired}}
	expiry := &record.RecordedError{Entry: seam.Entry{Event: seam.Answered{Answer: seam.AnswerExpired}},
		Err: fmt.Errorf("write state.jsonl: %w", &fs.PathError{Op: "open", Path: ".state.jsonl-1", Err: syscall.ENOSPC})}
	untidy := &record.RecordedError{Entry: seam.Entry{Event: seam.Answered{Answer: seam.AnswerExpired}},
		Err: errors.New("tidy the plan files of run k7f2: a plan names no unit of the run")}
	lost := &fs.PathError{Op: "write", Path: "events.jsonl", Err: syscall.EIO}
	tests := []struct {
		name           string
		err            error
		met, recorded  error
		metFailed      bool
		recordedFailed bool
	}{
		{"a refusal alone", errors.Join(refused), refused, nil, false, false},
		{"a refusal beside an expiry whose checkpoint failed", &record.StateError{Err: errors.Join(errors.Join(refused, errors.Join(expiry)))},
			refused, expiry, false, true},
		{"a write failing beside an expiry whose checkpoint failed", &record.StateError{Err: errors.Join(errors.Join(lost, errors.Join(expiry)))},
			lost, expiry, true, true},
		{"a refusal beside an expiry whose plans couldn't be tidied", errors.Join(refused, errors.Join(untidy)), refused, untidy, false, false},
		{"an expiry alone", errors.Join(expiry), nil, expiry, false, true},
		{"an expiry in words of their own beside a refusal", fmt.Errorf("%w: %w", refused, expiry), refused, nil, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			met, recorded := record.Apart(tt.err)

			if !errors.Is(met, tt.met) || tt.met == nil && met != nil {
				t.Errorf("Apart() met %v, want %v", met, tt.met)
			}
			if !errors.Is(recorded, tt.recorded) || tt.recorded == nil && recorded != nil {
				t.Errorf("Apart() recorded %v, want %v", recorded, tt.recorded)
			}
			if tt.recorded != nil && errors.Is(met, tt.recorded) {
				t.Errorf("Apart() met %v, want %v given once, as recorded", met, tt.recorded)
			}
			if _, failed := errors.AsType[*record.StateError](met); tt.recorded != nil && failed != tt.metFailed {
				t.Errorf("Apart() met %v, the state folder failing %t, want %t", met, failed, tt.metFailed)
			}
			if _, failed := errors.AsType[*record.StateError](recorded); tt.recorded != nil && failed != tt.recordedFailed {
				t.Errorf("Apart() recorded %v, the state folder failing %t, want %t", recorded, failed, tt.recordedFailed)
			}
		})
	}
}
