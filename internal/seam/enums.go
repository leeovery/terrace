package seam

import (
	"errors"
	"fmt"
	"slices"
)

// ErrUnknownValue is returned, wrapped, for a string that names no member of
// one of the seam's vocabularies.
var ErrUnknownValue = errors.New("unknown value")

// ErrUnknownType is returned, wrapped, for an event of a type this terrace
// doesn't know. It wraps ErrUnknownValue.
var ErrUnknownType = fmt.Errorf("event type: %w", ErrUnknownValue)

// parse reads s as a member of E, refusing a string that names none.
func parse[E ~string](s string, members []E) (E, error) {
	if e := E(s); slices.Contains(members, e) {
		return e, nil
	}
	var unknown E
	return unknown, fmt.Errorf("%T %q: %w", unknown, s, ErrUnknownValue)
}

// marshal is e's stored form, refusing a value that names no member of E,
// the zero value too where it isn't one.
func marshal[E ~string](e E, members []E) ([]byte, error) {
	if !slices.Contains(members, e) {
		return nil, fmt.Errorf("%T %q: %w", e, e, ErrUnknownValue)
	}
	return []byte(e), nil
}

// unmarshal decodes b into p as a member of E, refusing a string that names
// none.
func unmarshal[E ~string](p *E, b []byte, members []E) error {
	e, err := parse(string(b), members)
	if err != nil {
		return err
	}
	*p = e
	return nil
}

// State is where a run is in its life (3.4.4).
type State string

// The states a run moves through: planned is a plan whose offer stands,
// waiting waits for the click, and signing_in for the delete sign-in.
const (
	StatePlanning   State = "planning"
	StatePlanned    State = "planned"
	StateWaiting    State = "waiting"
	StateSigningIn  State = "signing_in"
	StateApplying   State = "applying"
	StateDestroying State = "destroying"
	StateCancelling State = "cancelling"
	StateDone       State = "done"
	StateFailed     State = "failed"
	StateCancelled  State = "cancelled"
	StateRejected   State = "rejected"
	StateExpired    State = "expired"
)

// States are the states, live ones first.
func States() []State {
	return []State{
		StatePlanning, StatePlanned, StateWaiting, StateSigningIn, StateApplying, StateDestroying,
		StateCancelling, StateDone, StateFailed, StateCancelled, StateRejected, StateExpired,
	}
}

// ParseState reads a state from its stored form.
func ParseState(s string) (State, error) { return parse(s, States()) }

// UnmarshalText decodes a state, refusing a string that names none.
func (s *State) UnmarshalText(b []byte) error { return unmarshal(s, b, States()) }

// MarshalText encodes a state, refusing a value that names none.
func (s State) MarshalText() ([]byte, error) { return marshal(s, States()) }

// Ended reports whether a run in s has ended (4.9.1). The unknown state
// reads as not ended.
func (s State) Ended() bool {
	switch s {
	case StateDone, StateFailed, StateCancelled, StateRejected, StateExpired:
		return true
	case StatePlanning, StatePlanned, StateWaiting, StateSigningIn, StateApplying, StateDestroying,
		StateCancelling:
		return false
	}
	return false
}

// Asking reports whether a run in s waits on a person's answer: the click, the
// sign-in, or a plan's offer.
func (s State) Asking() bool {
	switch s {
	case StatePlanned, StateWaiting, StateSigningIn:
		return true
	case StatePlanning, StateApplying, StateDestroying, StateCancelling, StateDone, StateFailed,
		StateCancelled, StateRejected, StateExpired:
		return false
	}
	return false
}

// Changing reports whether a run in s that holds its units is changing them,
// which refuses a plan of them (4.2.4). A cancelling run is changing them
// where it was when the cancel landed, which s alone doesn't say.
func (s State) Changing() bool {
	switch s {
	case StateApplying, StateDestroying:
		return true
	case StatePlanning, StatePlanned, StateWaiting, StateSigningIn, StateCancelling, StateDone,
		StateFailed, StateCancelled, StateRejected, StateExpired:
		return false
	}
	return false
}

// Phase is the part of a run a unit is in.
type Phase string

// The phases: planning a unit, and applying it.
const (
	PhasePlan  Phase = "plan"
	PhaseApply Phase = "apply"
)

// Phases are the phases, in a run's order.
func Phases() []Phase { return []Phase{PhasePlan, PhaseApply} }

// ParsePhase reads a phase from its stored form.
func ParsePhase(s string) (Phase, error) { return parse(s, Phases()) }

// UnmarshalText decodes a phase, refusing a string that names none.
func (p *Phase) UnmarshalText(b []byte) error { return unmarshal(p, b, Phases()) }

// MarshalText encodes a phase, refusing a value that names none.
func (p Phase) MarshalText() ([]byte, error) { return marshal(p, Phases()) }

// Need is the approval a round needs (5.1).
type Need string

// The approvals a round can need.
const (
	NeedNone           Need = "none"
	NeedClick          Need = "click"
	NeedClickAndSignin Need = "click_and_signin"
)

// Needs are the approvals, least first.
func Needs() []Need { return []Need{NeedNone, NeedClick, NeedClickAndSignin} }

// ParseNeed reads a need from its stored form.
func ParseNeed(s string) (Need, error) { return parse(s, Needs()) }

// UnmarshalText decodes a need, refusing a string that names none.
func (n *Need) UnmarshalText(b []byte) error { return unmarshal(n, b, Needs()) }

// MarshalText encodes a need, refusing a value that names none.
func (n Need) MarshalText() ([]byte, error) { return marshal(n, Needs()) }

// By is who started a run or gave an answer (4.1.7).
type By string

// Who: the agent, or the person at the terminal.
const (
	ByAgent By = "agent"
	ByYou   By = "you"
)

// Bys are who can start a run or answer one.
func Bys() []By { return []By{ByAgent, ByYou} }

// ParseBy reads who from its stored form.
func ParseBy(s string) (By, error) { return parse(s, Bys()) }

// UnmarshalText decodes who, refusing a string that names neither.
func (b *By) UnmarshalText(text []byte) error { return unmarshal(b, text, Bys()) }

// MarshalText encodes who, refusing a value that names none.
func (b By) MarshalText() ([]byte, error) { return marshal(b, Bys()) }

// Via is where an answer came from (10.2.3).
type Via string

// Where an answer comes from: a run's view or watch in a terminal, the
// approve command, Claude Code's prompt, or, for a cancel, the cancel
// command.
const (
	ViaTerminal Via = "terminal"
	ViaApprove  Via = "approve"
	ViaPrompt   Via = "claude_code_prompt"
	ViaCancel   Via = "cancel"
)

// Vias are where an answer can come from.
func Vias() []Via { return []Via{ViaTerminal, ViaApprove, ViaPrompt, ViaCancel} }

// ParseVia reads where an answer came from, from its stored form.
func ParseVia(s string) (Via, error) { return parse(s, Vias()) }

// UnmarshalText decodes where an answer came from, refusing a string that
// names nowhere it can.
func (v *Via) UnmarshalText(b []byte) error { return unmarshal(v, b, Vias()) }

// MarshalText encodes where an answer came from, refusing a value that names none.
func (v Via) MarshalText() ([]byte, error) { return marshal(v, Vias()) }

// Answer is how a run's question was answered (4.4.3).
type Answer string

// The answers a question takes.
const (
	AnswerApproved Answer = "approved"
	AnswerRejected Answer = "rejected"
	AnswerExpired  Answer = "expired"
)

// Answers are the answers a question takes.
func Answers() []Answer { return []Answer{AnswerApproved, AnswerRejected, AnswerExpired} }

// ParseAnswer reads an answer from its stored form.
func ParseAnswer(s string) (Answer, error) { return parse(s, Answers()) }

// UnmarshalText decodes an answer, refusing a string that names none.
func (a *Answer) UnmarshalText(b []byte) error { return unmarshal(a, b, Answers()) }

// MarshalText encodes an answer, refusing a value that names none.
func (a Answer) MarshalText() ([]byte, error) { return marshal(a, Answers()) }

// ChangeKind is what a change does to a resource (3.4.9).
type ChangeKind string

// The kinds of change, in the order counts read: forget removes a resource
// from state without destroying it.
const (
	ChangeKindAdd     ChangeKind = "add"
	ChangeKindChange  ChangeKind = "change"
	ChangeKindReplace ChangeKind = "replace"
	ChangeKindDestroy ChangeKind = "destroy"
	ChangeKindImport  ChangeKind = "import"
	ChangeKindMove    ChangeKind = "move"
	ChangeKindForget  ChangeKind = "forget"
)

// ChangeKinds are the kinds of change, in the order counts read.
func ChangeKinds() []ChangeKind {
	return []ChangeKind{
		ChangeKindAdd, ChangeKindChange, ChangeKindReplace, ChangeKindDestroy, ChangeKindImport,
		ChangeKindMove, ChangeKindForget,
	}
}

// ParseChangeKind reads a kind of change from its stored form.
func ParseChangeKind(s string) (ChangeKind, error) { return parse(s, ChangeKinds()) }

// UnmarshalText decodes a kind of change, refusing a string that names none.
func (k *ChangeKind) UnmarshalText(b []byte) error { return unmarshal(k, b, ChangeKinds()) }

// MarshalText encodes a kind of change, refusing a value that names none.
func (k ChangeKind) MarshalText() ([]byte, error) { return marshal(k, ChangeKinds()) }

// Deletes reports whether a change of kind k deletes the resource, which puts
// it in destroyed or replaced (7.2.3).
func (k ChangeKind) Deletes() bool {
	switch k {
	case ChangeKindReplace, ChangeKindDestroy:
		return true
	case ChangeKindAdd, ChangeKindChange, ChangeKindImport, ChangeKindMove, ChangeKindForget:
		return false
	}
	return false
}

// AttributeWhy is why an attribute is named in a change.
type AttributeWhy string

// The reasons: its change forces the resource's replacement, or it changed
// outside OpenTofu and the apply puts it back.
const (
	AttributeWhyForcesReplacement AttributeWhy = "forces_replacement"
	AttributeWhyDrift             AttributeWhy = "drift"
)

// AttributeWhys are the reasons an attribute is named.
func AttributeWhys() []AttributeWhy {
	return []AttributeWhy{AttributeWhyForcesReplacement, AttributeWhyDrift}
}

// ParseAttributeWhy reads a reason from its stored form.
func ParseAttributeWhy(s string) (AttributeWhy, error) { return parse(s, AttributeWhys()) }

// UnmarshalText decodes a reason, refusing a string that names none.
func (w *AttributeWhy) UnmarshalText(b []byte) error { return unmarshal(w, b, AttributeWhys()) }

// MarshalText encodes a reason, refusing a value that names none.
func (w AttributeWhy) MarshalText() ([]byte, error) { return marshal(w, AttributeWhys()) }

// ActionReason is OpenTofu's reason for a resource's action, in its own words
// (replace_because_cannot_update). It isn't refused when unknown: OpenTofu
// adds reasons, and only the renderer reads them.
type ActionReason string

// FlagLevel is how serious a flag is (7.3).
type FlagLevel string

// The levels of flag, most serious first but for error, which stands apart.
const (
	FlagLevelRed   FlagLevel = "red"
	FlagLevelAmber FlagLevel = "amber"
	FlagLevelNote  FlagLevel = "note"
	FlagLevelError FlagLevel = "error"
)

// FlagLevels are the levels of flag.
func FlagLevels() []FlagLevel {
	return []FlagLevel{FlagLevelRed, FlagLevelAmber, FlagLevelNote, FlagLevelError}
}

// ParseFlagLevel reads a flag's level from its stored form.
func ParseFlagLevel(s string) (FlagLevel, error) { return parse(s, FlagLevels()) }

// UnmarshalText decodes a flag's level, refusing a string that names none.
func (l *FlagLevel) UnmarshalText(b []byte) error { return unmarshal(l, b, FlagLevels()) }

// MarshalText encodes a flag's level, refusing a value that names none.
func (l FlagLevel) MarshalText() ([]byte, error) { return marshal(l, FlagLevels()) }

// FlagKind is what a flag is about (7.3).
type FlagKind string

// The kinds of flag. A destroy flag with a count folds that many destroys
// into one (7.3.6). A mocked unit was planned against mock outputs from
// outside the run, and never applies in it.
const (
	FlagKindReplace   FlagKind = "replace"
	FlagKindDestroy   FlagKind = "destroy"
	FlagKindImport    FlagKind = "import"
	FlagKindDrift     FlagKind = "drift"
	FlagKindMove      FlagKind = "move"
	FlagKindForget    FlagKind = "forget"
	FlagKindNextRound FlagKind = "next_round"
	FlagKindMocked    FlagKind = "mocked"
	FlagKindError     FlagKind = "error"
)

// FlagKinds are the kinds of flag.
func FlagKinds() []FlagKind {
	return []FlagKind{
		FlagKindReplace, FlagKindDestroy, FlagKindImport, FlagKindDrift, FlagKindMove,
		FlagKindForget, FlagKindNextRound, FlagKindMocked, FlagKindError,
	}
}

// ParseFlagKind reads a flag's kind from its stored form.
func ParseFlagKind(s string) (FlagKind, error) { return parse(s, FlagKinds()) }

// UnmarshalText decodes a flag's kind, refusing a string that names none.
func (k *FlagKind) UnmarshalText(b []byte) error { return unmarshal(k, b, FlagKinds()) }

// MarshalText encodes a flag's kind, refusing a value that names none.
func (k FlagKind) MarshalText() ([]byte, error) { return marshal(k, FlagKinds()) }

// WaitReason is why a unit waits for the next round.
type WaitReason string

// The reasons a unit waits: it was planned against mock outputs (4.3.5), a
// dependency's apply changes an output (4.3.6), a dependency waits itself
// (4.3.8), or OpenTofu refused its plan as stale (4.5.3).
const (
	WaitReasonMockOutputs  WaitReason = "mock_outputs"
	WaitReasonOutputChange WaitReason = "output_change"
	WaitReasonDependency   WaitReason = "dependency_waits"
	WaitReasonStale        WaitReason = "stale"
)

// WaitReasons are the reasons a unit waits.
func WaitReasons() []WaitReason {
	return []WaitReason{WaitReasonMockOutputs, WaitReasonOutputChange, WaitReasonDependency, WaitReasonStale}
}

// ParseWaitReason reads a reason from its stored form.
func ParseWaitReason(s string) (WaitReason, error) { return parse(s, WaitReasons()) }

// UnmarshalText decodes a reason, refusing a string that names none.
func (r *WaitReason) UnmarshalText(b []byte) error { return unmarshal(r, b, WaitReasons()) }

// MarshalText encodes a reason, refusing a value that names none.
func (r WaitReason) MarshalText() ([]byte, error) { return marshal(r, WaitReasons()) }

// Outcome is how a unit's part in a run ended (3.4.10).
type Outcome string

// The outcomes: a unit skipped needs a unit that failed; one not reached is
// in a round the run never reached; one cancelled hadn't started when the
// run was cancelled; one unknown was in a run killed before it could say
// how the unit ended, which may have changed it.
const (
	OutcomeApplied    Outcome = "applied"
	OutcomeFailed     Outcome = "failed"
	OutcomeSkipped    Outcome = "skipped"
	OutcomeNotReached Outcome = "not_reached"
	OutcomeCancelled  Outcome = "cancelled"
	OutcomeUnknown    Outcome = "unknown"
)

// Outcomes are the outcomes a unit can have.
func Outcomes() []Outcome {
	return []Outcome{OutcomeApplied, OutcomeFailed, OutcomeSkipped, OutcomeNotReached, OutcomeCancelled, OutcomeUnknown}
}

// ParseOutcome reads an outcome from its stored form.
func ParseOutcome(s string) (Outcome, error) { return parse(s, Outcomes()) }

// UnmarshalText decodes an outcome, refusing a string that names none.
func (o *Outcome) UnmarshalText(b []byte) error { return unmarshal(o, b, Outcomes()) }

// MarshalText encodes an outcome, refusing a value that names none.
func (o Outcome) MarshalText() ([]byte, error) { return marshal(o, Outcomes()) }

// UnknownWhy is why a unit's outcome is unknown, where terrace knows.
type UnknownWhy string

// The reasons a unit reads unknown: its run's Terragrunt was killed once
// terrace's grace was over, with no chance to say how it ended (4.8.11).
const (
	UnknownWhyKilled UnknownWhy = "killed"
)

// UnknownWhys are the reasons a unit reads unknown.
func UnknownWhys() []UnknownWhy { return []UnknownWhy{UnknownWhyKilled} }

// ParseUnknownWhy reads a reason from its stored form.
func ParseUnknownWhy(s string) (UnknownWhy, error) { return parse(s, UnknownWhys()) }

// UnmarshalText decodes a reason, refusing a string that names none.
func (w *UnknownWhy) UnmarshalText(b []byte) error { return unmarshal(w, b, UnknownWhys()) }

// MarshalText encodes a reason, refusing a value that names none.
func (w UnknownWhy) MarshalText() ([]byte, error) { return marshal(w, UnknownWhys()) }

// StepKind is what a next step is for; the renderer words its lead from it
// and how the run ended.
type StepKind string

// The kinds of next step: the run's summary and changes, its whole log,
// following it, running its verb again with its own target and flags, and
// planning its target again.
const (
	StepKindShow  StepKind = "show"
	StepKindLog   StepKind = "log"
	StepKindWatch StepKind = "watch"
	StepKindAgain StepKind = "again"
	StepKindPlan  StepKind = "plan"
)

// StepKinds are the kinds of next step.
func StepKinds() []StepKind {
	return []StepKind{StepKindShow, StepKindLog, StepKindWatch, StepKindAgain, StepKindPlan}
}

// ParseStepKind reads a kind of step from its stored form.
func ParseStepKind(s string) (StepKind, error) { return parse(s, StepKinds()) }

// UnmarshalText decodes a kind of step, refusing a string that names none.
func (k *StepKind) UnmarshalText(b []byte) error { return unmarshal(k, b, StepKinds()) }

// MarshalText encodes a kind of step, refusing a value that names none.
func (k StepKind) MarshalText() ([]byte, error) { return marshal(k, StepKinds()) }
