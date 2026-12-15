package config_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/config"
)

// 2.4.2, 5.1.3, 6.1.1: a run plans under the plan profile; it applies
// under the apply profile where an apply may run, or a destroy runs with
// no person or with no delete sign-in named; and where the tier names one,
// a person's approval of an apply or a destroy asks for the delete sign-in.
// A verb its level never allows runs only its plan.
func TestAPhaseRunsWhereItsVerbAndLevelUseIt(t *testing.T) {
	plan, applies := []config.Phase{config.PhasePlan}, []config.Phase{config.PhasePlan, config.PhaseApply}
	tests := []struct {
		verb  config.Verb
		level config.Level
		signs bool
		want  []config.Phase
	}{
		{config.VerbPlan, config.LevelAllow, true, plan},
		{config.VerbApply, config.LevelAllow, true, applies},
		{config.VerbApply, config.LevelHuman, true, config.Phases()},
		{config.VerbApply, config.LevelHuman, false, applies},
		{config.VerbApply, config.LevelNever, true, plan},
		{config.VerbDestroy, config.LevelAllow, true, applies},
		{config.VerbDestroy, config.LevelHuman, true, []config.Phase{config.PhasePlan, config.PhaseDeleteSignin}},
		{config.VerbDestroy, config.LevelHuman, false, applies},
		{config.VerbDestroy, config.LevelNever, true, plan},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s/%s/signs %t", tt.verb, tt.level, tt.signs), func(t *testing.T) {
			got := slices.DeleteFunc(config.Phases(), func(p config.Phase) bool { return !p.Runs(tt.verb, tt.level, tt.signs) })

			if !slices.Equal(got, tt.want) {
				t.Errorf("phases a %s at %s runs, signs %t = %v, want %v", tt.verb, tt.level, tt.signs, got, tt.want)
			}
		})
	}
}

// A tier's phases are those any verb it allows runs under: never and never
// plans alone; a destroy a person approves signs in to delete, with no
// apply profile, where the tier names a delete sign-in, and else applies;
// an apply a person approves uses both where it names one.
func TestATiersPhasesAreThoseItsLevelsRun(t *testing.T) {
	signed := map[config.Phase]config.ProfileTemplate{config.PhaseDeleteSignin: "{account}-delete"}
	applies := []config.Phase{config.PhasePlan, config.PhaseApply}
	tests := []struct {
		apply, destroy config.Level
		profiles       map[config.Phase]config.ProfileTemplate
		want           []config.Phase
	}{
		{config.LevelNever, config.LevelHuman, signed, []config.Phase{config.PhasePlan, config.PhaseDeleteSignin}},
		{config.LevelNever, config.LevelHuman, nil, applies},
		{config.LevelHuman, config.LevelNever, signed, config.Phases()},
		{config.LevelHuman, config.LevelNever, nil, applies},
		{config.LevelNever, config.LevelAllow, signed, applies},
		{config.LevelNever, config.LevelNever, signed, []config.Phase{config.PhasePlan}},
		{config.LevelAllow, config.LevelHuman, signed, config.Phases()},
		{config.LevelAllow, config.LevelAllow, signed, applies},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%s/%s/signs %t", tt.apply, tt.destroy, tt.profiles != nil), func(t *testing.T) {
			got := config.Tier{Apply: tt.apply, Destroy: tt.destroy, Profiles: tt.profiles}.Phases()

			if !slices.Equal(got, tt.want) {
				t.Errorf("Phases() = %v, want %v", got, tt.want)
			}
		})
	}
}
