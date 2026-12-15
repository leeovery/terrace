package record

import (
	"errors"
	"fmt"
	"io/fs"
	"syscall"
	"time"

	"github.com/leeovery/terrace/internal/errjoin"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/seam"
)

// NotFoundError is a code no kept run has.
type NotFoundError struct {
	Code seam.Code
}

func (e *NotFoundError) Error() string { return fmt.Sprintf("there's no run %q", e.Code) }

// KeptFor is how long a run is kept after it starts, which a code older
// than that no longer finds.
func (e *NotFoundError) KeptFor() time.Duration { return retention }

// Kind is errkind.KindNotFound.
func (e *NotFoundError) Kind() errkind.Kind { return errkind.KindNotFound }

// StateFolderError refuses a state folder, or a folder of the records in
// it, on a filesystem they can't live on: one that isn't a local disk,
// where a lock can't be trusted, or one that ignores ownership, where its
// files can't be kept the user's alone. XDG_STATE_HOME names one they can.
type StateFolderError struct {
	Dir string
	// FileSystem is the filesystem it's on, as the system names it.
	FileSystem string
	// IgnoresOwnership is whether it's a local disk that ignores ownership,
	// mounted noowners; false is one that isn't a local disk.
	IgnoresOwnership bool
}

func (e *StateFolderError) Error() string {
	if e.IgnoresOwnership {
		return fmt.Sprintf("%s is on a %s volume that ignores ownership, so its files can't be kept yours alone: "+
			"set XDG_STATE_HOME to a folder on a local disk that keeps it", e.Dir, e.FileSystem)
	}
	return fmt.Sprintf("%s is on %s, not a local disk: set XDG_STATE_HOME to a folder on a local disk", e.Dir, e.FileSystem)
}

// Kind is errkind.KindConfig.
func (e *StateFolderError) Kind() errkind.Kind { return errkind.KindConfig }

// OverlapError refuses a run, or the taking of a plan's offer, in the way of
// another run (4.2.2): Run is that run, as it stands.
type OverlapError struct {
	Run RunState
}

func (e *OverlapError) Error() string {
	if e.Run.State == "" {
		return fmt.Sprintf("run %s may hold these units, as %v", e.Run.Code, e.Run.Unreadable)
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

// SignInMissingError refuses an approval of a question that needs the
// delete sign-in where it wasn't set up as the run started: the AWS config
// didn't make the profile the tier names one, or, in a record from before
// 0.4.0, the tier named none. Nothing can approve the run, which waits
// until it's rejected, cancelled or expires (5.1.6). Run is the run as it
// stands.
type SignInMissingError struct {
	Run RunState
}

func (e *SignInMissingError) Error() string {
	return fmt.Sprintf("run %s needs the delete sign-in, which wasn't set up when it started", e.Run.Code)
}

// Kind is errkind.KindConfig: setting the sign-in up, then planning again,
// is what lets the change be approved.
func (e *SignInMissingError) Kind() errkind.Kind { return errkind.KindConfig }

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

// RecordedError is an event recorded, whose aftermath failed: putting it on
// disk, saving the run's checkpoint, or deleting the plan files it made
// needless. The event took, and every reader sees it: Entry is it, and Run
// the state it left. Err is what failed.
type RecordedError struct {
	Entry seam.Entry
	Run   RunState
	Err   error
}

func (e *RecordedError) Error() string {
	return fmt.Sprintf("run %s recorded %s, then: %v", e.Run.Code, e.Entry.Event.Type(), e.Err)
}

func (e *RecordedError) Unwrap() error { return e.Err }

// UnreadableError is a run whose record this terrace can't read: one holding
// a line it doesn't know, most likely a later terrace's, or one whose files
// the system won't give it, as where they're closed to this user. It can't
// be answered, cancelled or written to here. Dir is the run's folder.
type UnreadableError struct {
	Code seam.Code
	Dir  string
	Err  error
}

func (e *UnreadableError) Error() string {
	if e.Denied() {
		return fmt.Sprintf("run %s's record in %s can't be read, and may belong to another user, "+
			"such as a run started with sudo: %v", e.Code, e.Dir, e.Err)
	}
	return fmt.Sprintf("run %s's record in %s can't be read: %v", e.Code, e.Dir, e.Err)
}

// Denied reports whether the record is closed to this user, as another
// user's run is, such as one started with sudo.
func (e *UnreadableError) Denied() bool { return errors.Is(e.Err, fs.ErrPermission) }

func (e *UnreadableError) Unwrap() error { return e.Err }

// Kind is errkind.KindVersion where the record holds what this terrace
// doesn't know, most likely a later terrace's writing, and
// errkind.KindState where the state folder failed, the record's files
// closed to this user included.
func (e *UnreadableError) Kind() errkind.Kind {
	if errors.Is(e.Err, errUnreadLine) || errors.Is(e.Err, ErrNoStart) {
		return errkind.KindVersion
	}
	return errkind.KindState
}

// StateError is terrace's own state folder failing: a file or folder the
// system won't let it make, open, read, write, rename or sync, as where
// it's closed to this user or the disk is full; or the system refusing
// what terrace asks of a run's tools, as their interrupt.
type StateError struct {
	Err error
}

func (e *StateError) Error() string { return e.Err.Error() }

func (e *StateError) Unwrap() error { return e.Err }

// Kind is errkind.KindState.
func (e *StateError) Kind() errkind.Kind { return errkind.KindState }

// stateFailed is err as a *StateError where it's the state folder failing,
// and as it is where it isn't, or already knows its kind.
func stateFailed(err error) error {
	if _, kinded := errkind.Of(err); kinded || !systemFailed(err) {
		return err
	}
	return &StateError{Err: err}
}

// systemFailed reports whether err holds a system call's failure, which the
// os package wraps in the error of the file operation that made it.
func systemFailed(err error) bool {
	_, ok := errors.AsType[syscall.Errno](err)
	return ok
}

// ErrAgentReject refuses a reject from the agent: only a person rejects, and
// the agent cancels instead (5.2.4).
var ErrAgentReject error = agentRejectError{}

type agentRejectError struct{}

func (agentRejectError) Error() string { return "only a person rejects; the agent can cancel" }

// Kind is errkind.KindUsage.
func (agentRejectError) Kind() errkind.Kind { return errkind.KindUsage }

// ErrNoStart is a run's Unreadable where its record holds no start this
// terrace knows: a start under way or one that died half made, or a later
// terrace's.
var ErrNoStart = errors.New("its record holds no start this terrace knows")

// errUnreadLine marks a line the state folds from that this terrace can't
// read, most likely a later terrace's.
var errUnreadLine = errors.New("a line this terrace can't read")

// ErrNotKept is returned, wrapped, for a file a run's record doesn't keep:
// a plan's JSON, its facts or its log.
var ErrNotKept = errors.New("not kept")

// isNotFound reports whether err says no kept run has the code.
func isNotFound(err error) bool {
	_, ok := errors.AsType[*NotFoundError](err)
	return ok
}

// recorded reports whether err comes after its event was recorded.
func recorded(err error) bool {
	_, ok := errors.AsType[*RecordedError](err)
	return ok
}

// Apart takes err, what Append or Write gave beside no entry, apart: met,
// the refusal or failure the event met, and recorded, the events recorded
// before it, as an expiry, whose aftermath failed, which the record joins
// beside it. Each is a *StateError only where it holds the state folder's
// failing, so a refusal alone keeps its own kind. Where err holds no event
// recorded it's met whole, and where it holds nothing else met is nil.
func Apart(err error) (met, recorded error) {
	met, recorded = apart(err)
	if recorded == nil {
		return err, nil
	}
	return stateFailed(met), stateFailed(recorded)
}

// apart is err's events recorded, and the rest, through the joins and the
// *StateErrors the record holds them in.
func apart(err error) (rest, recorded error) {
	if joined, ok := errjoin.Split(err); ok {
		var rests, recs []error
		for _, b := range joined {
			r, rec := apart(b)
			rests, recs = append(rests, r), append(recs, rec)
		}
		return errors.Join(rests...), errors.Join(recs...)
	}
	switch e := err.(type) { //nolint:errorlint // apart takes the record's own wrappers off, a wrapper at a time
	case *RecordedError:
		return nil, e
	case *StateError:
		return apart(e.Err)
	}
	return err, nil
}
