package config

import (
	"errors"
	"fmt"
)

// Verb is what a run does to its units, as the commands name it.
type Verb string

// The verbs a run can take.
const (
	VerbPlan    Verb = "plan"
	VerbOutput  Verb = "output"
	VerbApply   Verb = "apply"
	VerbDestroy Verb = "destroy"
)

// ErrUnknownVerb is returned, wrapped, for a string that names no verb.
var ErrUnknownVerb = errors.New("unknown verb")

// ParseVerb reads a verb by its name, and refuses any other string.
func ParseVerb(s string) (Verb, error) {
	switch v := Verb(s); v {
	case VerbPlan, VerbOutput, VerbApply, VerbDestroy:
		return v, nil
	}
	return "", fmt.Errorf("%q: %w", s, ErrUnknownVerb)
}

// phases are the phases a run of v can reach: plan and output run with the
// plan profile alone (6.1.2); apply and destroy plan, apply, and may need
// the sign-in. A verb it doesn't know reaches them all.
func (v Verb) phases() []Phase {
	switch v {
	case VerbPlan, VerbOutput:
		return []Phase{PhasePlan}
	case VerbApply, VerbDestroy:
		return Phases()
	}
	return Phases()
}
