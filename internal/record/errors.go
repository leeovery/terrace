package record

import (
	"fmt"

	"github.com/leeovery/terrace/internal/errkind"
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
}

func (e *OverlapError) Error() string {
	return fmt.Sprintf("run %s is %s and holds these units", e.Run.Code, e.Run.State)
}

// Kind is errkind.KindOverlap.
func (e *OverlapError) Kind() errkind.Kind { return errkind.KindOverlap }

// NotWaitingError refuses an answer to a run that doesn't wait for it
// (4.4.8, 5.4.6): Run is the run as it stands, with the answer or cancel that
// landed first and when.
type NotWaitingError struct {
	Run RunState
}

func (e *NotWaitingError) Error() string {
	return fmt.Sprintf("run %s is %s", e.Run.Code, e.Run.State)
}

// Kind is errkind.KindNotWaiting.
func (e *NotWaitingError) Kind() errkind.Kind { return errkind.KindNotWaiting }
