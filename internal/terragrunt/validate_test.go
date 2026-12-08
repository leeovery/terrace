package terragrunt_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runner/runnertest"
	"github.com/leeovery/terrace/internal/terragrunt"
)

const validateArgs = "terragrunt hcl validate --no-filters-file --non-interactive --no-color --no-tips"

// validate validates scratch/ok and scratch/broken from sampleRoot under
// profile, hcl validate answering as res and err say.
func validate(t *testing.T, c terragrunt.Client, profile config.ProfileName, res runner.Result, err error) (*runnertest.Fake, error) {
	t.Helper()
	fake := runnertest.New()
	fake.Seed(sampleRoot, validateArgs+" --filter ./scratch/ok --filter ./scratch/broken", res, err)
	c.Runner = fake
	units := []terragrunt.Unit{{Path: mustPath(t, "scratch/ok")}, {Path: mustPath(t, "scratch/broken")}}
	return fake, c.Validate(t.Context(), terragrunt.RunInput{Root: sampleRoot, Units: units, Dir: t.TempDir(), Profile: profile})
}

// Validation evaluates the units' config as a plan does, so it runs under
// the run's profile, the environment cleaned as the plan's is.
func TestValidateTakesUnitsTerragruntCanRead(t *testing.T) {
	c := terragrunt.Client{Environ: []string{"PATH=/bin", "TG_FILTER=./x", "AWS_PROFILE=acme-staging"}}

	fake, err := validate(t, c, "acme-prod", runner.Result{}, nil)

	if want := []string{"PATH=/bin", "AWS_PROFILE=acme-prod"}; err != nil || !slices.Equal(fake.Ran()[0].Env, want) {
		t.Errorf("Validate() = %v, ran with %q, want it run with %q", err, fake.Ran()[0].Env, want)
	}
}

// A unit whose config Terragrunt can't read is refused before any unit
// runs, with HCL's own diagnostics and Terragrunt's count of them.
func TestValidateRefusesUnitsWhoseConfigTerragruntCantRead(t *testing.T) {
	diagnostics, count := readSample(t, "validate/broken.stdout"), readSample(t, "validate/broken.stderr")

	_, err := validate(t, terragrunt.Client{}, "", runner.Result{Stdout: diagnostics, Stderr: count}, runnertest.Exit(1))

	want := string(diagnostics) + string(count)
	if e, ok := errors.AsType[*terragrunt.Error](err); !ok || e.Dir != sampleRoot || e.Said != want {
		t.Errorf("Validate() = %v, want an error in %s saying %q", err, sampleRoot, want)
	}
	wantKind(t, err, errkind.KindConfig)
}

// What hcl validate wrote to stdout and to stderr are kept on lines of
// their own, where stdout doesn't end its last.
func TestValidateKeepsStdoutAndStderrOnLinesOfTheirOwn(t *testing.T) {
	_, err := validate(t, terragrunt.Client{}, "", runner.Result{Stdout: []byte("Error: Unsupported attribute"), Stderr: []byte("1 error\n")}, runnertest.Exit(1))

	if e, ok := errors.AsType[*terragrunt.Error](err); !ok || e.Said != "Error: Unsupported attribute\n1 error\n" {
		t.Errorf("Validate() = %v, want stdout and stderr on lines of their own", err)
	}
}

// hcl validate with no filter validates every unit, so no units is no
// validation.
func TestValidateRefusesNoUnits(t *testing.T) {
	fake := runnertest.New()

	err := terragrunt.Client{Runner: fake}.Validate(t.Context(), terragrunt.RunInput{Root: sampleRoot, Dir: t.TempDir()})

	if !errors.Is(err, terragrunt.ErrNothingToRun) || len(fake.Ran()) != 0 {
		t.Errorf("Validate(no units) = %v, ran %v, want ErrNothingToRun, nothing run", err, fake.Ran())
	}
}
