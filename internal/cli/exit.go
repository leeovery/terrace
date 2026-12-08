package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/hashicorp/hcl/v2"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/hcldiag"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terminal"
	"github.com/leeovery/terrace/internal/terragrunt"
)

// The exit statuses (3.5), the same in every mode (3.5.7).
const (
	// statusOK: the command did what it was asked (3.5.1).
	statusOK = 0
	// statusFailed: a run failed, or terrace hit an error of its own
	// (3.5.2).
	statusFailed = 1
	// statusUsage: a command line terrace can't act on, or a code no kept
	// run has (3.5.3).
	statusUsage = 2
	// statusRefused: refused before it started (3.5.4).
	statusRefused = 3
	// statusWaiting: the command ended while the run waits for a person
	// (3.5.5).
	statusWaiting = 4
	// statusNotApplied: the run ended without applying, as rejected,
	// cancelled or expired (3.5.6).
	statusNotApplied = 5
	// statusInterrupted is the exit status of a command the person
	// interrupted: 128 and SIGINT's number, as a shell reports it.
	statusInterrupted = 130
)

// statusOf is the exit status of a command that ended with err, which isn't
// nil: interrupted where ctx ended, and else by err's kind. A run that was
// recorded before its launch failed has started, as far as its exit goes,
// though ctx ended too, as has a read of outputs that failed once its
// checks passed.
// What this terrace can't read is a refusal before a start (3.5.4) where a
// start meets it, or approve, which a later terrace has; anywhere else it's
// a failure to read it (3.5.2).
func statusOf(ctx context.Context, err error) int {
	if s, ok := errors.AsType[*statusError](err); ok {
		return s.status
	}
	if _, ok := errors.AsType[*launch.RunError](err); ok {
		return statusFailed
	}
	if _, ok := errors.AsType[*signalledError](err); ok || ctx.Err() != nil {
		return statusInterrupted
	}
	if _, ok := errors.AsType[*lists.ReadError](err); ok {
		return statusFailed
	}
	kind, _ := errkind.Of(err)
	switch kind {
	case errkind.KindUsage, errkind.KindNotFound:
		return statusUsage
	case errkind.KindVersion:
		if refusedBeforeStart(err) {
			return statusRefused
		}
		return statusFailed
	case errkind.KindConfig, errkind.KindNoRepo, errkind.KindNoUnits, errkind.KindNever, errkind.KindProfiles,
		errkind.KindOverlap, errkind.KindSignedOut, errkind.KindAccountMismatch, errkind.KindNoAccount:
		return statusRefused
	case errkind.KindNotWaiting, errkind.KindState, errkind.KindCloud, errkind.KindInternal:
	}
	return statusFailed
}

// kindOf is err's kind (3.4.16): state for a command interrupted, or a run
// whose process didn't start; else its own; and internal for an error of
// no other kind, so none goes without one.
func kindOf(err error) errkind.Kind {
	if _, ok := errors.AsType[*interruptedError](err); ok {
		return errkind.KindState
	}
	if kind, ok := errkind.Of(err); ok {
		return kind
	}
	if notStarted(err) {
		return errkind.KindState
	}
	return errkind.KindInternal
}

// notStarted reports whether err is a run's launch whose process didn't
// start.
func notStarted(err error) bool {
	e, ok := errors.AsType[*launch.RunError](err)
	return ok && !e.Started
}

// reasonOf is the reason that refines kind, err's, read from the error
// that gave err its kind; empty where its facts give none.
func reasonOf(err error, kind errkind.Kind) errkind.Reason {
	if _, ok := errors.AsType[*interruptedError](err); ok {
		return errkind.ReasonInterrupted
	}
	if notStarted(err) && kind == errkind.KindState {
		return errkind.ReasonLaunch
	}
	kinded, ok := errors.AsType[errkind.Kinded](err)
	if !ok {
		return ""
	}
	switch kind {
	case errkind.KindSignedOut:
		return signedOutReason(kinded)
	case errkind.KindVersion:
		return versionReason(kinded)
	case errkind.KindConfig:
		return configReason(kinded)
	case errkind.KindState:
		if _, ok := itself[*terragrunt.FolderError](kinded); ok {
			return errkind.ReasonFolder
		}
	case errkind.KindUsage, errkind.KindNoRepo, errkind.KindNoUnits, errkind.KindNever, errkind.KindProfiles,
		errkind.KindOverlap, errkind.KindAccountMismatch, errkind.KindNoAccount, errkind.KindNotFound,
		errkind.KindNotWaiting, errkind.KindCloud, errkind.KindInternal:
	}
	return ""
}

// signedOutReason is why a login doesn't work, as e says it.
func signedOutReason(e errkind.Kinded) errkind.Reason {
	out, ok := itself[*cloud.SignedOutError](e)
	if !ok {
		return ""
	}
	reasons := []struct {
		err    error
		reason errkind.Reason
	}{
		{cloud.ErrNoneInEnvironment, errkind.ReasonNoneInEnvironment},
		{cloud.ErrExpired, errkind.ReasonExpired},
		{cloud.ErrSignedOut, errkind.ReasonLoggedOut},
		{cloud.ErrNoProfile, errkind.ReasonNoProfile},
		{cloud.ErrRoleRefused, errkind.ReasonRoleRefused},
		{cloud.ErrRefused, errkind.ReasonRefused},
	}
	for _, r := range reasons {
		if errors.Is(out.Err, r.err) {
			return r.reason
		}
	}
	return ""
}

// versionReason is what's wrong with a tool, or a record, as e says it.
func versionReason(e errkind.Kinded) errkind.Reason {
	if u, ok := itself[*record.UnreadableError](e); ok && newerRecord(u) {
		return errkind.ReasonNewerRecord
	}
	if v, ok := itself[*terragrunt.VersionError](e); ok {
		if v.Found == "" {
			return errkind.ReasonToolMissing
		}
		if _, err := terragrunt.ParseVersion(v.Found); err == nil {
			return errkind.ReasonToolOld
		}
		return errkind.ReasonToolFailed
	}
	call, ok := itself[*terragrunt.Error](e)
	switch {
	case !ok:
		return ""
	case errors.Is(call, terragrunt.ErrNotInstalled), errors.Is(call, terragrunt.ErrToolNotFound):
		return errkind.ReasonToolMissing
	case errors.Is(call, terragrunt.ErrVersionConstraint):
		return errkind.ReasonToolOld
	}
	return errkind.ReasonToolFailed
}

// configReason is which config refuses the command, as e says it:
// terrace.hcl, the units' config, or a delete sign-in none was set up for.
func configReason(e errkind.Kinded) errkind.Reason {
	if d, ok := itself[*hcldiag.Error](e); ok {
		if inTerraceHCL(d) {
			return errkind.ReasonTerraceHCL
		}
		return ""
	}
	if call, ok := itself[*terragrunt.Error](e); ok && !configRefused(call) {
		return ""
	}
	switch e.(type) {
	case *repo.ConfigFileError, *repo.NestedConfigError, *terragrunt.PlanArgsError, *terragrunt.NarrowedDestroyError:
		return errkind.ReasonTerraceHCL
	case *terragrunt.Error, *terragrunt.ChangedUnitsError:
		return errkind.ReasonUnitConfig
	case *record.SignInMissingError:
		return errkind.ReasonSigninMissing
	}
	return ""
}

// inTerraceHCL reports whether every error of e is in a terrace.hcl.
func inTerraceHCL(e *hcldiag.Error) bool {
	for _, d := range e.Diagnostics.Errs() {
		diag, ok := errors.AsType[*hcl.Diagnostic](d)
		if !ok || diag.Subject == nil || filepath.Base(diag.Subject.Filename) != repo.ConfigFile {
			return false
		}
	}
	return true
}

// refusedBeforeStart reports whether err refuses a run before it starts, or
// a list before it reads anything, as a start's checks do.
func refusedBeforeStart(err error) bool {
	_, start := errors.AsType[*startError](err)
	_, list := errors.AsType[*lists.RefusedError](err)
	return start || list
}

// endStatus is the exit status of a command that returns a run at st, as
// wait does: waiting for a person, or ended, as it ended. A run that's under
// way, or a plan whose offer stands, needs no one to go on (9.2.7).
func endStatus(st record.RunState) int {
	switch st.State {
	case seam.StateWaiting, seam.StateSigningIn:
		return statusWaiting
	case seam.StateFailed:
		return statusFailed
	case seam.StateExpired:
		if st.Verb == config.VerbPlan && !st.OfferTaken {
			return statusOK
		}
		return statusNotApplied
	case seam.StateRejected, seam.StateCancelled:
		return statusNotApplied
	case seam.StatePlanning, seam.StatePlanned, seam.StateApplying, seam.StateDestroying, seam.StateCancelling,
		seam.StateDone:
	}
	return statusOK
}

// statusError ends a command that has printed its result with an exit
// status other than 0. Execute shows nothing of it.
type statusError struct {
	status int
}

func (e *statusError) Error() string { return fmt.Sprintf("exit status %d", e.status) }

// exit is nil for statusOK, and else a *statusError of status.
func exit(status int) error {
	if status == statusOK {
		return nil
	}
	return &statusError{status: status}
}

// signalledError is a command's error once SIGTERM or SIGHUP ended its
// work, or Ctrl-C read as a key did, which exits as an interrupt does.
type signalledError struct {
	err error
}

func (e *signalledError) Error() string { return e.err.Error() }
func (e *signalledError) Unwrap() error { return e.err }

// interruptedError is the error of a command that exits as interrupted,
// as Execute shows it.
type interruptedError struct {
	err error
}

func (e *interruptedError) Error() string { return e.err.Error() }
func (e *interruptedError) Unwrap() error { return e.err }

// startError is a run's start refused or failed, with the command line that
// asked for it, which a refusal's next steps run again in part.
type startError struct {
	err error
	in  start.Input
}

func (e *startError) Error() string { return e.err.Error() }
func (e *startError) Unwrap() error { return e.err }

// stepsError is an error with the next steps that get past it.
type stepsError struct {
	err  error
	next []stepJSON
}

func (e *stepsError) Error() string { return e.err.Error() }
func (e *stepsError) Unwrap() error { return e.err }

// repoError is an error of a command run in a repo, whose words, the
// targets of next steps among them, are written from the folder it ran in
// (2.1.3).
type repoError struct {
	err  error
	repo runs.Repo
}

func (e *repoError) Error() string { return e.err.Error() }
func (e *repoError) Unwrap() error { return e.err }

// within is err of a command run in r, nil where err is.
func within(r runs.Repo, err error) error {
	if err == nil {
		return nil
	}
	return &repoError{err: err, repo: r}
}

// repoOf is the repo the command that ended with err ran in, the zero Repo,
// which writes targets from the root, where it opened none.
func repoOf(err error) runs.Repo {
	if e, ok := errors.AsType[*repoError](err); ok {
		return e.repo
	}
	return runs.Repo{}
}

// runIn is the run err names: the run in the way, one with nothing to
// approve, one nothing can approve, or one that started but couldn't be
// followed. A run whose process never started is left out: its record
// says what it was about to do, not what it's doing.
func runIn(err error) (record.RunState, bool) {
	if e, ok := errors.AsType[*record.OverlapError](err); ok {
		return e.Run, true
	}
	if e, ok := errors.AsType[*record.NotWaitingError](err); ok {
		return e.Run, true
	}
	if e, ok := errors.AsType[*record.SignInMissingError](err); ok {
		return e.Run, true
	}
	if e, ok := errors.AsType[*launch.RunError](err); ok && e.Started {
		return e.Run, true
	}
	return record.RunState{}, false
}

// Shower is the one renderer of the error a command ends with: in text on
// Stderr, "terrace: <lead>", its detail and its next steps, or, for a
// command run with --json, as its error document on the command's stdout
// (3.4.16).
type Shower struct {
	Stderr io.Writer
	// Zone is the zone the times of the run in the way are given in.
	Zone *time.Location
	// Home is the home folder, which ~ names in paths; empty writes them
	// whole.
	Home string
	// Palette is what the detail's faint is drawn in: ink.None where
	// Stderr shows no colour.
	Palette ink.Palette
	// Profiles reads the AWS config, for the login command a held click in
	// the run in the way gives; nil gives none.
	Profiles Profiles
}

// ShowError is a Shower to w, in the local zone, reading profiles, with
// the home folder and the colour w shows as getenv says: its detail faint
// where w is a terminal, or FORCE_COLOR asks for colour, and neither
// NO_COLOR, FORCE_COLOR=0 nor a dumb terminal turns it off.
func ShowError(w io.Writer, getenv func(string) string, profiles Profiles) Shower {
	f, ok := w.(*os.File)
	depth := ink.DepthOf(getenv, ok && terminal.IsTerminal(f))
	if getenv("TERM") == "dumb" {
		depth = ink.DepthNone
	}
	return Shower{Stderr: w, Zone: time.Local, Home: getenv("HOME"), Palette: ink.Palette{Depth: depth}, Profiles: profiles}
}

// voice is what s words an error that ended a command in r with.
func (s Shower) voice(r runs.Repo) voice {
	return voice{zone: s.Zone, home: s.Home, root: r.Root}
}

// Text shows err in text: its lead, then its detail, each line indented
// and faint, then its next steps.
func (s Shower) Text(err error) {
	r := repoOf(err)
	words := explain(err, s.voice(r))
	// A failed write to stderr has nowhere left to go.
	_, _ = fmt.Fprintf(s.Stderr, "terrace: %s\n", words.lead)
	for _, d := range words.detail {
		_, _ = fmt.Fprintln(s.Stderr, s.detailLine(d))
	}
	_ = writeNext(s.Stderr, next(err, r))
}

// detailLine is d, a line of an error's detail, as text shows it:
// indented, and faint where the palette draws it.
func (s Shower) detailLine(d string) string {
	if d == "" {
		return ""
	}
	return s.Palette.SGR(ink.Faint) + indented(d) + s.Palette.Reset()
}

// writeNext writes steps to w as plain text's next, nothing where there
// are none.
func writeNext(w io.Writer, steps []stepJSON) error {
	if len(steps) == 0 {
		return nil
	}
	if _, err := fmt.Fprint(w, "\nnext\n"); err != nil {
		return err
	}
	for _, st := range steps {
		if _, err := fmt.Fprintf(w, "  %s\n    %s\n", st.Lead, st.Command); err != nil {
			return err
		}
	}
	return nil
}

// JSON shows err as its error document on w (3.4.1). Where the run in it
// can't be written, the document goes without it; where nothing can be
// written, err goes to Stderr in text, and the write's error after it.
func (s Shower) JSON(ctx context.Context, w io.Writer, err error) {
	r := repoOf(err)
	kind := kindOf(err)
	words := explain(err, s.voice(r))
	doc := errorJSON{Error: errorBody{
		Kind: kind, Reason: reasonOf(err, kind), Message: words.lead, Detail: words.detail, Next: next(err, r),
	}}
	if st, ok := runIn(err); ok {
		run := shapes{zone: s.Zone, repo: r, login: loginsFrom(ctx, s.Profiles)}.run(st)
		doc.Error.Run = &run
		if writeJSON(w, doc) == nil {
			return
		}
		doc.Error.Run = nil
	}
	if werr := writeJSON(w, doc); werr != nil {
		s.Text(err)
		_, _ = fmt.Fprintf(s.Stderr, "terrace: and its error document couldn't be written: %v\n", werr)
	}
}
