package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/record"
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
// nil: interrupted where ctx ended, and else by err's kind.
func statusOf(ctx context.Context, err error) int {
	if s, ok := errors.AsType[*statusError](err); ok {
		return s.status
	}
	if ctx.Err() != nil {
		return statusInterrupted
	}
	kind, _ := errkind.Of(err)
	switch kind {
	case errkind.KindUsage, errkind.KindNotFound:
		return statusUsage
	case errkind.KindConfig, errkind.KindNoRepo, errkind.KindNoUnits, errkind.KindNever, errkind.KindProfiles,
		errkind.KindOverlap, errkind.KindSignedOut, errkind.KindAccountMismatch, errkind.KindNoAccount,
		errkind.KindVersion:
		return statusRefused
	case errkind.KindNotWaiting, errkind.KindState:
	}
	return statusFailed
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
	case seam.StateRejected, seam.StateCancelled, seam.StateExpired:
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

// setupError refuses approve run with no terminal in a repo whose Claude
// Code settings lack terrace's ask rule and hook (5.4.5), as every repo's do
// until terrace setup writes them.
type setupError struct{}

func (setupError) Error() string {
	return "approve with no terminal needs terrace's ask rule and hook in this repo's .claude/settings.json, " +
		"so Claude Code asks the user first; nothing is approved"
}

// Kind is errkind.KindConfig.
func (setupError) Kind() errkind.Kind { return errkind.KindConfig }

// runIn is the run in the way of err, where it names one.
func runIn(err error) (record.RunState, bool) {
	if e, ok := errors.AsType[*record.OverlapError](err); ok {
		return e.Run, true
	}
	if e, ok := errors.AsType[*record.NotWaitingError](err); ok {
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
}

// ShowError is a Shower to w, in the local zone.
func ShowError(w io.Writer) Shower { return Shower{Stderr: w, Zone: time.Local} }

// Text shows err in text.
func (s Shower) Text(err error) {
	// A failed write to stderr has nowhere left to go.
	_, _ = fmt.Fprintf(s.Stderr, "terrace: %s\n", message(err, s.Zone))
	steps := next(err)
	if len(steps) == 0 {
		return
	}
	_, _ = fmt.Fprint(s.Stderr, "\nnext\n")
	for _, st := range steps {
		_, _ = fmt.Fprintf(s.Stderr, "  %s\n    %s\n", st.Lead, st.Command)
	}
}

// JSON shows err as its error document on w, falling back to text where it
// can't be written.
func (s Shower) JSON(w io.Writer, err error) {
	kind, _ := errkind.Of(err)
	doc := errorJSON{Error: errorBody{Kind: kind, Message: message(err, s.Zone), Next: next(err)}}
	if st, ok := runIn(err); ok {
		run := shapes{zone: s.Zone}.run(st)
		doc.Error.Run = &run
	}
	if werr := writeJSON(w, doc); werr != nil {
		s.Text(errors.Join(err, werr))
	}
}
