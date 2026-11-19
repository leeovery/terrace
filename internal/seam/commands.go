package seam

import (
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

// RunCommand is the command that runs v over target with flags.
func RunCommand(v config.Verb, target string, flags Flags) string {
	words := []string{"terrace", string(v), target}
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
