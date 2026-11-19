package cli

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/shellword"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// The CLI owns every word terrace says: the packages below it give facts
// and structured errors, and these word them, in every mode alike (3.3.1).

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
	if st.Unreadable != nil {
		state = "unreadable"
	}
	return fmt.Sprintf("%s %s · %s", st.Code, state, seam.StepCommand(seam.StepKindWatch, st.RunStarted, ""))
}

// message words err for the person and the agent alike, its times in
// zone. HCL's own diagnostics reach them verbatim, as does an error no case
// words.
func message(err error, zone *time.Location) string {
	if e, ok := errors.AsType[*record.OverlapError](err); ok {
		return overlap(e)
	}
	if e, ok := errors.AsType[*record.NotWaitingError](err); ok {
		return notWaiting(e, zone)
	}
	if e, ok := errors.AsType[*record.UnreadableError](err); ok {
		return fmt.Sprintf("run %s's record in %s can't be read: %s", e.Code, e.Dir, unreadableCause(e))
	}
	if e, ok := errors.AsType[*launch.RunError](err); ok {
		if e.Started {
			return fmt.Sprintf("run %s started, and goes on, but: %v", e.Run.Code, e.Err)
		}
		return fmt.Sprintf("run %s was recorded, but its process didn't start: %v", e.Run.Code, e.Err)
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
	if e, ok := errors.AsType[*terragrunt.NoUnitsError](err); ok {
		return noUnits(e)
	}
	if e, ok := errors.AsType[*cloud.AccountMismatchError](err); ok {
		return accountMismatch(e)
	}
	if e, ok := errors.AsType[*terragrunt.VersionError](err); ok {
		return toolVersion(e)
	}
	if e, ok := errors.AsType[*terragrunt.Error](err); ok && errors.Is(e, terragrunt.ErrLogReadShort) {
		return fmt.Sprintf("the run's log couldn't be read whole as Terragrunt wrote it, running %s in %s, so what it says of its units may be short: %v",
			strings.Join(e.Args, " "), e.Dir, e.Err)
	}
	if e, ok := errors.AsType[*terragrunt.FolderError](err); ok {
		return fmt.Sprintf("the run's folder in terrace's state folder, or a file in it, failed: %v", e.Err)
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

// overlap words a run in the way (4.2.2): what it's doing, or for one
// whose record can't be read, its folder and the likely cause (10.3.5).
func overlap(e *record.OverlapError) string {
	if u, ok := errors.AsType[*record.UnreadableError](e.Run.Unreadable); ok {
		return fmt.Sprintf("run %s may hold units this run needs, and its record in %s can't be read: %s",
			e.Run.Code, u.Dir, unreadableCause(u))
	}
	return fmt.Sprintf("run %s holds units this run needs: it's %s", e.Run.Code, doing(e.Run.State))
}

// unreadableCause is why a record can't be read, as far as its facts say.
func unreadableCause(e *record.UnreadableError) string {
	if e.Denied() {
		return "it may belong to another user, such as a run started with sudo"
	}
	if kind, _ := errkind.Of(e); kind == errkind.KindVersion {
		return "a later terrace most likely wrote it"
	}
	return e.Err.Error()
}

func notWaiting(e *record.NotWaitingError, zone *time.Location) string {
	st := e.Run
	if !st.State.Ended() {
		return fmt.Sprintf("run %s isn't waiting: it's %s", st.Code, doing(st.State))
	}
	return fmt.Sprintf("run %s has already ended: %s at %s", st.Code, st.State, st.EndedAt.In(zone).Format(clockLayout))
}

func never(e *config.NeverError) string {
	parts := make([]string, len(e.Tiers))
	for i, t := range e.Tiers {
		parts[i] = fmt.Sprintf("tier %s never allows it, for %s", t.Tier, paths(t.Units))
	}
	return fmt.Sprintf("%s refused: %s", e.Verb, strings.Join(parts, "; "))
}

func noUnits(e *terragrunt.NoUnitsError) string {
	switch {
	case len(e.Removed) > 0:
		return fmt.Sprintf("the units under %s that changed between main and this branch were all removed, and nothing runs them: %s",
			e.Target, paths(e.Removed))
	case e.Affected:
		return fmt.Sprintf("no unit under %s changed between main and this branch", e.Target)
	}
	return fmt.Sprintf("there's no unit under %s", e.Target)
}

func accountMismatch(e *cloud.AccountMismatchError) string {
	if e.Unit.IsZero() {
		return fmt.Sprintf("%s reaches account %s, not %s", e.Credentials, e.Found, e.Expected)
	}
	return fmt.Sprintf("%s expects account %s, but %s reaches account %s", e.Unit, e.Expected, e.Credentials, e.Found)
}

func toolVersion(e *terragrunt.VersionError) string {
	tool := string(e.Tool)
	if tool == "" {
		tool = "OpenTofu or Terraform"
	}
	needs := fmt.Sprintf("terrace needs %s %s or later", tool, e.Minimum)
	if !e.Unit.IsZero() {
		needs += " for " + e.Unit.String()
	}
	if e.Found == "" {
		return needs + ", and found none"
	}
	return fmt.Sprintf("%s, and found %s", needs, e.Found)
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
	for _, i := range e.Invalid {
		parts = append(parts, fmt.Sprintf("%s's %s profile %q, made from its account's name, can't name an AWS profile", i.Unit, i.Phase, i.Profile))
	}
	return "this run can't start: " + strings.Join(parts, "; ")
}

func signedOut(e *cloud.SignedOutError) string {
	if e.Login == "" {
		return fmt.Sprintf("%s can't be used: %v", e.Credentials, e.Err)
	}
	return fmt.Sprintf("%s isn't signed in: %v", e.Credentials, e.Err)
}

// next are the steps that get past err, their targets written from the
// folder of repo the command runs in.
func next(err error, r runs.Repo) []stepJSON {
	if e, ok := errors.AsType[*record.OverlapError](err); ok {
		if e.Run.Unreadable != nil {
			return []stepJSON{}
		}
		return []stepJSON{
			{Lead: "follow it", Command: seam.StepCommand(seam.StepKindWatch, e.Run.RunStarted, "")},
			{Lead: "cancel it, once its running units finish", Command: shellword.Join("terrace", "cancel", string(e.Run.Code))},
		}
	}
	if e, ok := errors.AsType[*launch.RunError](err); ok {
		if e.Started {
			return []stepJSON{{Lead: "follow the run", Command: seam.StepCommand(seam.StepKindWatch, e.Run.RunStarted, "")}}
		}
		return []stepJSON{{Lead: "the run, and what its process said", Command: seam.StepCommand(seam.StepKindShow, e.Run.RunStarted, "")}}
	}
	if e, ok := errors.AsType[*cloud.SignedOutError](err); ok && e.Login != "" {
		return []stepJSON{{Lead: "sign in, then run it again", Command: e.Login}}
	}
	if e, ok := errors.AsType[*config.ProfilesError](err); ok {
		if s, ok := errors.AsType[*startError](err); ok {
			return apart(e, s, r)
		}
	}
	if e, ok := errors.AsType[*runs.AmbiguousError](err); ok {
		out := make([]stepJSON, len(e.Units))
		for i, u := range e.Units {
			out[i] = stepJSON{
				Lead:    "the one in " + u.Name,
				Command: shellword.Join("terrace", "show", string(e.Code), u.Arg, e.Address),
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
func apart(e *config.ProfilesError, s *startError, r runs.Repo) []stepJSON {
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
				Command: seam.RunCommand(s.in.Verb, r.Target(target), s.in.Flags),
			})
		}
	}
	return out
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
