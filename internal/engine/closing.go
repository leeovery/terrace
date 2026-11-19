package engine

import (
	"slices"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/shellword"
	"github.com/leeovery/terrace/internal/unit"
)

// finished is the run's close, ending as end (4.9): each unit's result,
// those it never reached and why, what applied, what's unchanged, what
// Terragrunt left out, where it failed as its process stopped before the
// run came to its end, what the run was doing then (4.6.6), and the next
// steps. A run that applied has every unit in its close; a plan that
// applied nothing has no results (3.4.10), its summary saying what each
// unit planned.
func (l *life) finished(end seam.State) seam.RunFinished {
	var results []seam.Result
	if l.isApply() {
		results = slices.Clone(l.results)
		if end != seam.StateDone {
			results = append(results, l.unreached(end)...)
		}
	}
	var unchanged []unit.Path
	for _, u := range l.spec.Units {
		if l.unchanged[u.Path] {
			unchanged = append(unchanged, u.Path)
		}
	}
	f := seam.RunFinished{
		End:       end,
		Round:     l.round,
		Rounds:    max(l.rounds, l.round),
		Duration:  min(max(l.e.now().Sub(l.st.StartedAt), 0), seam.MaxDuration),
		Results:   results,
		Totals:    l.totals,
		Unchanged: unchanged,
		Excluded:  slices.Clone(l.excluded),
		Next:      l.next(end),
	}
	if end == seam.StateFailed {
		f.StoppedWhile = l.stoppedWhile
	}
	return f
}

// unreached are the results of the run's units it never reached, as it
// ends as end (4.6.4, 4.8.4): each unit with no result that isn't unchanged
// or left out. One that waits for the next round reads that round, which
// never planned it; any other reads the round the run is in, whose apply
// never began or never ran it. Each counts the changes of its plan in the
// round it reads, where one was read: an earlier round's may be against
// mocks, or refused as stale. One the account guard held back carries its
// mismatch.
func (l *life) unreached(end seam.State) []seam.Result {
	settled := map[unit.Path]bool{}
	for _, r := range l.results {
		settled[r.Unit] = true
	}
	for _, ex := range l.excluded {
		settled[ex.Unit] = true
	}
	var out []seam.Result
	for _, u := range l.spec.Units {
		if settled[u.Path] || l.unchanged[u.Path] {
			continue
		}
		r := seam.Result{Unit: u.Path, Outcome: seam.OutcomeNotReached, Round: l.round, Unreached: end, Mismatch: l.refused[u.Path]}
		if slices.ContainsFunc(l.pending, func(w seam.UnitWait) bool { return w.Unit == u.Path }) {
			r.Round++
		} else {
			r.Planned = l.plannedChanges[u.Path]
		}
		out = append(out, r)
	}
	return out
}

// next are the run's next steps as it ends as end (4.4.4, 4.6.5, 4.8.4,
// 4.9.1), each with its command: a run done, its summary and changes, but
// a plan with no changes, which has none (4.3.9); a failure, its log and
// the run again; a cancel, what applied and the run again; a reject, the
// run again; an expiry, the run again, or for a plan's offer withdrawn,
// the plan again. A plan whose offer was taken runs again as an apply of
// what's left (4.8.4), its later rounds' questions expired alike.
func (l *life) next(end seam.State) []seam.Step {
	var kinds []seam.StepKind
	switch end {
	case seam.StateDone:
		if l.st.Verb != config.VerbPlan || l.changed {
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
		if !l.isApply() {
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
		if l.taken {
			return l.verbCommand(config.VerbApply)
		}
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
