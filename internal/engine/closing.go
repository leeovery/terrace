package engine

import (
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
)

// finished is the run's close, ending as end (4.9): what its tally says of
// its units, each unit's result and those it never reached and why, what
// applied, what's unchanged and what Terragrunt left out; where it failed
// as its process stopped before the run came to its end, what the run was
// doing then (4.6.6); and the next steps. A run that applied has every
// unit in its close; a plan that applied nothing has no results (3.4.10),
// its summary saying what each unit planned.
func (l *life) finished(end seam.State) seam.RunFinished {
	s := l.tally.Settle(unitPaths(l.spec.Units), l.round, end)
	f := seam.RunFinished{
		End:       end,
		Round:     l.round,
		Rounds:    max(l.rounds, l.round),
		Duration:  min(max(l.e.now().Sub(l.st.StartedAt), 0), seam.MaxDuration),
		Totals:    s.Totals,
		Unchanged: s.Unchanged,
		Excluded:  s.Excluded,
		Next:      l.next(end),
	}
	if l.isApply() {
		f.Results = s.Results
	}
	if end == seam.StateFailed {
		f.StoppedWhile = l.stoppedWhile
	}
	return f
}

// next are the run's next steps as it ends as end (4.9.1), each with its
// command, of the run as the record last read runs it again (4.8.4): a run
// done, its summary and changes, but a plan with no changes, which has none
// (4.3.9); any other end, seam.EndKinds's.
func (l *life) next(end seam.State) []seam.Step {
	rerun := l.st.Rerun()
	kinds := seam.EndKinds(end, rerun.Verb)
	if end == seam.StateDone && (l.st.Verb != config.VerbPlan || l.changed) {
		kinds = []seam.StepKind{seam.StepKindShow}
	}
	return seam.Steps(rerun, kinds...)
}
