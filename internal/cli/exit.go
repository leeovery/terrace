package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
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
// as has a read of outputs that failed once its checks passed.
// What this terrace can't read is a refusal before a start (3.5.4) where a
// start meets it, or approve, which a later terrace has; anywhere else it's
// a failure to read it (3.5.2).
func statusOf(ctx context.Context, err error) int {
	if s, ok := errors.AsType[*statusError](err); ok {
		return s.status
	}
	if _, ok := errors.AsType[*signalledError](err); ok || ctx.Err() != nil {
		return statusInterrupted
	}
	if _, ok := errors.AsType[*launch.RunError](err); ok {
		return statusFailed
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
	case errkind.KindNotWaiting, errkind.KindState:
	}
	return statusFailed
}

// refusedBeforeStart reports whether err refuses a run before it starts, a
// list before it reads anything, as a start's checks do, or approve, which
// doesn't start one.
func refusedBeforeStart(err error) bool {
	_, start := errors.AsType[*startError](err)
	_, list := errors.AsType[*lists.RefusedError](err)
	_, approve := errors.AsType[notBuiltError](err)
	return start || list || approve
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

// signalledError is a list's error once SIGTERM or SIGHUP ended it, which
// exits as an interrupt does.
type signalledError struct {
	err error
}

func (e *signalledError) Error() string { return e.err.Error() }
func (e *signalledError) Unwrap() error { return e.err }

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

// notBuiltError refuses approve with no terminal, the agent's, which this
// terrace doesn't have yet: it comes in M3 (13.2.4). It's a version
// refusal, as a later terrace approves.
type notBuiltError struct{}

func (notBuiltError) Error() string {
	return "approve with no terminal isn't built yet: nothing is approved; run it in a terminal to answer the run's question there"
}

// Kind is errkind.KindVersion.
func (notBuiltError) Kind() errkind.Kind { return errkind.KindVersion }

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

// runIn is the run err names: the run in the way, or one recorded before
// its launch failed.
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
	if e, ok := errors.AsType[*launch.RunError](err); ok {
		return e.Run, true
	}
	return record.RunState{}, false
}

// Shower is the one renderer of the error a command ends with: in text on
// Stderr, "terrace: <message>" and its next steps, or, for a command run
// with --json, as its error document on the command's stdout (3.4.16).
type Shower struct {
	Stderr io.Writer
	// Zone is the zone the times of the run in the way are given in.
	Zone *time.Location
	// Profiles reads the AWS config, for the login command a held click in
	// the run in the way gives; nil gives none.
	Profiles Profiles
}

// ShowError is a Shower to w, in the local zone, reading profiles.
func ShowError(w io.Writer, profiles Profiles) Shower {
	return Shower{Stderr: w, Zone: time.Local, Profiles: profiles}
}

// Text shows err in text.
func (s Shower) Text(err error) {
	// A failed write to stderr has nowhere left to go.
	_, _ = fmt.Fprintf(s.Stderr, "terrace: %s\n", message(err, s.Zone))
	steps := next(err, repoOf(err))
	if len(steps) == 0 {
		return
	}
	_, _ = fmt.Fprint(s.Stderr, "\nnext\n")
	for _, st := range steps {
		_, _ = fmt.Fprintf(s.Stderr, "  %s\n    %s\n", st.Lead, st.Command)
	}
}

// JSON shows err as its error document on w (3.4.1). Where the run in it
// can't be written, the document goes without it; where nothing can be
// written, err goes to Stderr in text, and the write's error after it.
func (s Shower) JSON(ctx context.Context, w io.Writer, err error) {
	r := repoOf(err)
	kind, _ := errkind.Of(err)
	doc := errorJSON{Error: errorBody{Kind: kind, Message: message(err, s.Zone), Next: next(err, r)}}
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
