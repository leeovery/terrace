package seam_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/seam"
)

// 3.2.4: a next step's command takes the run's code, or its verb, or a
// plan's, over the target it's given, with the run's flags, quoted for the
// shell, and a target that would read as a flag written from "./".
func TestStepCommand(t *testing.T) {
	run := seam.RunStarted{Code: "k7f2", Verb: config.VerbApply, Flags: seam.Flags{WithDeps: true, Affected: true}}
	tests := []struct {
		kind         seam.StepKind
		target, want string
	}{
		{seam.StepKindShow, "acme-prod", "terrace show k7f2"},
		{seam.StepKindLog, "acme-prod", "terrace show k7f2 --log"},
		{seam.StepKindWatch, "acme-prod", "terrace watch k7f2"},
		{seam.StepKindAgain, "acme-prod/production", "terrace apply acme-prod/production --with-deps --affected"},
		{seam.StepKindPlan, ".", "terrace plan . --with-deps --affected"},
		{seam.StepKindAgain, "../acme prod", "terrace apply '../acme prod' --with-deps --affected"},
		{seam.StepKindAgain, "-blue", "terrace apply ./-blue --with-deps --affected"},
	}
	for _, tt := range tests {
		t.Run(string(tt.kind)+" "+tt.target, func(t *testing.T) {
			if got := seam.StepCommand(tt.kind, run, tt.target); got != tt.want {
				t.Errorf("StepCommand(%s, %q) = %q, want %q", tt.kind, tt.target, got, tt.want)
			}
		})
	}
}

func TestRunCommandTakesEachFlag(t *testing.T) {
	got := seam.RunCommand(config.VerbDestroy, "acme-staging", seam.Flags{Local: true})
	if want := "terrace destroy acme-staging --local"; got != want {
		t.Errorf("RunCommand() = %q, want %q", got, want)
	}
}
