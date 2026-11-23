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
	"github.com/leeovery/terrace/internal/unit"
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
// time it has run, from its start, for each unit settled, unrounded, which
// the view rounds. It's none before a unit has settled, however long the
// run has gone, and none once every unit has.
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
		{"from the run's start, not its unit's", 2, []timedLine{{5 * time.Second, 0, going}, {15 * time.Second, 0, done}}, 15 * time.Second},
		{"unrounded", 3, []timedLine{{0, 0, going}, {12300 * time.Millisecond, 0, done}}, 24600 * time.Millisecond},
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
			s := newStream(w, call{phase: seam.PhaseApply, round: 1, command: "apply", units: units, planned: toldChanges{}}, c.now)

			for _, l := range tt.lines {
				c.at = began.Add(l.after)
				s.see(t.Context(), tofuLine(units[l.unit].Path, "apply", l.text))
			}

			if got := lastProgress(t, w).Estimate; got != tt.want {
				t.Errorf("the estimate = %s, want %s", got, tt.want)
			}
		})
	}
}

// 4.1.6: a unit starts at its first line of the run's command. A destroy's
// Terragrunt inits each dependency at its start to read its outputs for
// its dependent, which starts none of them: each is queued until it
// destroys, and took as long as its destroy did.
func TestAUnitStartsAtItsFirstLineOfTheRunsCommand(t *testing.T) {
	c := &clock{at: time.Date(2026, 11, 20, 14, 2, 0, 0, time.UTC)}
	began := c.at
	app, vpc, base := at(t, "acme-prod/app"), at(t, "acme-prod/vpc"), at(t, "acme-prod/base")
	units := []terragrunt.Unit{{Path: app, Dependencies: []unit.Path{vpc}}, {Path: vpc, Dependencies: []unit.Path{base}}, {Path: base}}
	w := &scripted{}
	s := newStream(w, call{phase: seam.PhaseApply, round: 1, command: "destroy", units: units, planned: destroyedChanges{}}, c.now)
	initLine := func(u unit.Path) terragrunt.Event {
		return terragrunt.Event{Kind: terragrunt.EventLog, Unit: u, Level: terragrunt.LevelInfo, Command: "init", Text: "Initializing the backend..."}
	}
	steps := []struct {
		after time.Duration
		e     terragrunt.Event
	}{
		{0, initLine(base)},
		{0, initLine(vpc)},
		{0, initLine(app)},
		{0, tofuLine(base, "output", `{"id":{"value":"base-1"}}`)},
		{time.Second, tofuLine(app, "destroy", "terraform_data.x: Destroying... [id=1]")},
		{120 * time.Second, tofuLine(app, "destroy", "Destroy complete! Resources: 1 destroyed.")},
		{121 * time.Second, tofuLine(vpc, "destroy", "terraform_data.x: Destroying... [id=2]")},
		{123 * time.Second, tofuLine(vpc, "destroy", "Destroy complete! Resources: 1 destroyed.")},
		{124 * time.Second, tofuLine(base, "destroy", "terraform_data.x: Destroying... [id=3]")},
		{126 * time.Second, tofuLine(base, "destroy", "Destroy complete! Resources: 1 destroyed.")},
	}
	for i, st := range steps {
		c.at = began.Add(st.after)
		s.see(t.Context(), st.e)
		if i == 3 && len(s.started) != 0 {
			t.Errorf("%d units started once the dependencies' outputs are read, want none", len(s.started))
		}
		if i == 4 {
			if p := lastProgress(t, w); p.Running != 1 || p.Queued != 2 {
				t.Errorf("the progress as the dependent destroys = %+v, want it running, 2 queued", p)
			}
		}
	}

	want := map[unit.Path]time.Duration{app: 119 * time.Second, vpc: 2 * time.Second, base: 2 * time.Second}
	for _, ev := range s.order {
		if a := ev.(seam.UnitApplied); a.Duration != want[a.Unit] {
			t.Errorf("%s took %s, want %s", a.Unit, a.Duration, want[a.Unit])
		}
	}
	if len(s.order) != 3 {
		t.Errorf("%d units settled, want all 3", len(s.order))
	}
}

// 4.1.6: a line starts no unit but one of the run's units, at its first
// line of the run's command, so no unit is ever queued below zero. A unit
// the run doesn't take starts nothing, as one unchanged, which an apply
// round's Terragrunt doesn't run, or a dependency it reads the outputs of;
// nor does one of the run's units, initialised or read for its outputs.
func TestALineOfAnotherUnitOrCommandStartsNothing(t *testing.T) {
	database, vpc := at(t, "acme-prod/database"), at(t, "acme-prod/vpc")
	tests := []struct {
		name string
		said []terragrunt.Event
	}{
		{"a unit the run doesn't take, saying a line of the run's command", []terragrunt.Event{tofuLine(vpc, "apply", "terraform_data.main: Refreshing state... [id=vpc-1]")}},
		{"a unit the run doesn't take, read for its outputs", []terragrunt.Event{tofuLine(vpc, "init", "Initializing the backend..."), tofuLine(vpc, "output", `{"id":{"value":"vpc-1"}}`)}},
		{"one of the run's units, initialised", []terragrunt.Event{tofuLine(database, "init", "Initializing the backend...")}},
		{"one of the run's units, read for its outputs", []terragrunt.Event{tofuLine(database, "output", `{"endpoint":{"value":"db-1"}}`)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := &scripted{}
			s := newStream(w, call{phase: seam.PhaseApply, round: 1, command: "apply", units: []terragrunt.Unit{{Path: database, Dependencies: []unit.Path{vpc}}}, planned: toldChanges{}}, time.Now)

			for _, e := range tt.said {
				s.see(t.Context(), e)
			}
			before := slices.Clone(w.written)
			s.see(t.Context(), tofuLine(database, "apply", "aws_db_instance.main: Modifying... [id=acme-prod]"))

			if started := startsIn(before); len(started) != 0 {
				t.Errorf("%v started before api/database's first line of the run's command, want none", started)
			}
			if started := startsIn(w.written); !slices.Equal(started, []unit.Path{database}) {
				t.Errorf("the units started = %v, want api/database alone", started)
			}
			for _, e := range w.written {
				if p, ok := e.(seam.Progress); ok && (p.Queued < 0 || p.Total != 1) {
					t.Errorf("a progress = %+v, want of api/database alone, none queued below zero", p)
				}
			}
		})
	}
}

// A unit Terragrunt retries starts over: the record says so, so what
// OpenTofu said of its last attempt is let go, and its clock counts from
// the new attempt. A unit not started, or settled, starts nothing over.
func TestARetriedUnitStartsOver(t *testing.T) {
	c := &clock{at: time.Date(2026, 11, 20, 14, 2, 0, 0, time.UTC)}
	began := c.at
	app, vpc, base := at(t, "acme-prod/app"), at(t, "acme-prod/vpc"), at(t, "acme-prod/base")
	units := []terragrunt.Unit{{Path: app}, {Path: vpc}, {Path: base}}
	w := &scripted{}
	s := newStream(w, call{phase: seam.PhaseApply, round: 1, command: "apply", units: units, planned: toldChanges{}}, c.now)
	retry := func(u unit.Path) terragrunt.Event {
		return terragrunt.Event{Kind: terragrunt.EventRetry, Unit: u, Level: terragrunt.LevelWarn, Command: "apply", Text: "Encountered retryable error: transient"}
	}
	steps := []struct {
		after time.Duration
		e     terragrunt.Event
	}{
		{0, retry(vpc)},
		{0, tofuLine(app, "apply", "terraform_data.x: Creating...")},
		{0, tofuLine(base, "apply", "Apply complete! Resources: 0 added, 0 changed, 0 destroyed.")},
		{10 * time.Second, retry(app)},
		{10 * time.Second, retry(base)},
		{12 * time.Second, tofuLine(app, "apply", "Apply complete! Resources: 1 added, 0 changed, 0 destroyed.")},
	}
	for _, st := range steps {
		c.at = began.Add(st.after)
		s.see(t.Context(), st.e)
	}

	if started := startsIn(w.written); !slices.Equal(started, []unit.Path{app, base, app}) {
		t.Errorf("the units started = %v, want app, base, then app over again", started)
	}
	if len(s.order) != 2 || s.order[1].(seam.UnitApplied).Duration != 2*time.Second {
		t.Errorf("settled %v, want app's apply to have taken its second attempt's 2s", s.order)
	}
}

// One retry is one start over: Terragrunt's warning of it is two lines,
// each an EventRetry, the second the attempt it makes.
func TestOneRetryStartsOverOnce(t *testing.T) {
	c := &clock{at: time.Date(2026, 11, 20, 14, 2, 0, 0, time.UTC)}
	app := at(t, "acme-prod/app")
	w := &scripted{}
	s := newStream(w, call{phase: seam.PhasePlan, round: 1, command: "plan", units: []terragrunt.Unit{{Path: app}}, planned: toldChanges{}}, c.now)
	s.see(t.Context(), tofuLine(app, "plan", "OpenTofu will perform the following actions:"))
	for _, line := range []string{"Encountered retryable error: transient", "Attempt 1 of 2. Waiting 1 second(s) before retrying..."} {
		s.see(t.Context(), terragrunt.Event{Kind: terragrunt.EventRetry, Unit: app, Level: terragrunt.LevelWarn, Command: "plan", Text: line})
	}
	if started := startsIn(w.written); !slices.Equal(started, []unit.Path{app, app}) {
		t.Errorf("the units started = %v, want app, then app over again once", started)
	}
}

// startsIn are the units written started.
func startsIn(written []seam.Event) []unit.Path {
	var out []unit.Path
	for _, e := range written {
		if started, ok := e.(seam.UnitStarted); ok {
			out = append(out, started.Unit)
		}
	}
	return out
}

// 4.3.3: an apply with no plan phase counts among the round's units of no
// changes as OpenTofu's counts say, as the close does: one that only
// imports or forgets names no change, yet changed something.
func TestAnApplyCountsAsNoChangesAsItsCountsSay(t *testing.T) {
	tests := []struct {
		name string
		last string
		want int
	}{
		{"of nothing", "Apply complete! Resources: 0 added, 0 changed, 0 destroyed.", 1},
		{"of an import", "Apply complete! Resources: 1 imported, 0 added, 0 changed, 0 destroyed.", 0},
		{"of a forget", "Apply complete! Resources: 0 added, 0 changed, 0 destroyed, 1 forgotten.", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := at(t, "acme-prod/app")
			w := &scripted{}
			s := newStream(w, call{phase: seam.PhaseApply, round: 1, command: "apply", units: []terragrunt.Unit{{Path: u}}, planned: toldChanges{}}, time.Now)

			s.see(t.Context(), tofuLine(u, "apply", tt.last))

			if p := lastProgress(t, w); p.Done != 1 || p.NoChanges != tt.want {
				t.Errorf("the progress = %+v, want 1 done, %d of no changes", p, tt.want)
			}
		})
	}
}

// tofuLine is a line of OpenTofu's stdout for u, running command.
func tofuLine(u unit.Path, command, text string) terragrunt.Event {
	return terragrunt.Event{Kind: terragrunt.EventOutput, Unit: u, Level: terragrunt.LevelStdout, Command: command, Text: text}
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
			s := newStream(w, call{phase: seam.PhasePlan, round: 1, command: "plan", units: []terragrunt.Unit{{Path: vpc}}}, time.Now)

			s.see(ctx, tofuLine(vpc, "plan", "Refreshing state..."))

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
