package config

import (
	"errors"
	"fmt"
)

// Phase is a part of a run that runs with a profile of its own.
type Phase string

// The phases: planning, applying, and deleting with the delete sign-in's
// credentials.
const (
	PhasePlan         Phase = "plan"
	PhaseApply        Phase = "apply"
	PhaseDeleteSignin Phase = "delete_signin"
)

// ErrUnknownPhase is returned, wrapped, for a string that names no phase.
var ErrUnknownPhase = errors.New("unknown phase")

// ParsePhase reads a phase by its name, and refuses any other string.
func ParsePhase(s string) (Phase, error) {
	switch p := Phase(s); p {
	case PhasePlan, PhaseApply, PhaseDeleteSignin:
		return p, nil
	}
	return "", fmt.Errorf("%q: %w", s, ErrUnknownPhase)
}

// Phases are the phases, in the order a run reaches them.
func Phases() []Phase { return []Phase{PhasePlan, PhaseApply, PhaseDeleteSignin} }

// attribute is the terrace.hcl attribute naming a tier's profile for p.
func (p Phase) attribute() string {
	switch p {
	case PhasePlan:
		return "plan_profile"
	case PhaseApply:
		return "apply_profile"
	case PhaseDeleteSignin:
		return "delete_signin"
	}
	return ""
}
