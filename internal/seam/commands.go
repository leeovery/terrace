package seam

import (
	"strings"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/shellword"
)

// StepCommand is the command that takes a next step of kind k after run:
// with the run's own code, or its verb, or a plan's, over its target and
// with its flags (3.2.4). target is the run's target as the command is
// written for: from the repo's root, as the record keeps it, or from the
// folder a command runs in, as the CLI words it (2.1.3).
func StepCommand(k StepKind, run RunStarted, target string) string {
	code := string(run.Code)
	switch k {
	case StepKindShow:
		return shellword.Join("terrace", "show", code)
	case StepKindLog:
		return shellword.Join("terrace", "show", code, "--log")
	case StepKindWatch:
		return shellword.Join("terrace", "watch", code)
	case StepKindPlan:
		return RunCommand(config.VerbPlan, target, run.Flags)
	case StepKindAgain:
		return RunCommand(run.Verb, target, run.Flags)
	}
	return ""
}

// Steps are the next steps of kinds after run, each with its command, its
// target written from the repo's root, as a record keeps it.
func Steps(run RunStarted, kinds ...StepKind) []Step {
	steps := make([]Step, len(kinds))
	for i, k := range kinds {
		steps[i] = Step{Kind: k, Command: StepCommand(k, run, run.Target.String())}
	}
	return steps
}

// FailedKinds are the kinds of a failed run's next steps: its log, and the
// run again once it's fixed (4.6.5), whether it failed in a unit or its
// process stopped (4.6.6).
func FailedKinds() []StepKind { return []StepKind{StepKindLog, StepKindAgain} }

// EndKinds are the kinds of the next steps after a run that ended as end,
// any end but done, whose steps turn on what the run changed (4.9.1): a
// failure, FailedKinds; a cancel, what applied and the run again; a
// reject, the run again; an expiry, the run again, or for a plan's offer
// withdrawn, the plan again. rerun is the verb the run runs again as: a
// plan whose offer was taken runs again as an apply (4.8.4).
func EndKinds(end State, rerun config.Verb) []StepKind {
	switch end {
	case StateFailed:
		return FailedKinds()
	case StateCancelled:
		return []StepKind{StepKindShow, StepKindAgain}
	case StateRejected:
		return []StepKind{StepKindAgain}
	case StateExpired:
		if rerun == config.VerbPlan {
			return []StepKind{StepKindPlan}
		}
		return []StepKind{StepKindAgain}
	case StatePlanning, StatePlanned, StateWaiting, StateSigningIn, StateApplying, StateDestroying, StateCancelling,
		StateDone:
	}
	return nil
}

// RunCommand is the command that runs v over target with flags.
func RunCommand(v config.Verb, target string, flags Flags) string {
	words := []string{"terrace", string(v), PathArg(target)}
	for _, flag := range []struct {
		set  bool
		name string
	}{
		{flags.WithDeps, "--with-deps"},
		{flags.Local, "--local"},
		{flags.Affected, "--affected"},
	} {
		if flag.set {
			words = append(words, flag.name)
		}
	}
	return shellword.Join(words...)
}

// PathArg is path as a command's argument: one that reads as a flag is
// written from "./", so it's typed as a path.
func PathArg(path string) string {
	if strings.HasPrefix(path, "-") {
		return "./" + path
	}
	return path
}

// ArgPath is the path a command's argument gives, PathArg's inverse: one
// written from "./" is the path after it.
func ArgPath(arg string) string { return strings.TrimPrefix(arg, "./") }
