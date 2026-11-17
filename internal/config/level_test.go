package config_test

import (
	"errors"
	"testing"

	"github.com/leeovery/terrace/internal/config"
)

func TestParseLevelReadsEveryLevel(t *testing.T) {
	for _, want := range config.Levels() {
		t.Run(string(want), func(t *testing.T) {
			if got, err := config.ParseLevel(string(want)); got != want || err != nil {
				t.Errorf("ParseLevel(%q) = %q, %v, want %q", want, got, err, want)
			}
		})
	}
}

func TestParseLevelRefuses(t *testing.T) {
	tests := []struct {
		name string
		in   string
	}{
		{"an empty string", ""},
		{"a typo", "alow"},
		{"another case", "Allow"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := config.ParseLevel(tt.in); !errors.Is(err, config.ErrUnknownLevel) {
				t.Errorf("ParseLevel(%q) = %q, %v, want ErrUnknownLevel", tt.in, got, err)
			}
		})
	}
}

func TestLevelStricterThan(t *testing.T) {
	tests := []struct {
		name         string
		level, other config.Level
		wantStricter bool
	}{
		{"never over human", config.LevelNever, config.LevelHuman, true},
		{"human over allow", config.LevelHuman, config.LevelAllow, true},
		{"allow under human", config.LevelAllow, config.LevelHuman, false},
		{"a level not over itself", config.LevelHuman, config.LevelHuman, false},
		{"the unknown level over never", "", config.LevelNever, true},
		{"never under the unknown level", config.LevelNever, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.level.StricterThan(tt.other); got != tt.wantStricter {
				t.Errorf("%q.StricterThan(%q) = %v, want %v", tt.level, tt.other, got, tt.wantStricter)
			}
		})
	}
}

func TestParseVerbAndPhaseRefuseTheEmptyString(t *testing.T) {
	if _, err := config.ParseVerb(""); !errors.Is(err, config.ErrUnknownVerb) {
		t.Errorf("ParseVerb(\"\") = %v, want ErrUnknownVerb", err)
	}
	if _, err := config.ParsePhase(""); !errors.Is(err, config.ErrUnknownPhase) {
		t.Errorf("ParsePhase(\"\") = %v, want ErrUnknownPhase", err)
	}
}

func TestParsePhaseReadsEveryPhase(t *testing.T) {
	for _, want := range config.Phases() {
		t.Run(string(want), func(t *testing.T) {
			if got, err := config.ParsePhase(string(want)); got != want || err != nil {
				t.Errorf("ParsePhase(%q) = %q, %v, want %q", want, got, err, want)
			}
		})
	}
}
