package cli

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/shellword"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/unit"
)

// The CLI owns every word terrace says: the packages below it give facts
// and structured errors, and these word them, in every mode alike (3.3.1).

// steps are a close's next steps with their leads, the record holding each
// one's kind and command.
func steps(end seam.State, next []seam.Step) []stepJSON {
	out := make([]stepJSON, len(next))
	for i, s := range next {
		out[i] = stepJSON{Lead: lead(end, s.Kind), Command: s.Command}
	}
	return out
}

// lead is what a next step of kind k is for, after a run that ended as end
// (design/terminal-ui.md, "Next", "The close").
func lead(end seam.State, k seam.StepKind) string {
	switch k {
	case seam.StepKindShow:
		if end == seam.StateCancelled {
			return "what applied, and its log"
		}
		return "every unit, its changes and its log"
	case seam.StepKindLog:
		return "the whole log"
	case seam.StepKindWatch:
		return "follow the run"
	case seam.StepKindPlan:
		return "plan again to apply it"
	case seam.StepKindAgain:
		return againLead(end)
	}
	return ""
}

func againLead(end seam.State) string {
	switch end {
	case seam.StateFailed:
		return "once it's fixed, plan what's left and ask again"
	case seam.StateCancelled:
		return "plan what's left and ask again"
	case seam.StateRejected:
		return "once it's changed, plan and ask again"
	case seam.StateExpired:
		return "plan again and ask again"
	case seam.StatePlanning, seam.StatePlanned, seam.StateWaiting, seam.StateSigningIn, seam.StateApplying,
		seam.StateDestroying, seam.StateCancelling, seam.StateDone:
	}
	return "run it again"
}

// doing is what a run in state is doing, as a refusal names it.
func doing(state seam.State) string {
	switch state {
	case seam.StatePlanned:
		return "holding its plan's offer"
	case seam.StateWaiting:
		return "waiting for approval"
	case seam.StateSigningIn:
		return "waiting for the delete sign-in"
	case "":
		return "unreadable"
	case seam.StatePlanning, seam.StateApplying, seam.StateDestroying, seam.StateCancelling, seam.StateDone,
		seam.StateFailed, seam.StateCancelled, seam.StateRejected, seam.StateExpired:
	}
	return string(state)
}

// line is a run on one plain line: its code and state, and the command that
// watches it. Until the terminal views and plain output come, it's what a
// command without --json prints of a run (13.2.4).
func line(st record.RunState) string {
	state := string(st.State)
	if state == "" {
		state = "unreadable"
	}
	return fmt.Sprintf("%s %s · %s", st.Code, state, shellword.Join("terrace", "watch", string(st.Code)))
}

// message words err for the person and the agent alike, its times in
// zone. HCL's own diagnostics reach them verbatim, as does an error no case
// words.
func message(err error, zone *time.Location) string {
	if e, ok := errors.AsType[*record.OverlapError](err); ok {
		return fmt.Sprintf("run %s holds units this run needs: it's %s", e.Run.Code, doing(e.Run.State))
	}
	if e, ok := errors.AsType[*record.NotWaitingError](err); ok {
		return notWaiting(e, zone)
	}
	if e, ok := errors.AsType[*runs.AmbiguousError](err); ok {
		return fmt.Sprintf("%s is in %d of run %s's units: name the unit before it", e.Address, len(e.Units), e.Code)
	}
	if e, ok := errors.AsType[*runs.NoSuchError](err); ok {
		if e.Unit.IsZero() {
			return fmt.Sprintf("%q is neither a unit of run %s nor a resource its plans change", e.Address, e.Code)
		}
		return fmt.Sprintf("run %s's plan of %s changes no resource %s", e.Code, e.Unit, e.Address)
	}
	if e, ok := errors.AsType[*config.NeverError](err); ok {
		return never(e)
	}
	if e, ok := errors.AsType[*config.NoAccountError](err); ok {
		return fmt.Sprintf("%s checks each unit's account, and %s no guard file above %s: %s",
			e.Verb, count(len(e.Units), "unit has", "units have"), pronoun(len(e.Units)), paths(e.Units))
	}
	if e, ok := errors.AsType[*config.ProfilesError](err); ok {
		return profiles(e)
	}
	if e, ok := errors.AsType[*repo.NoRepoError](err); ok {
		return fmt.Sprintf("%s is in no repo: there's no %s or git work tree at or above it", e.Dir, repo.ConfigFile)
	}
	if e, ok := errors.AsType[*cloud.SignedOutError](err); ok {
		return signedOut(e)
	}
	return err.Error()
}

func notWaiting(e *record.NotWaitingError, zone *time.Location) string {
	st := e.Run
	if !st.State.Ended() {
		return fmt.Sprintf("run %s isn't waiting: it's %s", st.Code, doing(st.State))
	}
	return fmt.Sprintf("run %s has already ended: %s at %s", st.Code, st.State, st.EndedAt.In(zone).Format("15:04"))
}

func never(e *config.NeverError) string {
	parts := make([]string, len(e.Tiers))
	for i, t := range e.Tiers {
		parts[i] = fmt.Sprintf("tier %s never allows it, for %s", t.Tier, paths(t.Units))
	}
	return fmt.Sprintf("%s refused: %s", e.Verb, strings.Join(parts, "; "))
}

func profiles(e *config.ProfilesError) string {
	var parts []string
	for _, c := range e.Conflicts {
		needs := make([]string, len(c.Needs))
		for i, n := range c.Needs {
			needs[i] = fmt.Sprintf("%s needs %s", accountName(n.Account), n.Profile)
		}
		parts = append(parts, fmt.Sprintf("its units need different %s profiles: %s", c.Phase, strings.Join(needs, ", ")))
	}
	for _, a := range e.Accountless {
		parts = append(parts, fmt.Sprintf("%s has no account to make its %s profile %s from", a.Unit, a.Phase, a.Profile))
	}
	return "this run can't start: " + strings.Join(parts, "; ")
}

func signedOut(e *cloud.SignedOutError) string {
	if e.Login == "" {
		return fmt.Sprintf("%s can't be used: %v", e.Credentials, e.Err)
	}
	return fmt.Sprintf("%s isn't signed in: %v", e.Credentials, e.Err)
}

// next are the steps that get past err.
func next(err error) []stepJSON {
	if e, ok := errors.AsType[*record.OverlapError](err); ok {
		code := string(e.Run.Code)
		return []stepJSON{
			{Lead: "follow it", Command: shellword.Join("terrace", "watch", code)},
			{Lead: "cancel it, once its running units finish", Command: shellword.Join("terrace", "cancel", code)},
		}
	}
	if e, ok := errors.AsType[*cloud.SignedOutError](err); ok && e.Login != "" {
		return []stepJSON{{Lead: "sign in, then run it again", Command: e.Login}}
	}
	if e, ok := errors.AsType[*config.ProfilesError](err); ok {
		if s, ok := errors.AsType[*startError](err); ok {
			return apart(e, s.in)
		}
	}
	if e, ok := errors.AsType[*runs.AmbiguousError](err); ok {
		out := make([]stepJSON, len(e.Units))
		for i, u := range e.Units {
			out[i] = stepJSON{
				Lead:    "the one in " + u.Name,
				Command: shellword.Join("terrace", "show", string(e.Code), u.Path.String(), e.Address),
			}
		}
		return out
	}
	if s, ok := errors.AsType[*stepsError](err); ok {
		return s.next
	}
	return []stepJSON{}
}

// apart are the runs that start each account's units of a run refused for
// profiles that differ on their own.
func apart(e *config.ProfilesError, in start.Input) []stepJSON {
	var out []stepJSON
	seen := map[unit.Path]bool{}
	for _, c := range e.Conflicts {
		for _, n := range c.Needs {
			target := unit.Shared(n.Units)
			if seen[target] {
				continue
			}
			seen[target] = true
			out = append(out, stepJSON{
				Lead:    fmt.Sprintf("%s's units on their own", accountName(n.Account)),
				Command: verbCommand(in.Verb, target, in.Flags),
			})
		}
	}
	return out
}

// verbCommand is the command that runs v over target with flags.
func verbCommand(v config.Verb, target unit.Path, flags seam.Flags) string {
	words := []string{"terrace", string(v), target.String()}
	for _, f := range []struct {
		set  bool
		name string
	}{{flags.WithDeps, "--with-deps"}, {flags.Local, "--local"}, {flags.Affected, "--affected"}} {
		if f.set {
			words = append(words, f.name)
		}
	}
	return shellword.Join(words...)
}

func accountName(a account.Name) string {
	if a == "" {
		return "the units with no account"
	}
	return string(a)
}

// paths names units, the first few in full.
func paths(ps []unit.Path) string {
	const named = 3
	names := make([]string, 0, min(len(ps), named))
	for _, p := range ps[:min(len(ps), named)] {
		names = append(names, p.String())
	}
	if more := len(ps) - named; more > 0 {
		names = append(names, fmt.Sprintf("and %d more", more))
	}
	return strings.Join(names, ", ")
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func pronoun(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}
