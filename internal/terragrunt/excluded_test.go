package terragrunt_test

import (
	"encoding/json/v2"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runner/runnertest"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// blocksFind is the command line of a find of units with flags.
func blocksFind(units []unit.Path, flags ...string) string {
	args := append([]string{"terragrunt find --no-filters-file --non-interactive --no-color --json"}, flags...)
	for _, u := range units {
		args = append(args, "--filter", "./"+u.String())
	}
	return strings.Join(args, " ")
}

// sampleUnits are the units a find's sample lists, in its order.
func sampleUnits(t *testing.T, name string) []unit.Path {
	t.Helper()
	var entries []struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(readSample(t, name), &entries); err != nil {
		t.Fatal(err)
	}
	out := make([]unit.Path, len(entries))
	for i, e := range entries {
		out[i] = mustPath(t, e.Path)
	}
	return out
}

// A unit is excluded from a command where its exclude block's if holds and
// Terragrunt's queue for the command leaves it out: scratch/never's if
// doesn't hold, so it's no more excluded than a unit with no block, though
// Terragrunt 1.1.6's queue leaves it out too (spec 2.6.4).
func TestExcludedTakesTheBlocksWhoseIfHolds(t *testing.T) {
	units := sampleUnits(t, "find/exclude-blocks.json")
	transit, planOnly := mustPath(t, "acme-shared/shared/network/eu-west-1/transit"), mustPath(t, "scratch/plan-only")
	blocked := []unit.Path{transit, planOnly}
	fake := runnertest.New()
	fake.Seed(sampleRoot, blocksFind(units, "--exclude"), runner.Result{Stdout: readSample(t, "find/exclude-blocks.json")}, nil)
	fake.Seed(sampleRoot, blocksFind(blocked, "--queue-construct-as", "plan"), runner.Result{Stdout: readSample(t, "find/queued-plan.json")}, nil)
	c := terragrunt.Client{Runner: fake, Environ: []string{"PATH=/usr/bin:/bin"}}

	got, err := c.Excluded(t.Context(), terragrunt.ExcludedInput{Root: sampleRoot, Units: units, Command: "plan"})

	if err != nil || !slices.Equal(got, blocked) {
		t.Errorf("Excluded(plan) = %v, %v; want %v", got, err, blocked)
	}
}

// A unit whose block's actions don't take the command is queued for it,
// and isn't excluded; with no block whose if holds, no queue is asked for.
func TestExcludedLeavesInWhatTheQueueTakes(t *testing.T) {
	transit, planOnly := mustPath(t, "acme-shared/shared/network/eu-west-1/transit"), mustPath(t, "scratch/plan-only")
	fake := runnertest.New()
	fake.Seed(sampleRoot, blocksFind([]unit.Path{transit, planOnly}, "--exclude"), runner.Result{Stdout: []byte(`[
		{"type": "unit", "path": "acme-shared/shared/network/eu-west-1/transit", "exclude": {"actions": ["all"], "if": true}},
		{"type": "unit", "path": "scratch/plan-only", "exclude": {"actions": ["plan"], "if": true}}
	]`)}, nil)
	fake.Seed(sampleRoot, blocksFind([]unit.Path{transit, planOnly}, "--queue-construct-as", "output"),
		runner.Result{Stdout: []byte(`[{"type": "unit", "path": "scratch/plan-only"}]`)}, nil)
	fake.Seed(sampleRoot, blocksFind([]unit.Path{planOnly}, "--exclude"), runner.Result{Stdout: []byte(`[{"type": "unit", "path": "scratch/plan-only"}]`)}, nil)
	c := terragrunt.Client{Runner: fake}

	output, outputErr := c.Excluded(t.Context(), terragrunt.ExcludedInput{Root: sampleRoot, Units: []unit.Path{transit, planOnly}, Command: "output"})
	none, noneErr := c.Excluded(t.Context(), terragrunt.ExcludedInput{Root: sampleRoot, Units: []unit.Path{planOnly}, Command: "output"})

	if outputErr != nil || !slices.Equal(output, []unit.Path{transit}) {
		t.Errorf("Excluded(output) = %v, %v; want %s alone", output, outputErr, transit)
	}
	if noneErr != nil || none != nil || len(fake.Ran()) != 3 {
		t.Errorf("Excluded() of a unit with no block = %v, %v after %d calls; want none, asking no queue", none, noneErr, len(fake.Ran()))
	}
}

// A find that fails is Terragrunt's error, of kind config, and one it
// can't read is of kind version.
func TestExcludedRefusesAFindThatFails(t *testing.T) {
	u := mustPath(t, "scratch/u")
	tests := []struct {
		name string
		res  runner.Result
		err  error
		kind errkind.Kind
	}{
		{"failing", runner.Result{Stderr: []byte("ERROR  bad config\n")}, runnertest.Exit(1), errkind.KindConfig},
		{"unreadable", runner.Result{Stdout: []byte("units: scratch/u")}, nil, errkind.KindVersion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := runnertest.New()
			fake.Seed(sampleRoot, blocksFind([]unit.Path{u}, "--exclude"), tt.res, tt.err)
			c := terragrunt.Client{Runner: fake}

			_, err := c.Excluded(t.Context(), terragrunt.ExcludedInput{Root: sampleRoot, Units: []unit.Path{u}, Command: "plan"})

			if err == nil {
				t.Errorf("Excluded() = %v, want it refused", err)
			}
			wantKind(t, err, tt.kind)
		})
	}
}
