package engine

import (
	"context"
	"errors"
	"fmt"
	"syscall"
	"testing"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
)

// firstWrite is a record that gives its first write as first does, and
// takes each later one.
type firstWrite struct {
	first   func(ctx context.Context, e seam.Event) (seam.Entry, error)
	written []seam.Event
}

func (w *firstWrite) Write(ctx context.Context, e seam.Event) (seam.Entry, error) {
	w.written = append(w.written, e)
	if len(w.written) == 1 {
		return w.first(ctx, e)
	}
	return seam.Entry{Event: e}, nil
}

// A stream goes on where the record took its event, though an error came
// with it, as a journal failing to close, and where its context's end gave
// up on one, keeping no error then; it stops where the record didn't take
// one, keeping why.
func TestAStreamStopsOnlyWhereTheRecordDidntTakeItsEvent(t *testing.T) {
	closed := &record.StateError{Err: fmt.Errorf("close events.jsonl: %w", syscall.EIO)}
	lost := &record.StateError{Err: fmt.Errorf("write events.jsonl: %w", syscall.ENOSPC)}
	tookWith := func(err error) func(context.Context, seam.Event) (seam.Entry, error) {
		return func(_ context.Context, e seam.Event) (seam.Entry, error) { return seam.Entry{Event: e}, err }
	}
	tests := []struct {
		name    string
		first   func(context.Context, seam.Event) (seam.Entry, error)
		ended   bool
		err     error
		stopped bool
	}{
		{"an event taken, its journal failing to close", tookWith(closed), false, closed, false},
		{"an event taken, its aftermath failing", tookWith(&record.RecordedError{Entry: seam.Entry{Event: seam.UnitStarted{}}, Err: closed}), false, closed, false},
		{"an event the record didn't take", func(context.Context, seam.Event) (seam.Entry, error) { return seam.Entry{}, lost }, false, lost, true},
		{"an event its context's end gave up on", func(ctx context.Context, _ seam.Event) (seam.Entry, error) {
			return seam.Entry{}, fmt.Errorf("lock the run: %w", ctx.Err())
		}, true, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, end := context.WithCancel(t.Context())
			if tt.ended {
				end()
			}
			defer end()
			w := &firstWrite{first: tt.first}
			s := newStream(w, seam.PhasePlan, 1, 1)

			s.see(ctx, terragrunt.Event{Unit: at(t, "acme-prod/vpc"), Kind: terragrunt.EventOutput, Text: "Refreshing state..."})

			want := 3 // the unit's start, the round's progress, and its line
			if tt.stopped {
				want = 1
			}
			if len(w.written) != want {
				t.Errorf("the stream wrote %d events, want %d", len(w.written), want)
			}
			if s.stopped != tt.stopped || !errors.Is(s.err, tt.err) || tt.err == nil && s.err != nil {
				t.Errorf("the stream stopped %t keeping %v, want stopped %t keeping %v", s.stopped, s.err, tt.stopped, tt.err)
			}
		})
	}
}
