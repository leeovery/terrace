package engine

import (
	"slices"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/shellword"
	"github.com/leeovery/terrace/internal/unit"
)

// finished is the run's close, ending as end (4.9): each unit's result,
// the units that waited for a round the run never reached, why, what
// applied, what's unchanged, and the next steps. What the run was doing
// when its process stopped is the record's to say (4.6.6).
func (l *life) finished(end seam.State) seam.RunFinished {
	results := slices.Clone(l.results)
	if end != seam.StateDone {
		for _, w := range l.pending {
			results = append(results, seam.Result{Unit: w.Unit, Outcome: seam.OutcomeNotReached, Round: l.round + 1, Unreached: end})
		}
	}
	var unchanged []unit.Path
	for _, u := range l.spec.Units {
		if l.unchanged[u.Path] {
			unchanged = append(unchanged, u.Path)
		}
	}
	return seam.RunFinished{
		End:       end,
		Round:     l.round,
		Rounds:    max(l.rounds, l.round),
		Duration:  min(max(l.e.now().Sub(l.st.StartedAt), 0), seam.MaxDuration),
		Results:   results,
		Totals:    l.totals,
		Unchanged: unchanged,
		Next:      l.next(end),
	}
}

// next are the run's next steps as it ends as end (4.4.4, 4.6.5, 4.8.4,
// 4.9.1), each with its command: a run done, its summary and changes, but
// a plan that applied nothing, which has none (4.3.9); a failure, its log
// and the run again; a cancel, what applied and the run again; a reject,
// the run again; an expiry, the run again, or for a plan's offer
// withdrawn, the plan again.
func (l *life) next(end seam.State) []seam.Step {
	var kinds []seam.StepKind
	switch end {
	case seam.StateDone:
		if l.st.Verb != config.VerbPlan || l.begun {
			kinds = []seam.StepKind{seam.StepKindShow}
		}
	case seam.StateFailed:
		kinds = []seam.StepKind{seam.StepKindLog, seam.StepKindAgain}
	case seam.StateCancelled:
		kinds = []seam.StepKind{seam.StepKindShow, seam.StepKindAgain}
	case seam.StateRejected:
		kinds = []seam.StepKind{seam.StepKindAgain}
	case seam.StateExpired:
		kinds = []seam.StepKind{seam.StepKindAgain}
		if l.st.Verb == config.VerbPlan {
			kinds = []seam.StepKind{seam.StepKindPlan}
		}
	case seam.StatePlanning, seam.StatePlanned, seam.StateWaiting, seam.StateSigningIn, seam.StateApplying,
		seam.StateDestroying, seam.StateCancelling:
	}
	steps := make([]seam.Step, len(kinds))
	for i, k := range kinds {
		steps[i] = seam.Step{Kind: k, Command: l.command(k)}
	}
	return steps
}

// command is the command that takes a step of kind k, with the run's own
// code, or its own target and flags.
func (l *life) command(k seam.StepKind) string {
	code := string(l.st.Code)
	switch k {
	case seam.StepKindShow:
		return shellword.Join("terrace", "show", code)
	case seam.StepKindLog:
		return shellword.Join("terrace", "show", code, "--log")
	case seam.StepKindWatch:
		return shellword.Join("terrace", "watch", code)
	case seam.StepKindPlan:
		return l.verbCommand(config.VerbPlan)
	case seam.StepKindAgain:
		return l.verbCommand(l.st.Verb)
	}
	return ""
}

// verbCommand is the command that runs v over the run's target, with its
// flags (3.2.4).
func (l *life) verbCommand(v config.Verb) string {
	words := []string{"terrace", string(v), l.st.Target.String()}
	for _, flag := range []struct {
		set  bool
		name string
	}{
		{l.st.Flags.WithDeps, "--with-deps"},
		{l.st.Flags.Local, "--local"},
		{l.st.Flags.Affected, "--affected"},
	} {
		if flag.set {
			words = append(words, flag.name)
		}
	}
	return shellword.Join(words...)
}
