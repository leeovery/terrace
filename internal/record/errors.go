package record

import (
	"errors"
	"fmt"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/seam"
)

// NotFoundError is a code no kept run has.
type NotFoundError struct {
	Code string
}

func (e *NotFoundError) Error() string { return fmt.Sprintf("no kept run has code %q", e.Code) }

// Kind is errkind.KindNotFound.
func (e *NotFoundError) Kind() errkind.Kind { return errkind.KindNotFound }

// OverlapError refuses a run, or the taking of a plan's offer, in the way of
// another run (4.2.2): Run is that run, as it stands.
type OverlapError struct {
	Run RunState
	// Host is the host the run in the way is on, where it isn't this one:
	// it holds its units until it ends there, as nothing here can tell its
	// process has gone. Empty for a run on this host.
	Host string
}

func (e *OverlapError) Error() string {
	if e.Host != "" {
		return fmt.Sprintf("run %s on host %s is %s and holds these units", e.Run.Code, e.Host, e.Run.State)
	}
	return fmt.Sprintf("run %s is %s and holds these units", e.Run.Code, e.Run.State)
}

// Kind is errkind.KindOverlap.
func (e *OverlapError) Kind() errkind.Kind { return errkind.KindOverlap }

// NotWaitingError refuses an answer, a cancel or a sign-in that a run
// doesn't wait for (4.4.8, 5.4.6).
type NotWaitingError struct {
	// Run is the run as it stands: the question that waits now, if one does,
	// or the answer or cancel that ended it, and when.
	Run RunState
	// Asked is the question the answer named, zero for a cancel or a
	// sign-in.
	Asked seam.Question
	// Answered is how and when that question was answered, nil where it
	// wasn't: a question the run never asked, or one it moved on from.
	Answered *Answer
}

func (e *NotWaitingError) Error() string {
	if e.Answered != nil {
		return fmt.Sprintf("run %s is %s: question %d was %s", e.Run.Code, e.Run.State, e.Asked.Seq, e.Answered.Answered.Answer)
	}
	return fmt.Sprintf("run %s is %s", e.Run.Code, e.Run.State)
}

// Kind is errkind.KindNotWaiting.
func (e *NotWaitingError) Kind() errkind.Kind { return errkind.KindNotWaiting }

// RefusedError refuses an event a run's state doesn't take, or one only the
// method that checks it records: Start, the answers, and SignIn. Run is the
// run as it stands.
type RefusedError struct {
	Event seam.Type
	Run   RunState
}

func (e *RefusedError) Error() string {
	return fmt.Sprintf("run %s is %s: it doesn't take %s here", e.Run.Code, e.Run.State, e.Event)
}

// ErrAgentReject refuses a reject from the agent: only a person rejects, and
// the agent cancels instead (5.2.4).
var ErrAgentReject error = agentRejectError{}

type agentRejectError struct{}

func (agentRejectError) Error() string { return "only a person rejects; the agent can cancel" }

// Kind is errkind.KindUsage.
func (agentRejectError) Kind() errkind.Kind { return errkind.KindUsage }

// ErrNotKept is returned, wrapped, for a file a run's record doesn't keep:
// a plan's JSON, its facts or its log.
var ErrNotKept = errors.New("not kept")

// isNotFound reports whether err says no kept run has the code.
func isNotFound(err error) bool {
	_, ok := errors.AsType[*NotFoundError](err)
	return ok
}
