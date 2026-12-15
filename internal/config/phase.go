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

// StartPhases are the phases whose credentials a run's start knows, and
// checks the logins of: the plan's, then the apply's. The delete
// sign-in's are approval's, never the start's.
func StartPhases() []Phase { return []Phase{PhasePlan, PhaseApply} }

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

// Runs reports whether a run of v whose strictest level is l runs under
// p's credentials, where signs is whether its tier names a delete sign-in.
// A plan runs under the plan profile, whatever l is. The apply profile
// runs an apply a tier allows, with or without a person, and a destroy,
// but one a person approves where the tier names a delete sign-in: that
// runs under the delete sign-in instead, as an apply's deletes do where a
// person approves it (2.4.2, 5.1.3, 6.1.1). A verb l never allows runs
// only its plan.
func (p Phase) Runs(v Verb, l Level, signs bool) bool {
	gated := (v == VerbApply || v == VerbDestroy) && l == LevelHuman
	switch p {
	case PhasePlan:
		return true
	case PhaseApply:
		return v == VerbApply && l != LevelNever || v == VerbDestroy && (l == LevelAllow || gated && !signs)
	case PhaseDeleteSignin:
		return gated && signs
	}
	return false
}

// Phases are the phases a unit in t runs under, by any verb t allows, in
// the order a run reaches them.
func (t Tier) Phases() []Phase {
	var phases []Phase
	for _, p := range Phases() {
		if p.Runs(VerbApply, t.Apply, t.signs()) || p.Runs(VerbDestroy, t.Destroy, t.signs()) {
			phases = append(phases, p)
		}
	}
	return phases
}
