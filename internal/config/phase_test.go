package config_test

import (
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/config"
)

// 2.4.2, 5.1.3, 6.1.1: a run plans under the plan profile; it applies
// under the apply profile where an apply may run or a destroy runs with no
// person; and a person's approval of an apply or a destroy asks for the
// delete sign-in. A verb its level never allows runs only its plan.
func TestAPhaseRunsWhereItsVerbAndLevelUseIt(t *testing.T) {
	tests := []struct {
		verb  config.Verb
		level config.Level
		want  []config.Phase
	}{
		{config.VerbPlan, config.LevelAllow, []config.Phase{config.PhasePlan}},
		{config.VerbApply, config.LevelAllow, []config.Phase{config.PhasePlan, config.PhaseApply}},
		{config.VerbApply, config.LevelHuman, config.Phases()},
		{config.VerbApply, config.LevelNever, []config.Phase{config.PhasePlan}},
		{config.VerbDestroy, config.LevelAllow, []config.Phase{config.PhasePlan, config.PhaseApply}},
		{config.VerbDestroy, config.LevelHuman, []config.Phase{config.PhasePlan, config.PhaseDeleteSignin}},
		{config.VerbDestroy, config.LevelNever, []config.Phase{config.PhasePlan}},
	}
	for _, tt := range tests {
		t.Run(string(tt.verb)+"/"+string(tt.level), func(t *testing.T) {
			got := slices.DeleteFunc(config.Phases(), func(p config.Phase) bool { return !p.Runs(tt.verb, tt.level) })

			if !slices.Equal(got, tt.want) {
				t.Errorf("phases a %s at %s runs = %v, want %v", tt.verb, tt.level, got, tt.want)
			}
		})
	}
}

// A tier's phases are those any verb it allows runs under: never and never
// plans alone; a destroy a person approves signs in to delete, with no
// apply profile; an apply a person approves uses both.
func TestATiersPhasesAreThoseItsLevelsRun(t *testing.T) {
	tests := []struct {
		apply, destroy config.Level
		want           []config.Phase
	}{
		{config.LevelNever, config.LevelHuman, []config.Phase{config.PhasePlan, config.PhaseDeleteSignin}},
		{config.LevelHuman, config.LevelNever, config.Phases()},
		{config.LevelNever, config.LevelAllow, []config.Phase{config.PhasePlan, config.PhaseApply}},
		{config.LevelNever, config.LevelNever, []config.Phase{config.PhasePlan}},
		{config.LevelAllow, config.LevelHuman, config.Phases()},
		{config.LevelAllow, config.LevelAllow, []config.Phase{config.PhasePlan, config.PhaseApply}},
	}
	for _, tt := range tests {
		t.Run(string(tt.apply)+"/"+string(tt.destroy), func(t *testing.T) {
			got := config.Tier{Apply: tt.apply, Destroy: tt.destroy}.Phases()

			if !slices.Equal(got, tt.want) {
				t.Errorf("Phases() = %v, want %v", got, tt.want)
			}
		})
	}
}
