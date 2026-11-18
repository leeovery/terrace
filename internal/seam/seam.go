// Package seam is the output seam's events: the facts a run's record holds,
// which every view of the run is drawn from. The run's own terminal, watch in
// another pane, plain output, --json and the agent's wait all read the same
// events, so they say the same thing. Events carry facts as fields: counts,
// addresses, units, times, kinds and levels. The renderer owns every word.
package seam

import "time"

// Type names an event, as a run's record stores it.
type Type string

// The events, by the names the output seam gives them; CancelRequested, which
// a cancel lands as; ApplyStarted, a round's apply begun with no question
// asked, or begun once a held click is let go; and ClickHeld, a click held
// for a login.
const (
	TypeRunStarted      Type = "RunStarted"
	TypeUnitStarted     Type = "UnitStarted"
	TypeUnitOutput      Type = "UnitOutput"
	TypeUnitPlanned     Type = "UnitPlanned"
	TypeUnitApplied     Type = "UnitApplied"
	TypeUnitFailed      Type = "UnitFailed"
	TypeUnitSkipped     Type = "UnitSkipped"
	TypeUnitExcluded    Type = "UnitExcluded"
	TypeProgress        Type = "Progress"
	TypeSummary         Type = "Summary"
	TypeNoteAttached    Type = "NoteAttached"
	TypeApprovalWaiting Type = "ApprovalWaiting"
	TypeApplyStarted    Type = "ApplyStarted"
	TypeAnswered        Type = "Answered"
	TypeClickHeld       Type = "ClickHeld"
	TypeCancelRequested Type = "CancelRequested"
	TypeSignInStarted   Type = "SignInStarted"
	TypeSignedIn        Type = "SignedIn"
	TypeRoundFinished   Type = "RoundFinished"
	TypeRunFinished     Type = "RunFinished"
)

// Types are the event types.
func Types() []Type {
	return []Type{
		TypeRunStarted, TypeUnitStarted, TypeUnitOutput, TypeUnitPlanned, TypeUnitApplied,
		TypeUnitFailed, TypeUnitSkipped, TypeUnitExcluded, TypeProgress, TypeSummary,
		TypeNoteAttached, TypeApprovalWaiting, TypeApplyStarted, TypeAnswered, TypeClickHeld,
		TypeCancelRequested, TypeSignInStarted, TypeSignedIn, TypeRoundFinished, TypeRunFinished,
	}
}

// ParseType reads an event type from its stored form.
func ParseType(s string) (Type, error) { return parse(s, Types()) }

// UnmarshalText decodes an event type, refusing a string that names none.
func (t *Type) UnmarshalText(b []byte) error { return unmarshal(t, b, Types()) }

// MarshalText encodes an event type, refusing a value that names none.
func (t Type) MarshalText() ([]byte, error) { return marshal(t, Types()) }

// Event is the payload of one of a run's events: facts, never sentences.
type Event interface {
	Type() Type
}

// Entry is an event as a run's record holds it, with the time it was
// recorded. An event's own time, such as when it was answered or a note was
// attached, is its entry's.
type Entry struct {
	Time  time.Time
	Event Event
}
