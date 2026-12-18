package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errjoin"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/hcldiag"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/regularfile"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/scaffold"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/shellword"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// The CLI owns every word terrace says: the packages below it give facts
// and structured errors, and these word them, in every mode alike (3.3.1).

// said is an error as terrace says it (3.4.16): its lead, in terrace's own
// words, and its detail, the raw words of a tool, AWS or the system, a line
// apiece.
type said struct {
	lead   string
	detail []string
}

// String is s as text shows it: its lead, then its detail, each line on
// its own, indented.
func (s said) String() string {
	var b strings.Builder
	b.WriteString(s.lead)
	for _, d := range s.detail {
		b.WriteString("\n")
		if d != "" {
			b.WriteString(indented(d))
		}
	}
	return b.String()
}

// indented is d, a line of detail, as text shows it, indented two spaces:
// as its producer wrote it, tabs and trailing spaces kept, but for each
// escape sequence, removed whole, and any other control character, which
// shows as its picture, so none reaches the terminal.
func indented(d string) string {
	parts := strings.Split(withoutEscapes(d), "\t")
	for i, p := range parts {
		parts[i] = ink.Verbatim(p)
	}
	return "  " + strings.Join(parts, "\t")
}

// withoutEscapes is s with each escape sequence removed whole, a tab one
// holds among them.
func withoutEscapes(s string) string {
	var b strings.Builder
	for {
		i := strings.IndexByte(s, 0x1b)
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		s = s[i+ink.EscapeLength(s[i:]):]
	}
}

// voice is what an error is worded with: the zone its times are given in,
// the home folder ~ names, and the repo's root, which its config's paths
// are written from.
type voice struct {
	zone *time.Location
	home string
	root string
}

// doing is what a run in state is doing, as a refusal names it.
func doing(state seam.State) string {
	switch state {
	case seam.StatePlanned:
		return "holding a plan that can still be applied"
	case seam.StateWaiting:
		return "waiting for approval"
	case seam.StateSigningIn:
		return "waiting for the delete sign-in"
	case seam.StatePlanning, seam.StateApplying, seam.StateDestroying, seam.StateCancelling, seam.StateDone,
		seam.StateFailed, seam.StateCancelled, seam.StateRejected, seam.StateExpired:
	}
	return string(state)
}

// ended is how the run in st ended, as prose says it: a finished run as
// what it did, planned, applied or destroyed, a plan whose offer was taken
// as applied, and any other end as its state.
func ended(st record.RunState) string {
	if st.State != seam.StateDone || st.Verb == config.VerbOutput {
		return string(st.State)
	}
	return flow.DoneWord(st.Verb, st.Applies())
}

// endedWhen is how the run in st ended, and when, as at says it: an
// expired one with how far its round had come, as its close says it.
func endedWhen(st record.RunState, at string) string {
	if st.State == seam.StateExpired {
		return strings.Join(flow.Expired(at, st.Lapse()), ", ")
	}
	return ended(st) + " " + at
}

// line is a run on one plain line: what it did and when, and the command
// that shows it, where it has ended, or what it's doing, and the command
// that watches it: what wait, cancel and show print of a run without
// --json, until their own views come (13.2.4).
func line(st record.RunState, zone *time.Location) string {
	switch {
	case st.Unreadable != nil:
		return fmt.Sprintf("run %s's record can't be read", st.Code)
	case st.State.Ended():
		return fmt.Sprintf("run %s %s · see it: %s", st.Code, endedWhen(st, st.EndedAt.In(zone).Format(clockLayout)),
			seam.StepCommand(seam.StepKindShow, st.RunStarted, ""))
	}
	return fmt.Sprintf("run %s is %s · watch it: %s", st.Code, doing(st.State), seam.StepCommand(seam.StepKindWatch, st.RunStarted, ""))
}

// message words err as one text, its times in zone: its lead, then its
// detail, a line apiece.
func message(err error, zone *time.Location) string {
	return explain(err, voice{zone: zone}).String()
}

// explain words err for the person and the agent alike, in v. It follows
// err's wrappers while each wraps one error, and the first the wordings
// know is worded from its facts. Else err is given as it says itself, its
// producers' words carrying every fact: where the walk meets an error that
// wraps none, or several, or wraps any in words of its own, as git's do.
func explain(err error, v voice) said {
	if words, ok := knownWords(err, v); ok {
		return words
	}
	return lines(err.Error())
}

// knownWords are terrace's own words for err, in v, from the first of its
// wrappers the wordings know, as explain walks them; false where none
// knows one.
func knownWords(err error, v voice) (said, bool) {
	for e := err; e != nil; e = wrapped(e) {
		if words, ok := worded(e, v); ok {
			return words, true
		}
	}
	return said{}, false
}

// lines is text as an error says itself: its first line the lead, the rest
// its detail.
func lines(text string) said {
	lead, rest, _ := strings.Cut(text, "\n")
	return said{lead: lead, detail: detailOf(rest)}
}

// detailOf is text as detail, a line apiece, none where it says nothing.
func detailOf(text string) []string {
	text = strings.Trim(text, "\n")
	if strings.TrimSpace(text) == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// beyond is err's words as detail, none where they say no more than bare,
// the error it wraps, says itself.
func beyond(err, bare error) []string {
	if err.Error() == bare.Error() {
		return nil
	}
	return detailOf(err.Error())
}

// besides is the words of the errors err wraps beside sentinel, a line
// apiece: the cause a sentinel's wrapper holds beside it.
func besides(err, sentinel error) []string {
	multi, ok := itself[several](err)
	if !ok {
		return nil
	}
	var out []string
	for _, b := range multi.Unwrap() {
		if b != nil && !errors.Is(b, sentinel) {
			out = append(out, detailOf(b.Error())...)
		}
	}
	return out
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

// worded is err worded from its facts, in v, and false where the wordings
// don't know it. An error worded from the words of an error it wraps is
// worded here, out of wordings, which explain reads.
func worded(err error, v voice) (said, bool) {
	if e, ok := itself[*record.NotWaitingError](err); ok {
		return said{lead: notWaiting(e, v.zone)}, true
	}
	for _, word := range wordings {
		if words, ok := word(err, v); ok {
			return words, true
		}
	}
	return said{}, false
}

// itself is err as an E where it's one itself, never where it wraps one:
// explain follows the wrappers, and words each error as it is.
func itself[E error](err error) (E, bool) {
	e, ok := err.(E) //nolint:errorlint // explain unwraps err itself; this looks at one error alone
	return e, ok
}

// wording words the errors of one type, in a voice, and gives false for
// any other.
type wording func(err error, v voice) (said, bool)

// as words the errors of type E with word, a lead alone.
func as[E error](word func(E) string) wording {
	return spoken(func(e E, _ voice) said { return said{lead: word(e)} })
}

// spoken words the errors of type E with word, in a voice.
func spoken[E error](word func(E, voice) said) wording {
	return func(err error, v voice) (said, bool) {
		e, ok := itself[E](err)
		if !ok {
			return said{}, false
		}
		return word(e, v), true
	}
}

// wordings are the errors the CLI words from their facts, the first to take
// an error wording it.
var wordings = []wording{
	spoken(interrupted),
	emptyTarget,
	spoken(overlap),
	spoken(unreadable),
	spoken(runFailed),
	as(ambiguous),
	as(noSuch),
	as(notFound),
	as(never),
	as(noUnits),
	as(accountMismatch),
	as(toolVersion),
	logReadShort,
	stepFailed,
	terragruntFailed,
	spoken(folderFailed),
	as(noAccount),
	crossingProfiles,
	listProfiles,
	as(profiles),
	spoken(noRepo),
	spoken(stateFolder),
	loginUnchecked,
	awsConfigInTheWay,
	spoken(signedOut),
	as(badTarget),
	spoken(boundary),
	spoken(nestedConfig),
	as(configFile),
	spoken(diagnostics),
	as(unfilterable),
	as(planArgs),
	as(narrowedDestroy),
	as(changedUnits),
	as(outside),
	as(namedAlike),
	as(needsAPerson),
	as(configBelow),
	spoken(cwdUnread),
	spoken(initFileFailed),
}

// interrupted words a command an interrupt, or SIGTERM or SIGHUP, ended:
// the error it ended with as detail, as it says itself, where it says
// more than that the command stopped.
func interrupted(e *interruptedError, _ voice) said {
	const lead = "the command was interrupted"
	if e.err.Error() == context.Canceled.Error() {
		return said{lead: lead}
	}
	return said{lead: lead, detail: detailOf(e.err.Error())}
}

// emptyTarget words a target given empty, which names no folder.
func emptyTarget(err error, _ voice) (said, bool) {
	if !errors.Is(err, start.ErrNoTarget) {
		return said{}, false
	}
	return said{lead: `an empty target names no folder: give one, "." for the folder you're in`}, true
}

// unreadable words a run whose record can't be read: why, as far as its
// facts say, and its folder.
func unreadable(e *record.UnreadableError, v voice) said {
	detail := unreadableDetail(e, v)
	switch {
	case e.Denied():
		return said{lead: fmt.Sprintf("can't read run %s's files: they may belong to another user, such as a run started with sudo", e.Code), detail: detail}
	case newerRecord(e):
		return said{lead: fmt.Sprintf("can't read run %s's record: a newer version of terrace probably wrote it, so update terrace", e.Code), detail: detail}
	}
	return said{lead: fmt.Sprintf("can't read run %s's record", e.Code), detail: detail}
}

// unreadableDetail is a record that can't be read as detail: its folder,
// and what the system said, where its facts give no cause of their own.
func unreadableDetail(e *record.UnreadableError, v voice) []string {
	detail := []string{"folder: " + homed(e.Dir, v.home)}
	if e.Denied() || newerRecord(e) {
		return detail
	}
	return append(detail, detailOf(e.Err.Error())...)
}

// newerRecord reports whether e is a record that holds what this terrace
// doesn't know, most likely a later terrace's writing.
func newerRecord(e *record.UnreadableError) bool {
	kind, _ := errkind.Of(e)
	return kind == errkind.KindVersion
}

func runFailed(e *launch.RunError, _ voice) said {
	if e.Started {
		return said{lead: fmt.Sprintf("run %s started and is still running, but terrace couldn't follow it here", e.Run.Code), detail: detailOf(e.Err.Error())}
	}
	return said{lead: fmt.Sprintf("run %s couldn't start", e.Run.Code), detail: beyond(e.Err, runner.ErrNotStarted)}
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

// notFound words a code no kept run has, and how long runs are kept.
func notFound(e *record.NotFoundError) string {
	days := int(e.KeptFor().Hours() / 24)
	return fmt.Sprintf("there's no run %s in this repo (terrace keeps runs for %d days)", e.Code, days)
}

// logReadShort words a run's log Terragrunt wrote that couldn't be read
// whole, its call and what it said as detail.
func logReadShort(err error, v voice) (said, bool) {
	e, ok := itself[*terragrunt.Error](err)
	if !ok || !errors.Is(e, terragrunt.ErrLogReadShort) {
		return said{}, false
	}
	return said{
		lead:   "terrace couldn't read all of Terragrunt's output for this run, so some units' results may be missing",
		detail: callDetail(e, v),
	}, true
}

// stepFailed words a step terrace asked of Terragrunt that Terragrunt
// failed, what it said and its call as detail; and a step that failed
// otherwise, as it says itself, false.
func stepFailed(err error, v voice) (said, bool) {
	e, ok := itself[*terragrunt.StepError](err)
	if !ok {
		return said{}, false
	}
	calls, ok := terragruntCalls(e.Err)
	if !ok {
		return said{}, false
	}
	if e.Step == terragrunt.StepVersion {
		return said{lead: stepLead(e, calls[0]), detail: detailOf(calls[0].Says())}, true
	}
	return said{lead: stepLead(e, calls[0]), detail: callsDetail(calls, v)}, true
}

// terragruntFailed words a Terragrunt call that failed outside any step,
// or several, what each said and its call as detail.
func terragruntFailed(err error, v voice) (said, bool) {
	calls, ok := terragruntCalls(err)
	if !ok {
		return said{}, false
	}
	return said{lead: "Terragrunt failed", detail: callsDetail(calls, v)}, true
}

// terragruntCalls are the Terragrunt calls that failed, err itself or the
// errors it joins, and false where err is anything else, or a log read
// short, which logReadShort words.
func terragruntCalls(err error) ([]*terragrunt.Error, bool) {
	errs := []error{err}
	if joined, ok := errjoin.Split(err); ok {
		errs = joined
	}
	calls := make([]*terragrunt.Error, 0, len(errs))
	for _, e := range errs {
		call, ok := itself[*terragrunt.Error](e)
		if !ok || errors.Is(call, terragrunt.ErrLogReadShort) {
			return nil, false
		}
		calls = append(calls, call)
	}
	return calls, len(calls) > 0
}

// stepLead is what failed in e, a step Terragrunt failed, as call, its
// failing call, was classed: a tool missing, a check of the units' config
// Terragrunt failed by itself, or Terragrunt failing while it took the step.
func stepLead(e *terragrunt.StepError, call *terragrunt.Error) string {
	switch {
	case errors.Is(call, terragrunt.ErrNotInstalled):
		return fmt.Sprintf("terrace needs Terragrunt %s or later, and found none", terragrunt.ToolTerragrunt.Minimum())
	case errors.Is(call, terragrunt.ErrToolNotFound):
		return "Terragrunt can't find the OpenTofu or Terraform the units run"
	case e.Step == terragrunt.StepVersion:
		return versionCallFailed(call)
	case e.Step == terragrunt.StepValidate && configRefused(call):
		if len(e.Units) == 1 {
			return "Terragrunt's check of " + e.Units[0].String() + "'s config failed, so nothing ran"
		}
		return "Terragrunt's check of the units' config failed, so nothing ran"
	}
	return "Terragrunt failed while it " + stepDoing(e.Step)
}

// configRefused reports whether call failed for the units' config: of kind
// config, Terragrunt exiting by itself, no signal or crash ending it.
func configRefused(call *terragrunt.Error) bool {
	exit, ok := errors.AsType[*runner.ExitError](call.Err)
	kind, _ := errkind.Of(call)
	return ok && exit.Code > 0 && kind == errkind.KindConfig
}

// stepDoing is what Terragrunt was doing in step, said after "while it".
func stepDoing(step terragrunt.Step) string {
	switch step {
	case terragrunt.StepValidate:
		return "checked the units' config"
	case terragrunt.StepFind:
		return "found the units"
	case terragrunt.StepStacks:
		return "generated the stacks"
	case terragrunt.StepOutputs:
		return "read the outputs"
	case terragrunt.StepToolVersions:
		return "checked the tools' versions"
	case terragrunt.StepVersion:
		return "said its version"
	}
	return "ran"
}

// versionCallFailed is terragrunt --version failing, and how it exited.
func versionCallFailed(e *terragrunt.Error) string {
	failed := "terrace couldn't run Terragrunt: terragrunt " + strings.Join(e.Args, " ") + " failed"
	if exit, ok := errors.AsType[*runner.ExitError](e.Err); ok && exit.Code > 0 {
		return fmt.Sprintf("%s (exit %d)", failed, exit.Code)
	}
	return failed
}

// callsDetail is each of calls as detail: what Terragrunt said, then the
// call it said it of.
func callsDetail(calls []*terragrunt.Error, v voice) []string {
	var detail []string
	for _, c := range calls {
		detail = append(detail, detailOf(c.Says())...)
		detail = append(detail, ran(c, v))
	}
	return detail
}

// callDetail is a call as detail: the call, then what Terragrunt said.
func callDetail(e *terragrunt.Error, v voice) []string {
	return append([]string{ran(e, v)}, detailOf(e.Says())...)
}

// ran is the Terragrunt call e made, and the folder it ran in.
func ran(e *terragrunt.Error, v voice) string {
	return "ran: terragrunt " + strings.Join(e.Args, " ") + " in " + homed(e.Dir, v.home)
}

func folderFailed(e *terragrunt.FolderError, _ voice) said {
	return said{lead: "terrace couldn't read or write this run's files in its state folder", detail: detailOf(e.Err.Error())}
}

func noAccount(e *config.NoAccountError) string {
	return fmt.Sprintf("%s checks which account each unit is in, and %s no %s above %s, so terrace can't tell: %s",
		e.Verb, count(len(e.Units), "unit has", "units have"), guardName(e.GuardFile), pronoun(len(e.Units)), paths(e.Units))
}

// guardName names the guard file f, as the account guard does, or for no
// name, any guard file.
func guardName(f account.GuardFile) string {
	if f == "" {
		return "guard file"
	}
	return string(f)
}

// stateFolder words a state folder terrace can't keep runs in: why, and
// how to move it.
func stateFolder(e *record.StateFolderError, v voice) said {
	if e.IgnoresOwnership {
		return said{lead: fmt.Sprintf("terrace's state folder %s is on a %s volume that ignores ownership, so its files can't be kept yours alone; "+
			"set XDG_STATE_HOME to a folder on a local disk that keeps it", homed(e.Dir, v.home), e.FileSystem)}
	}
	return said{lead: fmt.Sprintf("terrace's state folder %s is on %s, not a local disk; set XDG_STATE_HOME to a folder on a local disk",
		homed(e.Dir, v.home), e.FileSystem)}
}

func noRepo(e *repo.NoRepoError, v voice) said {
	return said{lead: fmt.Sprintf("%s isn't in a git repository, and has no %s in it or any folder above it, so terrace can't tell where the repo is",
		homed(e.Dir, v.home), repo.ConfigFile)}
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
func boundary(e *repo.BoundaryError, _ voice) said {
	away := fmt.Sprintf("%s isn't in the repo at %s", e.Target, e.Root)
	switch {
	case errors.Is(e.Err, repo.ErrOtherConfig):
		return said{lead: fmt.Sprintf("%s: it's under another %s, %s", away, repo.ConfigFile, e.Other)}
	case errors.Is(e.Err, repo.ErrOtherWorkTree) && e.Other != "":
		return said{lead: fmt.Sprintf("%s: it's in another git repository, at %s", away, e.Other)}
	case errors.Is(e.Err, repo.ErrOtherWorkTree):
		return said{lead: away + ": it isn't in a git repository"}
	case errors.Is(e.Err, repo.ErrNoWorkTree):
		return said{lead: away + ": it isn't in a git repository git can read", detail: besides(e.Err, repo.ErrNoWorkTree)}
	}
	return said{lead: fmt.Sprintf("%s: it's %v", away, e.Err)}
}

func nestedConfig(e *repo.NestedConfigError, v voice) said {
	return said{lead: fmt.Sprintf("there are two %s files in one git repository, %s and %s below it, so terrace can't tell which sets the rules: keep one",
		repo.ConfigFile, homed(e.Outer, v.home), homed(e.Inner, v.home))}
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

// diagnostics words a config terrace can't read, terrace.hcl or a guard
// file: how many errors it has, then HCL's own diagnostics, every one,
// verbatim, their paths from the repo's root (decision 86).
func diagnostics(e *hcldiag.Error, v voice) said {
	rel := fromRoot(e, v.root)
	var text strings.Builder
	if err := rel.WriteText(&text, hcldiag.TextOptions{}); err != nil {
		return lines(e.Error())
	}
	errs := len(e.Diagnostics.Errs())
	files := diagnosedFiles(rel)
	what := "terrace's config"
	if len(files) > 0 {
		what = joinAnd(files)
	}
	has := "has"
	if len(files) > 1 {
		has = "have"
	}
	return said{lead: fmt.Sprintf("%s %s %s, so nothing ran", what, has, count(errs, "error", "errors")), detail: detailOf(text.String())}
}

// fromRoot is e with the paths of its files written from root, as given
// where root is empty or a path isn't under it.
func fromRoot(e *hcldiag.Error, root string) *hcldiag.Error {
	rel := func(path string) string { return underRoot(root, path) }
	out := &hcldiag.Error{Diagnostics: make([]*hcl.Diagnostic, len(e.Diagnostics)), Files: map[string]*hcl.File{}}
	for name, f := range e.Files {
		out.Files[rel(name)] = f
	}
	for i, d := range e.Diagnostics {
		moved := *d
		moved.Subject = movedRange(d.Subject, rel)
		moved.Context = movedRange(d.Context, rel)
		out.Diagnostics[i] = &moved
	}
	return out
}

// movedRange is r with its file's path as rel gives it, nil for none.
func movedRange(r *hcl.Range, rel func(string) string) *hcl.Range {
	if r == nil {
		return nil
	}
	moved := *r
	moved.Filename = rel(r.Filename)
	return &moved
}

// diagnosedFiles are the files e's errors are in, each once, in order. An
// error that names no file is in the file e read, where it read one, and
// else in one of the files it read, where they share a name, as guard
// files do.
func diagnosedFiles(e *hcldiag.Error) []string {
	var files []string
	unnamed := false
	for _, d := range e.Diagnostics.Errs() {
		diag, ok := errors.AsType[*hcl.Diagnostic](d)
		switch {
		case !ok || diag.Subject == nil:
			unnamed = true
		case !slices.Contains(files, diag.Subject.Filename):
			files = append(files, diag.Subject.Filename)
		}
	}
	if read, ok := readFile(e.Files); unnamed && ok && !slices.Contains(files, read) {
		files = append(files, read)
	}
	return files
}

// readFile names the file of files, those a config's error read: the one
// it read, or one of those it read, where all share a name; false where
// it read none, or files of different names.
func readFile(files map[string]*hcl.File) (string, bool) {
	names := slices.Sorted(maps.Keys(files))
	switch {
	case len(names) == 0:
		return "", false
	case len(names) == 1:
		return names[0], true
	}
	base := filepath.Base(names[0])
	for _, n := range names[1:] {
		if filepath.Base(n) != base {
			return "", false
		}
	}
	return "one of the " + base + " files", true
}

// unfilterable words a folder Terragrunt's filters can't name, and what to
// change.
func unfilterable(e *terragrunt.UnfilterableError) string {
	rename := fmt.Sprintf(`rename it without any of %s, without "...", and without a space at either end`,
		strings.Join(strings.Split(terragrunt.FilterSyntax, ""), " "))
	if e.Root {
		return fmt.Sprintf("Terragrunt finds units from the top of the git repository, and its filters can't name the repo's root from there, %q: %s", e.Name, rename)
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
	return fmt.Sprintf("plan_args in %s pass %s, which terrace can't allow, since it changes the plan terrace reads: remove it",
		repo.ConfigFile, strings.Join(e.Args, " "))
}

// narrowedDestroy words a destroy whose plan arguments narrow it (4.3.13).
func narrowedDestroy(e *terragrunt.NarrowedDestroyError) string {
	return fmt.Sprintf("plan_args in %s pass %s, which would narrow the destroy's plan but not the destroy, which runs without a saved plan: "+
		"remove it from plan_args, or narrow the target instead", repo.ConfigFile, strings.Join(e.Args, " "))
}

// changedUnits words units Terragrunt finds other than those the run's
// tiers were settled on, once it looks under the run's own environment.
// Running again finds the same, so it names no next step.
func changedUnits(e *terragrunt.ChangedUnitsError) string {
	var parts []string
	if len(e.Added) > 0 {
		parts = append(parts, paths(e.Added)+plural(len(e.Added), " is new", " are new"))
	}
	if len(e.Gone) > 0 {
		parts = append(parts, paths(e.Gone)+plural(len(e.Gone), " is gone", " are gone"))
	}
	return "Terragrunt found different units when terrace looked again under the run's profile: " + strings.Join(parts, ", ") +
		". The units' config finds units by the AWS profile and environment it runs under, so terrace stops rather than run units it didn't check."
}

func outside(e *terragrunt.OutsideError) string {
	return fmt.Sprintf("Terragrunt lists a unit outside the repo's root: %s", e.Unit)
}

func namedAlike(e *terragrunt.NamedAlikeError) string {
	return fmt.Sprintf("the unit at the repo's root and %s have the same name in Terragrunt's output, so terrace can't tell their results apart: "+
		"rename %s's folder, or run them separately", e.Unit, e.Unit)
}

// overlap words a run in the way (4.2.2): what it's doing, or for one
// whose record can't be read, why, as far as its facts say (10.3.5).
func overlap(e *record.OverlapError, v voice) said {
	if u, ok := errors.AsType[*record.UnreadableError](e.Run.Unreadable); ok {
		lead := fmt.Sprintf("this run can't start: run %s may be using the same units, and terrace can't read its record", e.Run.Code)
		switch {
		case u.Denied():
			lead += ": its files may belong to another user, such as a run started with sudo"
		case newerRecord(u):
			lead += ": a newer version of terrace probably wrote it, so update terrace"
		}
		return said{lead: lead, detail: unreadableDetail(u, v)}
	}
	return said{lead: fmt.Sprintf("this run can't start: run %s is using some of the same units, and it's %s", e.Run.Code, doing(e.Run.State))}
}

// notWaiting words an answer refused (5.4.6, 4.4.8, 5.4.7): how the
// question it was given against was answered, where it was, and what the
// run has done since; where the run asks another question now, that it
// has moved on; and else what the run is doing, or how and when it ended.
// It's the one wording of a run with nothing to approve.
func notWaiting(e *record.NotWaitingError, zone *time.Location) string {
	st := e.Run
	switch {
	case e.Answered != nil && e.Answered.Answered.Answer != seam.AnswerExpired:
		said := answered(st.Code, e.Answered, zone)
		if st.State == seam.StateRejected && e.Answered.Answered.Answer == seam.AnswerRejected {
			return said
		}
		return said + ", and " + standing(st, zone)
	case !e.Asked.IsZero() && st.AwaitsApproval():
		return fmt.Sprintf("run %s has moved on since the user was asked, so nothing is approved: %s", st.Code, standing(st, zone))
	case st.State.Ended():
		return fmt.Sprintf("run %s has already ended: %s", st.Code, endedAt(st, zone))
	case st.Held != nil, st.State == seam.StateSigningIn:
		return fmt.Sprintf("run %s is already approved: %s", st.Code, standing(st, zone))
	}
	return fmt.Sprintf("run %s has nothing to approve: %s", st.Code, standing(st, zone))
}

// answered is how and when a run's question was answered, a, by a yes or
// a no. An expiry is worded as how the run ended, by how far its round
// had come.
func answered(code seam.Code, a *record.Answer, zone *time.Location) string {
	at := a.At.In(zone).Format(clockLayout)
	if a.Answered.Answer == seam.AnswerRejected {
		return fmt.Sprintf("the user already rejected run %s at %s", code, at)
	}
	return fmt.Sprintf("run %s was already approved at %s", code, at)
}

// endedAt is how and when the run in st ended, an expired one with how far
// its round had come, as its close says it.
func endedAt(st record.RunState, zone *time.Location) string {
	return endedWhen(st, "at "+st.EndedAt.In(zone).Format(clockLayout))
}

// standing is what the run in st is doing, or how and when it ended.
func standing(st record.RunState, zone *time.Location) string {
	switch {
	case st.State.Ended():
		return "it has ended: " + endedAt(st, zone)
	case st.Held != nil:
		return fmt.Sprintf("it waits for the user to log in to profile %s", st.Held.Profile)
	case st.State == seam.StateSigningIn:
		return "it waits for the user's delete sign-in, which they give in " + seam.StepCommand(seam.StepKindWatch, st.RunStarted, "")
	case st.AwaitsApproval():
		return roundWaits(st.Question.Round)
	}
	return "it's " + doing(st.State)
}

// roundWaits is a run that waits for approval of round's plan, a later
// round said in full (86.13).
func roundWaits(round int) string {
	waits := fmt.Sprintf("it now waits for approval of round %d's plan", round)
	if round > 1 {
		waits += fmt.Sprintf(" (units that needed round %d applied first)", round-1)
	}
	return waits
}

// never words a run its units' tiers never allow (4.3.4).
func never(e *config.NeverError) string {
	if len(e.Tiers) == 1 && len(e.Tiers[0].Units) == 1 {
		t := e.Tiers[0]
		return fmt.Sprintf("terrace won't %s %s: its tier, %s, never allows %s (%s)", verbPhrase(e.Verb), t.Units[0], t.Tier, verbNoun(e.Verb), repo.ConfigFile)
	}
	parts := make([]string, len(e.Tiers))
	for i, t := range e.Tiers {
		parts[i] = fmt.Sprintf("tier %s, for %s", t.Tier, paths(t.Units))
		if i == 0 {
			parts[i] = fmt.Sprintf("tier %s never allows %s, for %s", t.Tier, verbNoun(e.Verb), paths(t.Units))
		}
	}
	return fmt.Sprintf("terrace won't %s these units: %s", verbPhrase(e.Verb), strings.Join(parts, "; "))
}

// verbPhrase is what v does to units, said before them.
func verbPhrase(v config.Verb) string {
	if v == config.VerbOutput {
		return "read the outputs of"
	}
	return string(v)
}

// verbNoun is a run of v, as a noun.
func verbNoun(v config.Verb) string {
	switch v {
	case config.VerbApply:
		return "an apply"
	case config.VerbOutput:
		return "a read of outputs"
	case config.VerbPlan, config.VerbDestroy:
	}
	return "a " + string(v)
}

func noUnits(e *terragrunt.NoUnitsError) string {
	switch {
	case len(e.Removed) > 0:
		return fmt.Sprintf("the units under %s that changed between the default branch and this branch were all removed, and nothing runs them: %s",
			e.Target, paths(e.Removed))
	case e.Affected:
		return fmt.Sprintf("no units under %s changed between the default branch and this branch", e.Target)
	}
	return fmt.Sprintf("there are no units under %s", e.Target)
}

func accountMismatch(e *cloud.AccountMismatchError) string {
	if e.Unit.IsZero() {
		return fmt.Sprintf("%s account %s, not %s", logsInTo(e.Credentials), e.Found, e.Expected)
	}
	check := "check the profile in ~/.aws/config, or the tier's profile in " + repo.ConfigFile
	if _, named := e.Credentials.Profile(); !named {
		check = "check the AWS login in your environment, or name a profile for the tier in " + repo.ConfigFile
	}
	return fmt.Sprintf("%s account %s, but %s is in account %s, as its %s says: %s",
		logsInTo(e.Credentials), e.Found, e.Unit, e.Expected, guardName(e.GuardFile), check)
}

// logsInTo is what c log in to, said before the account.
func logsInTo(c cloud.Credentials) string {
	return credentialsName(c) + " logs in to"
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
	return "this run can't start: " + strings.Join(profileParts(e, "its units"), "; ")
}

// crossingProfiles words profiles that differ in a run under --with-deps,
// whose units, with their dependencies, cross accounts, as its command
// line says: a run's start refused, err, is worded from its refusal
// otherwise.
func crossingProfiles(err error, _ voice) (said, bool) {
	s, ok := itself[*startError](err)
	if !ok || !s.in.Flags.WithDeps {
		return said{}, false
	}
	e, ok := errors.AsType[*config.ProfilesError](s.err)
	if !ok || len(e.Conflicts) == 0 {
		return said{}, false
	}
	return said{lead: "this run can't start: its units, with their dependencies, cross accounts, and " + strings.Join(profileParts(e, "they"), "; ")}, true
}

// profileParts are what refuses a run's profiles, each worded: the
// profiles the units, as units names them, need that differ, then those
// it can't make.
func profileParts(e *config.ProfilesError, units string) []string {
	var parts []string
	if len(e.Conflicts) > 0 {
		differ := make([]string, len(e.Conflicts))
		for i, c := range e.Conflicts {
			differ[i] = fmt.Sprintf("different %s profiles (%s)", phaseWords(c.Phase), needsWords(c.Needs, "needs"))
		}
		parts = append(parts, units+" need "+joinAnd(differ)+", and one run uses one profile for each step, so run each account's units on its own")
	}
	return append(parts, unmadeProfiles(e)...)
}

// unmadeProfiles are the profiles e refuses as it can't make them, each
// worded: one made from the account of a unit with none, and one made from
// an account's name that can't name an AWS profile.
func unmadeProfiles(e *config.ProfilesError) []string {
	var parts []string
	for _, a := range e.Accountless {
		parts = append(parts, fmt.Sprintf("its tier's %s profile, %s, takes each unit's account, and %s has no %s above it to give one",
			phaseWords(a.Phase), a.Profile, a.Unit, guardName(e.GuardFile)))
	}
	for _, i := range e.Invalid {
		parts = append(parts, fmt.Sprintf("%s's %s profile %q, made from its account's name, can't name an AWS profile", i.Unit, phaseWords(i.Phase), i.Profile))
	}
	return parts
}

// needsWords are each account and the profile its units need, as verb
// says it.
func needsWords(needs []config.ProfileNeed, verb string) string {
	words := make([]string, len(needs))
	for i, n := range needs {
		words[i] = fmt.Sprintf("%s %s %s", accountName(n.Account), verb, n.Profile)
	}
	return strings.Join(words, ", ")
}

// phaseWords is the step of a run p is, as a person says it.
func phaseWords(p config.Phase) string {
	if p == config.PhaseDeleteSignin {
		return "delete sign-in"
	}
	return string(p)
}

func signedOut(e *cloud.SignedOutError, v voice) said {
	profile, named := e.Credentials.Profile()
	switch {
	case errors.Is(e.Err, cloud.ErrNoneInEnvironment):
		return said{lead: "terrace found no AWS login to check accounts with: the tier names no profile, and AWS's defaults, " +
			"environment variables and the default profile, give none. Name a profile for the tier in " + repo.ConfigFile + ", or log in to the default profile."}
	case errors.Is(e.Err, cloud.ErrExpired):
		expired := loginOf(e.Credentials) + " expired"
		if !e.ExpiredAt.IsZero() {
			expired += " at " + e.ExpiredAt.In(v.zone).Format(clockLayout)
		}
		return said{lead: expired}
	case errors.Is(e.Err, cloud.ErrSignedOut):
		return said{lead: credentialsName(e.Credentials) + " is logged out"}
	case errors.Is(e.Err, cloud.ErrNoProfile) && named:
		return said{lead: fmt.Sprintf("there's no profile %s in ~/.aws/config: check the profile names in %s", profile, repo.ConfigFile)}
	case errors.Is(e.Err, cloud.ErrRoleRefused):
		return said{lead: "AWS refused " + credentialsName(e.Credentials) + ": its user can't take the role it names", detail: beyond(e.Err, cloud.ErrRoleRefused)}
	case errors.Is(e.Err, cloud.ErrRefused):
		return said{lead: "AWS refused " + loginOf(e.Credentials), detail: beyond(e.Err, cloud.ErrRefused)}
	case errors.Is(e.Err, cloud.ErrNoCredentials):
		return said{lead: credentialsName(e.Credentials) + " gives no AWS login terrace can use", detail: beyond(e.Err, cloud.ErrNoCredentials)}
	}
	return said{lead: credentialsName(e.Credentials) + " can't be used", detail: detailOf(e.Err.Error())}
}

// loginUnchecked words a login whose check couldn't be made: AWS didn't
// answer, or the AWS config, or one of AWS's files beside it, is in the
// way; what AWS's SDK said as detail. A login that doesn't work, and a
// check an interrupt cut short, are worded below it; any other failure,
// of a cause terrace can't tell, as the check that failed, its raw text
// as detail.
func loginUnchecked(err error, _ voice) (said, bool) {
	e, ok := itself[*start.LoginError](err)
	if !ok {
		return said{}, false
	}
	if _, out := errors.AsType[*cloud.SignedOutError](e.Err); out || errors.Is(e.Err, context.Canceled) || errors.Is(e.Err, context.DeadlineExceeded) {
		return said{}, false
	}
	text := strings.TrimPrefix(e.Err.Error(), e.Credentials.String()+": ")
	whys := append([]sentinelWhy{{sentinel: cloud.ErrOutOfReach, login: "AWS didn't answer"}}, configWhys...)
	for _, w := range whys {
		if errors.Is(e.Err, w.sentinel) {
			return said{lead: "couldn't check " + loginOf(e.Credentials) + ": " + w.login, detail: sdkSaid(text, w.sentinel)}, true
		}
	}
	return said{lead: "couldn't check " + loginOf(e.Credentials), detail: detailOf(text)}, true
}

// awsConfigInTheWay words the AWS config, or one of AWS's files beside it,
// in the way of anything else terrace asks of AWS, a delete sign-in among
// them: the error that gives its sentinel, what AWS's SDK said as detail.
func awsConfigInTheWay(err error, _ voice) (said, bool) {
	if w, ok := configWhy(err); ok && strings.HasPrefix(err.Error(), w.sentinel.Error()) {
		return said{lead: w.other, detail: sdkSaid(err.Error(), w.sentinel)}, true
	}
	return said{}, false
}

// configWhy is the AWS config, or one of AWS's files beside it, in the way
// of err, and false where neither is.
func configWhy(err error) (sentinelWhy, bool) {
	for _, w := range configWhys {
		if errors.Is(err, w.sentinel) {
			return w, true
		}
	}
	return sentinelWhy{}, false
}

// sentinelWhy is what a sentinel of the cloud package's says, in words: of
// a login's check, and of anything else.
type sentinelWhy struct {
	sentinel     error
	login, other string
}

// configWhys are the AWS config, or one of AWS's files beside it, in the
// way, by the cloud package's sentinel.
var configWhys = []sentinelWhy{
	{cloud.ErrBadProfile, "terrace can't use the AWS config", "terrace can't use the AWS config"},
	{cloud.ErrUnreadable, "terrace can't read one of AWS's login files", "terrace can't read one of AWS's cached files"},
	{cloud.ErrUnwritable, "terrace can't save the renewed login to AWS's files", "terrace can't write one of AWS's cached files"},
}

// oneLine is err as one line, in v, as the run's view shows why a sign-in
// failed: its lead, and where the AWS config or one of AWS's files is in
// the way, the first line of what AWS said, which names the profile, the
// file or what in it can't be read.
func oneLine(err error, v voice) string {
	words := explain(err, v)
	if _, ok := configWhy(err); !ok || len(words.detail) == 0 {
		return words.lead
	}
	// The view ends the line with a full stop of its own.
	first := strings.TrimSuffix(strings.TrimSpace(ink.Verbatim(words.detail[0])), ".")
	if first == "" {
		return words.lead
	}
	return words.lead + ": " + first
}

// sdkSaid is what AWS's SDK said, as detail: text, the cloud package's
// words, without the sentinel it writes before them, which the lead says.
func sdkSaid(text string, sentinel error) []string {
	text = strings.TrimPrefix(text, sentinel.Error())
	return detailOf(strings.TrimPrefix(text, ": "))
}

// credentialsName names the login c are, as a person reads it.
func credentialsName(c cloud.Credentials) string {
	if p, ok := c.Profile(); ok {
		return "profile " + string(p)
	}
	if _, ok := c.Keys(); ok {
		return "the delete sign-in"
	}
	if c.IsEnvironment() {
		return "the AWS login in your environment"
	}
	return "no AWS login"
}

// loginOf names the login of c.
func loginOf(c cloud.Credentials) string {
	if p, ok := c.Profile(); ok {
		return "profile " + string(p) + "'s login"
	}
	return credentialsName(c)
}

// next are the steps that get past err, their targets written from the
// folder of repo the command runs in.
func next(err error, r runs.Repo) []stepJSON {
	if steps, ok := runNext(err, r); ok {
		return steps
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
				Lead:    "show the one in " + u.Name,
				Command: shellword.Join("terrace", "show", string(e.Code), u.Arg, e.Address),
			}
		}
		return out
	}
	if s, ok := errors.AsType[*stepsError](err); ok {
		return s.next
	}
	if e, ok := errors.AsType[*configBelowError](err); ok {
		return []stepJSON{configBelowNext(e, r.Cwd)}
	}
	if _, ok := errors.AsType[*scaffold.FileError](err); ok {
		return []stepJSON{initAgain}
	}
	if e, ok := errors.AsType[*needsAPersonError](err); ok {
		return []stepJSON{{Lead: "for the user to see the run, and approve it if it waits", Command: shellword.Join("terrace", "watch", string(e.code))}}
	}
	if _, ok := errors.AsType[*record.NotFoundError](err); ok {
		return []stepJSON{{Lead: "see today's runs", Command: "terrace runs"}}
	}
	if _, ok := errors.AsType[*repo.NoRepoError](err); ok {
		return []stepJSON{{Lead: "set terrace up", Command: "terrace setup"}}
	}
	return []stepJSON{}
}

// runNext are the steps past err where it names a run: the run in the
// way, one whose launch failed, or one nothing can approve.
func runNext(err error, r runs.Repo) ([]stepJSON, bool) {
	if e, ok := errors.AsType[*record.OverlapError](err); ok {
		if e.Run.Unreadable != nil {
			return []stepJSON{}, true
		}
		return []stepJSON{
			{Lead: "watch run " + string(e.Run.Code), Command: seam.StepCommand(seam.StepKindWatch, e.Run.RunStarted, "")},
			{Lead: cancelLead(e.Run.State), Command: shellword.Join("terrace", "cancel", string(e.Run.Code))},
		}, true
	}
	if e, ok := errors.AsType[*launch.RunError](err); ok {
		if e.Started {
			return []stepJSON{{Lead: "watch the run", Command: seam.StepCommand(seam.StepKindWatch, e.Run.RunStarted, "")}}, true
		}
		return []stepJSON{{Lead: "see what happened", Command: seam.StepCommand(seam.StepKindShow, e.Run.RunStarted, "")}}, true
	}
	return nil, false
}

// signIn are the steps past e, credentials that don't work, which err
// wraps: the login command, where logging in helps; where the environment
// holds none, the run again, once a profile is named or it holds some.
func signIn(e *cloud.SignedOutError, err error) []stepJSON {
	if e.Login != "" {
		return []stepJSON{{Lead: "log in, then run it again", Command: e.Login}}
	}
	s, ok := errors.AsType[*startError](err)
	if !ok || !errors.Is(e.Err, cloud.ErrNoneInEnvironment) {
		return []stepJSON{}
	}
	return []stepJSON{{
		Lead:    "then run it again",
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
				Lead:    aloneLead(s.in.Verb, n.Account),
				Command: seam.RunCommand(s.in.Verb, r.Target(target), flags),
			})
		}
	}
	return out
}

// aloneLead is the lead of a step that runs v over an account's units on
// their own.
func aloneLead(v config.Verb, a account.Name) string {
	return fmt.Sprintf("%s %s's units on their own", verbPhrase(v), accountName(a))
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

// joinAnd joins words as a list: "a", "a and b", "a, b and c".
func joinAnd(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func pronoun(n int) string {
	return plural(n, "it", "them")
}

// plural is one where n is one, and many otherwise.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
