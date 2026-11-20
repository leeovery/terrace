package engine

import (
	"context"
	"errors"
	"strings"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// stream turns a Terragrunt run's log, as it's written, into the run's
// events: a unit started at its first line, each line of the tools' own
// output, and the round's progress as units start and OpenTofu says they
// finished. It keeps what OpenTofu's lines say of each unit for the
// unit's result.
type stream struct {
	run       *record.Run
	phase     seam.Phase
	round     int
	total     int
	started   map[unit.Path]bool
	finished  map[unit.Path]bool
	noChanges int
	tofu      *tofuLines
	// err is the first error writing an event gave, and stopped whether the
	// record stopped taking them: an event recorded whose aftermath failed
	// doesn't stop them, nor does a write its context's end gave up on.
	err     error
	stopped bool
}

func newStream(run *record.Run, phase seam.Phase, round int, total int) *stream {
	return &stream{
		run: run, phase: phase, round: round, total: total,
		started: map[unit.Path]bool{}, finished: map[unit.Path]bool{}, tofu: newTofuLines(),
	}
}

// see takes e, one line of the run's log about a unit or the run.
func (s *stream) see(ctx context.Context, e terragrunt.Event) {
	if e.Unit.IsZero() {
		return
	}
	if !s.started[e.Unit] {
		s.started[e.Unit] = true
		s.write(ctx, seam.UnitStarted{Unit: e.Unit, Phase: s.phase, Round: s.round})
		s.progress(ctx)
	}
	switch e.Kind {
	case terragrunt.EventOutput, terragrunt.EventDiagnostic:
		if strings.TrimSpace(e.Text) != "" {
			s.write(ctx, seam.UnitOutput{Unit: e.Unit, Line: e.Text})
		}
	case terragrunt.EventMockOutputs, terragrunt.EventRetry, terragrunt.EventLog, terragrunt.EventText:
	}
	if e.Kind == terragrunt.EventOutput {
		s.end(ctx, e.Unit, s.tofu.read(e.Unit, e.Text))
	}
}

// end counts u finished, as OpenTofu's line says, the first time it's said.
func (s *stream) end(ctx context.Context, u unit.Path, end unitEnd) {
	if end == unitEndNone || s.finished[u] {
		return
	}
	s.finished[u] = true
	if end == unitEndUnchanged {
		s.noChanges++
	}
	s.progress(ctx)
}

func (s *stream) progress(ctx context.Context) {
	s.write(ctx, seam.Progress{
		Phase:     s.phase,
		Round:     s.round,
		Done:      len(s.finished),
		Total:     s.total,
		Running:   len(s.started) - len(s.finished),
		Queued:    max(s.total-len(s.started), 0),
		NoChanges: s.noChanges,
	})
}

// write records ev, keeping the first error: the run's output is never held
// up for the record. A write ctx's end gave up on, as the record was busy,
// is dropped, its line kept by the run's log alone, and keeps no error: a
// later write may find the record free.
func (s *stream) write(ctx context.Context, ev seam.Event) {
	if s.stopped {
		return
	}
	_, err := s.run.Write(ctx, ev)
	if err == nil || ctx.Err() != nil && errors.Is(err, ctx.Err()) {
		return
	}
	if s.err == nil {
		s.err = err
	}
	_, recorded := errors.AsType[*record.RecordedError](err)
	s.stopped = !recorded
}
