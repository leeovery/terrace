package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"syscall"
	"testing"
	"time"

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

// clock is a wall clock a test moves.
type clock struct{ at time.Time }

func (c *clock) now() time.Time { return c.at }

// timedLine is a line of OpenTofu's for the run's unit of index unit, a
// time after the run's start.
type timedLine struct {
	after time.Duration
	unit  int
	text  string
}

// The estimate is the run's pace so far, for each unit still to settle: the
// time it has run for each unit settled, as coarse as the design reads it,
// whole seconds under a minute and whole minutes from one. It's none before
// a unit has settled, however long the run has gone, and none once every
// unit has.
func TestTheEstimateIsTheRunsPaceSoFar(t *testing.T) {
	const (
		going = "terraform_data.main: Creating..."
		done  = "Apply complete! Resources: 1 added, 0 changed, 0 destroyed."
	)
	tests := []struct {
		name  string
		units int
		lines []timedLine
		want  time.Duration
	}{
		{"none before a unit settles", 2, []timedLine{{0, 0, going}, {40 * time.Second, 1, going}}, 0},
		{"the time each settled took, for each left", 4, []timedLine{{0, 0, going}, {10 * time.Second, 0, done}}, 30 * time.Second},
		{"of every unit settled", 4, []timedLine{{0, 0, going}, {0, 1, going}, {10 * time.Second, 0, done}, {14 * time.Second, 1, done}}, 14 * time.Second},
		{"to a whole second under a minute", 3, []timedLine{{0, 0, going}, {12300 * time.Millisecond, 0, done}}, 25 * time.Second},
		{"a minute once it rounds to one", 2, []timedLine{{0, 0, going}, {59600 * time.Millisecond, 0, done}}, time.Minute},
		{"to a whole minute from a minute", 5, []timedLine{{0, 0, going}, {25 * time.Second, 0, done}}, 2 * time.Minute},
		{"none once every unit has settled", 2, []timedLine{{0, 0, going}, {0, 1, going}, {5 * time.Second, 0, done}, {9 * time.Second, 1, done}}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &clock{at: time.Date(2026, 11, 20, 14, 2, 0, 0, time.UTC)}
			began := c.at
			units := make([]terragrunt.Unit, tt.units)
			for i := range units {
				units[i] = terragrunt.Unit{Path: at(t, fmt.Sprintf("acme-prod/u%d", i))}
			}
			w := &scripted{}
			s := newStream(w, call{phase: seam.PhaseApply, round: 1, units: units, planned: toldChanges{}}, c.now)

			for _, l := range tt.lines {
				c.at = began.Add(l.after)
				s.see(t.Context(), terragrunt.Event{Unit: units[l.unit].Path, Kind: terragrunt.EventOutput, Text: l.text})
			}

			if got := lastProgress(t, w).Estimate; got != tt.want {
				t.Errorf("the estimate = %s, want %s", got, tt.want)
			}
		})
	}
}

// lastProgress is the last progress w was given.
func lastProgress(t *testing.T, w *scripted) seam.Progress {
	t.Helper()
	for _, e := range slices.Backward(w.written) {
		if p, ok := e.(seam.Progress); ok {
			return p
		}
	}
	t.Fatal("no progress written")
	return seam.Progress{}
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
			vpc := at(t, "acme-prod/vpc")
			s := newStream(w, call{phase: seam.PhasePlan, round: 1, units: []terragrunt.Unit{{Path: vpc}}}, time.Now)

			s.see(ctx, terragrunt.Event{Unit: vpc, Kind: terragrunt.EventOutput, Text: "Refreshing state..."})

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
