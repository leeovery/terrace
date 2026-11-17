package config

import (
	"errors"
	"fmt"
)

// Level is what a verb needs in a tier. It's written in terrace.hcl, so each
// value is its written form, and the empty string is unknown: no constant
// names it, ParseLevel refuses it, and it ranks strictest of all.
type Level string

// The levels: allow runs with no approval, human waits for a person, and
// never refuses the run before it starts.
const (
	LevelAllow Level = "allow"
	LevelHuman Level = "human"
	LevelNever Level = "never"
)

// ErrUnknownLevel is returned, wrapped, for a string that names no level.
var ErrUnknownLevel = errors.New("unknown level")

// ParseLevel reads a level from its written form, and refuses any other
// string.
func ParseLevel(s string) (Level, error) {
	switch l := Level(s); l {
	case LevelAllow, LevelHuman, LevelNever:
		return l, nil
	}
	return "", fmt.Errorf("%q: %w", s, ErrUnknownLevel)
}

// Levels are the levels, least strict first.
func Levels() []Level { return []Level{LevelAllow, LevelHuman, LevelNever} }

// StricterThan reports whether l needs more than other: never over human
// over allow, and a level it doesn't know over every one it does, so a
// policy can only err strict.
func (l Level) StricterThan(other Level) bool { return l.rank() > other.rank() }

func (l Level) rank() int {
	switch l {
	case LevelAllow:
		return 0
	case LevelHuman:
		return 1
	case LevelNever:
		return 2
	}
	return 3
}
