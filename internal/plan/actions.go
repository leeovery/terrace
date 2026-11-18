package plan

import (
	"errors"
	"fmt"
	"slices"

	"github.com/leeovery/terrace/internal/seam"
)

// mode is a resource's mode, in OpenTofu's words. OpenTofu owns the
// vocabulary, so a mode this terrace doesn't know is read as it comes.
type mode string

// The mode of a data source, which a plan reads but never changes.
const (
	modeData mode = "data"
)

// action is one of the actions OpenTofu plans for a resource or an output,
// in its own words. OpenTofu owns the vocabulary: an action is decoded as it
// comes, and a set of them this terrace doesn't know is refused where it's
// read, so a change is never read as less than it is.
type action string

// The actions OpenTofu 1.x writes.
const (
	actionNoOp   action = "no-op"
	actionCreate action = "create"
	actionRead   action = "read"
	actionUpdate action = "update"
	actionDelete action = "delete"
	actionForget action = "forget"
)

// ErrUnknownActions is returned, wrapped in an *UnreadableError, for a set
// of actions this terrace doesn't know, which it can't tell deletes nothing.
var ErrUnknownActions = errors.New("actions this terrace doesn't know")

// actionSet is a change's actions, as OpenTofu lists them.
type actionSet []action

func (a actionSet) is(want ...action) bool { return slices.Equal(a, want) }

// changes reports whether a set of actions does anything.
func (a actionSet) changes() bool { return !a.is(actionNoOp) }

// resourceKind is the kind of change the actions make to a managed
// resource, before its import and move are known: none for a no-op or a
// read, and an error for a set this terrace doesn't know.
func (a actionSet) resourceKind() (seam.ChangeKind, bool, error) {
	switch {
	case a.is(actionNoOp), a.is(actionRead):
		return "", false, nil
	case a.is(actionCreate):
		return seam.ChangeKindAdd, true, nil
	case a.is(actionUpdate):
		return seam.ChangeKindChange, true, nil
	case a.is(actionDelete, actionCreate), a.is(actionCreate, actionDelete):
		return seam.ChangeKindReplace, true, nil
	case a.is(actionDelete):
		return seam.ChangeKindDestroy, true, nil
	case a.is(actionForget):
		return seam.ChangeKindForget, true, nil
	}
	return "", false, fmt.Errorf("%q: %w", a, ErrUnknownActions)
}

// checkOutput refuses a set of actions an output's change can't have.
func (a actionSet) checkOutput() error {
	if a.is(actionNoOp) || a.is(actionCreate) || a.is(actionUpdate) || a.is(actionDelete) {
		return nil
	}
	return fmt.Errorf("%q: %w", a, ErrUnknownActions)
}
