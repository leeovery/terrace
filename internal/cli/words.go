package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/claudecode"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errjoin"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/regularfile"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/shellword"
	"github.com/leeovery/terrace/internal/start"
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
// zone. It follows err's wrappers while each wraps one error, and the
// first the wordings know is worded from its facts. Else err is given
// whole, as it says itself, its producers' words carrying every fact:
// where the walk meets an error that wraps none, or several, or wraps any
// in words of its own, as Terragrunt's and git's do.
func message(err error, zone *time.Location) string {
	for e := err; e != nil; e = wrapped(e) {
		if words, ok := worded(e, zone); ok {
			return words
		}
	}
	return err.Error()
}

// wrapped is the one error err wraps, and nil where it wraps none, or
// several: a join of one error wraps that one, where any other error that
// wraps several, though one, says more than it.
func wrapped(err error) error {
	joined, ok := errjoin.Split(err)
	if !ok {
		return errors.Unwrap(err)
	}
	if len(joined) != 1 {
		return nil
	}
	return joined[0]
}

// several is an error that wraps several, as errors joined do.
type several interface {
	error
	Unwrap() []error
}

// worded is err worded from its facts, its times in zone, and false where
// the wordings don't know it.
func worded(err error, zone *time.Location) (string, bool) {
	if e, ok := itself[*record.NotWaitingError](err); ok {
		return notWaiting(e, zone), true
	}
	if e, ok := itself[*planAgainError](err); ok {
		return planAgainRefused(e, zone), true
	}
	for _, word := range wordings {
		if words, ok := word(err); ok {
			return words, true
		}
	}
	return "", false
}

// itself is err as an E where it's one itself, never where it wraps one:
// message follows the wrappers, and words each error as it is.
func itself[E error](err error) (E, bool) {
	e, ok := err.(E) //nolint:errorlint // message unwraps err itself; this looks at one error alone
	return e, ok
}

// wording words the errors of one type, and gives false for any other.
type wording func(err error) (string, bool)

// as words the errors of type E with word.
func as[E error](word func(E) string) wording {
	return func(err error) (string, bool) {
		e, ok := itself[E](err)
		if !ok {
			return "", false
		}
		return word(e), true
	}
}

// wordings are the errors the CLI words from their facts, the first to take
// an error wording it.
var wordings = []wording{
	emptyTarget,
	as(overlap),
	as(unreadable),
	as(runFailed),
	as(ambiguous),
	as(noSuch),
	as(never),
	as(noUnits),
	as(accountMismatch),
	as(toolVersion),
	logReadShort,
	as(folderFailed),
	as(noAccount),
	crossingProfiles,
	listProfiles,
	as(profiles),
	as(noRepo),
	as(signedOut),
	as(badTarget),
	as(boundary),
	as(nestedConfig),
	as(configFile),
	as(unfilterable),
	as(planArgs),
	as(narrowedDestroy),
	as(changedUnits),
	as(outside),
	as(namedAlike),
	as(unpinned),
	as(notSetUp),
	as(undone),
	as(settingsUnread),
	as(changedMeanwhile),
}

// emptyTarget words a target given empty, which names no folder.
func emptyTarget(err error) (string, bool) {
	if !errors.Is(err, start.ErrNoTarget) {
		return "", false
	}
	return `an empty target names no folder: give one, "." for the folder you're in`, true
}

func unreadable(e *record.UnreadableError) string {
	return fmt.Sprintf("run %s's record in %s can't be read: %s", e.Code, e.Dir, unreadableCause(e))
}

func runFailed(e *launch.RunError) string {
	if e.Started {
		return fmt.Sprintf("run %s started, and goes on, but: %v", e.Run.Code, e.Err)
	}
	return fmt.Sprintf("run %s was recorded, but its process didn't start: %v", e.Run.Code, e.Err)
}

func ambiguous(e *runs.AmbiguousError) string {
	return fmt.Sprintf("%s is in %d of run %s's units: name the unit before it", e.Address, len(e.Units), e.Code)
}

func noSuch(e *runs.NoSuchError) string {
	if e.Unit.IsZero() {
		return fmt.Sprintf("%q is neither a unit of run %s nor a resource its plans change", e.Address, e.Code)
	}
	return fmt.Sprintf("run %s's plan of %s changes no resource %s", e.Code, e.Unit, e.Address)
}

func logReadShort(err error) (string, bool) {
	e, ok := itself[*terragrunt.Error](err)
	if !ok || !errors.Is(e, terragrunt.ErrLogReadShort) {
		return "", false
	}
	return fmt.Sprintf("the run's log couldn't be read whole as Terragrunt wrote it, running %s in %s, so what it says of its units may be short: %s",
		strings.Join(e.Args, " "), e.Dir, e.Says()), true
}

func folderFailed(e *terragrunt.FolderError) string {
	return fmt.Sprintf("the run's folder in terrace's state folder, or a file in it, failed: %v", e.Err)
}

func noAccount(e *config.NoAccountError) string {
	return fmt.Sprintf("%s checks each unit's account, and %s no guard file above %s: %s",
		e.Verb, count(len(e.Units), "unit has", "units have"), pronoun(len(e.Units)), paths(e.Units))
}

func noRepo(e *repo.NoRepoError) string {
	return fmt.Sprintf("%s is in no repo: there's no %s or git work tree at or above it", e.Dir, repo.ConfigFile)
}

// badTarget words a target that can't be run, as given.
func badTarget(e *repo.TargetError) string {
	switch {
	case errors.Is(e.Err, repo.ErrOutsideRoot):
		return fmt.Sprintf("%s is outside the repo at %s", e.Target, e.Root)
	case errors.Is(e.Err, repo.ErrNotFolder):
		return fmt.Sprintf("%s isn't a folder", e.Target)
	case errors.Is(e.Err, repo.ErrNotFound):
		return fmt.Sprintf("%s isn't there", e.Target)
	}
	return fmt.Sprintf("%s can't be read: %s", e.Target, osCause(e.Err))
}

// boundary words a target across one of its repo's boundaries (2.1.7).
func boundary(e *repo.BoundaryError) string {
	away := fmt.Sprintf("%s isn't in the repo at %s", e.Target, e.Root)
	switch {
	case errors.Is(e.Err, repo.ErrOtherConfig):
		return fmt.Sprintf("%s: it's under another %s, %s", away, repo.ConfigFile, e.Other)
	case errors.Is(e.Err, repo.ErrOtherWorkTree) && e.Other != "":
		return fmt.Sprintf("%s: it's in another git work tree, at %s", away, e.Other)
	case errors.Is(e.Err, repo.ErrOtherWorkTree):
		return away + ": it's in no git work tree"
	}
	return fmt.Sprintf("%s: it's %v", away, e.Err)
}

func nestedConfig(e *repo.NestedConfigError) string {
	return fmt.Sprintf("%s sits below %s in one git work tree, so which of the two sets this repo's rules isn't clear", e.Inner, e.Outer)
}

// configFile words a terrace.hcl that's there but can't be read.
func configFile(e *repo.ConfigFileError) string {
	switch {
	case errors.Is(e.Err, regularfile.ErrNotRegular):
		return fmt.Sprintf("%s isn't a regular file", e.Path)
	case errors.Is(e.Err, fs.ErrNotExist):
		return fmt.Sprintf("%s is a link that leads nowhere", e.Path)
	}
	return fmt.Sprintf("%s can't be read: %s", e.Path, osCause(e.Err))
}

// unfilterable words a folder Terragrunt's filters can't name, and what to
// change.
func unfilterable(e *terragrunt.UnfilterableError) string {
	rename := fmt.Sprintf("rename it with none of %s, no run of three dots, and no space or other blank at either end of a name",
		strings.Join(strings.Split(terragrunt.FilterSyntax, ""), " "))
	if e.Root {
		return fmt.Sprintf("Terragrunt finds units from the top of the git work tree, and its filters can't name the repo's root from there, %q: %s", e.Name, rename)
	}
	return fmt.Sprintf("Terragrunt's filters can't name %q: %s", e.Name, rename)
}

// osCause is why the OS refused what err says, without the path a
// *fs.PathError repeats, or repo's ErrUnreadable, which the words that
// give it say already, and which repo wraps beside the OS's error.
func osCause(err error) string {
	if e, ok := errors.AsType[*fs.PathError](err); ok {
		return e.Err.Error()
	}
	multi, ok := itself[several](err)
	if !ok {
		return err.Error()
	}
	var causes []string
	for _, b := range multi.Unwrap() {
		if b != nil && !errors.Is(b, repo.ErrUnreadable) {
			causes = append(causes, osCause(b))
		}
	}
	if len(causes) == 0 {
		return err.Error()
	}
	return strings.Join(causes, ": ")
}

// planArgs words plan arguments refused for changing what terrace reads of
// a plan (4.3.13).
func planArgs(e *terragrunt.PlanArgsError) string {
	return fmt.Sprintf("the tiers' plan_args give the plan %s, which changes what terrace reads of it", strings.Join(e.Args, " "))
}

// narrowedDestroy words a destroy whose plan arguments narrow it (4.3.13).
func narrowedDestroy(e *terragrunt.NarrowedDestroyError) string {
	return fmt.Sprintf("the tiers' plan_args narrow the destroy's plan with %s, and Terragrunt's destroy, which runs with no plan, wouldn't narrow the same way",
		strings.Join(e.Args, " "))
}

// changedUnits words units Terragrunt finds other than those the run's
// tiers were settled on, once it looks under the run's own environment.
func changedUnits(e *terragrunt.ChangedUnitsError) string {
	var parts []string
	if len(e.Added) > 0 {
		parts = append(parts, "it finds "+paths(e.Added)+" as well")
	}
	if len(e.Gone) > 0 {
		parts = append(parts, "it no longer finds "+paths(e.Gone))
	}
	return "under the run's own environment, Terragrunt finds other units than its tiers were settled on: " + strings.Join(parts, ", and ")
}

func outside(e *terragrunt.OutsideError) string {
	return fmt.Sprintf("Terragrunt lists a unit outside the repo's root: %s", e.Unit)
}

func namedAlike(e *terragrunt.NamedAlikeError) string {
	return fmt.Sprintf("the root's own unit and %s have one name in Terragrunt's report, so none of its rows can say which of the two it's about", e.Unit)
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

// notWaiting words an answer refused (5.4.6, 4.4.8, 5.4.7): how the
// question it was given against was answered, where it was, and what the
// run has done since; where the run asks another question now, that the
// one asked about is gone; and else what the run is doing, or how and when
// it ended. It's the one wording of a run with nothing to approve, which
// the hook gives too (5.6.7).
func notWaiting(e *record.NotWaitingError, zone *time.Location) string {
	st := e.Run
	switch {
	case e.Answered != nil:
		said := fmt.Sprintf("run %s's question was already %s at %s", st.Code, e.Answered.Answered.Answer, e.Answered.At.In(zone).Format(clockLayout))
		if endedBy(st, e.Answered.Answered.Answer) {
			return said
		}
		return said + ", and " + standing(st, zone)
	case !e.Asked.IsZero() && st.AwaitsApproval():
		return fmt.Sprintf("the question of run %s that the user was shown is gone, and nothing is approved: %s", st.Code, standing(st, zone))
	case st.State.Ended():
		return fmt.Sprintf("run %s has already ended: %s at %s", st.Code, st.State, st.EndedAt.In(zone).Format(clockLayout))
	case st.Held != nil:
		return fmt.Sprintf("run %s isn't waiting for approval: %s", st.Code, standing(st, zone))
	}
	return fmt.Sprintf("run %s isn't waiting: %s", st.Code, standing(st, zone))
}

// endedBy reports whether the run in st ended as answer a ends it: a no
// as rejected, an expiry as expired.
func endedBy(st record.RunState, a seam.Answer) bool {
	return a == seam.AnswerRejected && st.State == seam.StateRejected || a == seam.AnswerExpired && st.State == seam.StateExpired
}

// standing is what the run in st is doing, or how and when it ended.
func standing(st record.RunState, zone *time.Location) string {
	switch {
	case st.State.Ended():
		return fmt.Sprintf("it has ended: %s at %s", st.State, st.EndedAt.In(zone).Format(clockLayout))
	case st.Held != nil:
		return fmt.Sprintf("its click has landed, and it waits for profile %s to sign in", st.Held.Profile)
	case st.AwaitsApproval():
		return fmt.Sprintf("it asks round %d's question now", st.Question.Round)
	}
	return "it's " + doing(st.State)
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
		return fmt.Sprintf("the units under %s that changed between the default branch and this branch were all removed, and nothing runs them: %s",
			e.Target, paths(e.Removed))
	case e.Affected:
		return fmt.Sprintf("no unit under %s changed between the default branch and this branch", e.Target)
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
	return "this run can't start: " + strings.Join(profileParts(e), "; ")
}

// crossingProfiles words profiles that differ in a run under --with-deps,
// whose units, with their dependencies, cross accounts, as its command
// line says: a run's start refused, err, is worded from its refusal
// otherwise.
func crossingProfiles(err error) (string, bool) {
	s, ok := itself[*startError](err)
	if !ok || !s.in.Flags.WithDeps {
		return "", false
	}
	e, ok := errors.AsType[*config.ProfilesError](s.err)
	if !ok || len(e.Conflicts) == 0 {
		return "", false
	}
	return "this run can't start: its units, with their dependencies, cross accounts, and " + strings.Join(profileParts(e), "; "), true
}

// profileParts are what refuses a run's profiles, each worded.
func profileParts(e *config.ProfilesError) []string {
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
	return parts
}

func signedOut(e *cloud.SignedOutError) string {
	switch {
	case errors.Is(e.Err, cloud.ErrNoneInEnvironment):
		return "the environment holds no credentials, and the account guard needs some to check each account: " +
			"name a profile for the tier in " + repo.ConfigFile + ", or sign in"
	case e.Login == "":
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
			{Lead: cancelLead(e.Run.State), Command: shellword.Join("terrace", "cancel", string(e.Run.Code))},
		}
	}
	if e, ok := errors.AsType[*launch.RunError](err); ok {
		if e.Started {
			return []stepJSON{{Lead: "follow the run", Command: seam.StepCommand(seam.StepKindWatch, e.Run.RunStarted, "")}}
		}
		return []stepJSON{{Lead: "the run, and what its process said", Command: seam.StepCommand(seam.StepKindShow, e.Run.RunStarted, "")}}
	}
	if e, ok := errors.AsType[*cloud.SignedOutError](err); ok {
		return signIn(e, err)
	}
	if e, ok := errors.AsType[*config.ProfilesError](err); ok {
		if s, ok := errors.AsType[*startError](err); ok {
			return apart(e, s, r)
		}
		if l, ok := errors.AsType[*lists.RefusedError](err); ok {
			return readApart(e, l, r)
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
	if _, ok := errors.AsType[*claudecode.NotSetUpError](err); ok {
		return []stepJSON{{Lead: "add terrace's ask rules and hook to the repo's Claude Code settings", Command: "terrace setup"}}
	}
	return []stepJSON{}
}

// signIn are the steps past e, credentials that don't work, which err
// wraps: the login command, where signing in helps; where the environment
// holds none, the run again, once a profile is named or it holds some.
func signIn(e *cloud.SignedOutError, err error) []stepJSON {
	if e.Login != "" {
		return []stepJSON{{Lead: "sign in, then run it again", Command: e.Login}}
	}
	s, ok := errors.AsType[*startError](err)
	if !ok || !errors.Is(e.Err, cloud.ErrNoneInEnvironment) {
		return []stepJSON{}
	}
	return []stepJSON{{
		Lead:    "once the tier names a profile in " + repo.ConfigFile + ", or the environment holds credentials, run it again",
		Command: seam.RunCommand(s.in.Verb, s.in.Target, s.in.Flags),
	}}
}

// cancelLead is what cancelling a run in state does: one that waits on a
// person ends at once, since nothing is running (4.8.3); a running one
// once its running units finish (4.8.2).
func cancelLead(state seam.State) string {
	if state.Asking() {
		return "cancel it, which ends it at once, since nothing is running"
	}
	return "cancel it, once its running units finish"
}

// apart are the runs that start each account's units of a run refused for
// profiles that differ on their own, in the order the run's units came
// from Terragrunt's find. Under --with-deps, each runs its account's units
// alone, without it: the dependency would bring the other account back.
func apart(e *config.ProfilesError, s *startError, r runs.Repo) []stepJSON {
	flags := s.in.Flags
	flags.WithDeps = false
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
				Command: seam.RunCommand(s.in.Verb, r.Target(target), flags),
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
