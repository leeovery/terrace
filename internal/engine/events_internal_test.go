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

// written is what a record gives a write of e on ctx.
type written func(ctx context.Context, e seam.Event) (seam.Entry, error)

// took is a write the record took, err coming with it.
func took(err error) written {
	return func(_ context.Context, e seam.Event) (seam.Entry, error) { return seam.Entry{Event: e}, err }
}

// refused is a write the record didn't take, as err says.
func refused(err error) written {
	return func(context.Context, seam.Event) (seam.Entry, error) { return seam.Entry{}, err }
}

// scripted is a record that gives each write as its script says, in turn,
// and takes each past the script's end.
type scripted struct {
	script  []written
	written []seam.Event
}

func (w *scripted) Write(ctx context.Context, e seam.Event) (seam.Entry, error) {
	w.written = append(w.written, e)
	if n := len(w.written) - 1; n < len(w.script) {
		return w.script[n](ctx, e)
	}
	return seam.Entry{Event: e}, nil
}

// A stream goes on where the record took its event, though an error came
// with it, as a journal failing to close, and where its context's end gave
// up on one, keeping no error then. It stops where the record didn't take
// one, keeping why beside what it kept before, and what the record
// recorded first, as an expiry whose aftermath failed.
func TestAStreamStopsOnlyWhereTheRecordDidntTakeItsEvent(t *testing.T) {
	closed := &record.StateError{Err: fmt.Errorf("close events.jsonl: %w", syscall.EIO)}
	checkpoint := &record.RecordedError{Entry: seam.Entry{Event: seam.UnitStarted{}}, Err: fmt.Errorf("sync events.jsonl: %w", syscall.EIO)}
	lost := &record.StateError{Err: fmt.Errorf("write events.jsonl: %w", syscall.ENOSPC)}
	expired := &record.RefusedError{Event: seam.TypeUnitStarted, Run: record.RunState{State: seam.StateExpired}}
	expiry := &record.RecordedError{Entry: seam.Entry{Event: seam.Answered{Answer: seam.AnswerExpired}}, Err: fmt.Errorf("sync events.jsonl: %w", syscall.EIO)}
	tests := []struct {
		name    string
		script  []written
		ended   bool
		written int
		stopped bool
		holds   []error
	}{
		{"an event taken, its journal failing to close", []written{took(closed)}, false, 3, false, []error{closed}},
		{"an event taken, its aftermath failing", []written{took(checkpoint)}, false, 3, false, []error{checkpoint}},
		{"an event the record didn't take", []written{refused(lost)}, false, 1, true, []error{lost}},
		{"an event refused beside an expiry whose aftermath failed",
			[]written{refused(&record.StateError{Err: errors.Join(errors.Join(expired, errors.Join(expiry)))})}, false, 1, true, []error{expired, expiry}},
		{"an event the record didn't take, after one it took beside a failure", []written{took(checkpoint), refused(lost)}, false, 2, true, []error{checkpoint, lost}},
		{"an event its context's end gave up on", []written{func(ctx context.Context, _ seam.Event) (seam.Entry, error) {
			return seam.Entry{}, fmt.Errorf("lock the run: %w", ctx.Err())
		}}, true, 3, false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, end := context.WithCancel(t.Context())
			if tt.ended {
				end()
			}
			defer end()
			w := &scripted{script: tt.script}
			s := newStream(w, seam.PhasePlan, 1, 1)

			s.see(ctx, terragrunt.Event{Unit: at(t, "acme-prod/vpc"), Kind: terragrunt.EventOutput, Text: "Refreshing state..."})

			if len(w.written) != tt.written || s.stopped != tt.stopped {
				t.Errorf("the stream wrote %d of its 3 events, stopped %t; want %d, stopped %t", len(w.written), s.stopped, tt.written, tt.stopped)
			}
			for _, want := range tt.holds {
				if !errors.Is(s.err, want) {
					t.Errorf("the stream kept %v, want %v in it", s.err, want)
				}
			}
			if tt.holds == nil && s.err != nil {
				t.Errorf("the stream kept %v, want no error", s.err)
			}
		})
	}
}
