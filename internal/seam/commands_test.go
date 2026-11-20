package seam_test

import (
	"slices"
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

// 4.9.1, 4.6.5, 4.8.4: each end but done has its next steps: a failure, its
// log and the run again; a cancel, what applied and the run again; a
// reject, the run again; an expiry, the run again, or of a plan whose offer
// wasn't taken, the plan again. An end not reached, or done, has none here.
func TestEndKinds(t *testing.T) {
	tests := []struct {
		end   seam.State
		rerun config.Verb
		want  []seam.StepKind
	}{
		{seam.StateFailed, config.VerbApply, []seam.StepKind{seam.StepKindLog, seam.StepKindAgain}},
		{seam.StateCancelled, config.VerbDestroy, []seam.StepKind{seam.StepKindShow, seam.StepKindAgain}},
		{seam.StateRejected, config.VerbApply, []seam.StepKind{seam.StepKindAgain}},
		{seam.StateExpired, config.VerbApply, []seam.StepKind{seam.StepKindAgain}},
		{seam.StateExpired, config.VerbPlan, []seam.StepKind{seam.StepKindPlan}},
		{seam.StateDone, config.VerbApply, nil},
		{seam.StateWaiting, config.VerbApply, nil},
	}
	for _, tt := range tests {
		t.Run(string(tt.end)+" "+string(tt.rerun), func(t *testing.T) {
			if got := seam.EndKinds(tt.end, tt.rerun); !slices.Equal(got, tt.want) {
				t.Errorf("EndKinds(%s, %s) = %v, want %v", tt.end, tt.rerun, got, tt.want)
			}
		})
	}
}

// A path that reads as a flag is written from "./", and any other as it is;
// ArgPath reads each back as the path it was.
func TestPathArg(t *testing.T) {
	for path, want := range map[string]string{"-blue": "./-blue", "acme-prod/-blue": "acme-prod/-blue", "acme-prod": "acme-prod"} {
		t.Run(path, func(t *testing.T) {
			got := seam.PathArg(path)
			if got != want {
				t.Errorf("PathArg(%q) = %q, want %q", path, got, want)
			}
			if back := seam.ArgPath(got); back != path {
				t.Errorf("ArgPath(%q) = %q, want %q", got, back, path)
			}
		})
	}
}
