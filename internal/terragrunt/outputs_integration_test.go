//go:build integration

package terragrunt_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// Each unit's outputs are its own, a sensitive one without its value, and
// a unit with none has none (spec 3.4.15).
func TestOutputsReadEachUnitsOwn(t *testing.T) {
	d := newDemo(t, "applied")
	c := d.client()
	applyScratch(t, d, c, map[string]string{"secret": ""}, map[string]string{
		"secret": "output \"password\" {\n  value     = \"hunter2\"\n  sensitive = true\n}\n\noutput \"port\" {\n  value = 5432\n}\n",
	})
	database, service, secret := mustPath(t, "acme-prod/production/api/eu-west-1/database"),
		mustPath(t, "acme-prod/production/api/eu-west-1/service"), mustPath(t, "scratch/secret")

	got, err := c.Outputs(t.Context(), terragrunt.OutputsInput{Root: d.root, Units: []unit.Path{database, service, secret}})

	if err != nil {
		t.Fatalf("Outputs() error = %v", err)
	}
	if o := got[database]; len(o) != 1 || o[0].Name != "endpoint" || !strings.Contains(string(o[0].Value), "rds.amazonaws.com") {
		t.Errorf("Outputs() of %s = %+v, want its endpoint", database, o)
	}
	if o := got[service]; o == nil || len(o) != 0 {
		t.Errorf("Outputs() of %s = %#v, want none", service, o)
	}
	if o := got[secret]; len(o) != 2 || !o[0].Sensitive || o[0].Value != nil || string(o[1].Value) != "5432" {
		t.Errorf("Outputs() of %s = %+v, want the password without its value, and the port", secret, o)
	}
	rec := c.Runner.(*recording)
	d.sample(t, "output/database.stdout", rec.output(t, outputArgs(d, database)...).Stdout)
	d.sample(t, "output/sensitive.stdout", rec.output(t, outputArgs(d, secret)...).Stdout)
	d.sample(t, "output/none.stdout", rec.output(t, outputArgs(d, service)...).Stdout)
}

// outputArgs are the command line Outputs reads u's outputs with in d.
func outputArgs(d demo, u unit.Path) []string {
	return []string{
		"run", "--no-filters-file", "--non-interactive", "--no-color", "--log-format", "json",
		"--working-dir", d.root + "/" + u.String(),
		"--experiment", "optional-dependency-outputs", "--no-dependency-outputs",
		"--", "output", "-json",
	}
}

// A unit whose config fails is refused in Terragrunt's words, of kind
// config.
func TestOutputsRefuseAUnitWhoseConfigFails(t *testing.T) {
	d := newDemo(t, "fresh")
	writeScratch(t, d, map[string]string{"u": "terraform {\n  source = \"file:///no/such/module\"\n}\n"})

	_, err := d.client().Outputs(t.Context(), terragrunt.OutputsInput{Root: d.root, Units: mustPaths(t, "scratch/u")})

	if e, ok := errors.AsType[*terragrunt.Error](err); !ok || e.Said == "" {
		t.Errorf("Outputs(scratch/u) = %v, want a *terragrunt.Error in Terragrunt's words", err)
	}
	wantKind(t, err, errkind.KindConfig)
}

// The units an exclude block leaves out of a command are Terragrunt's to
// name: transit's leaves it out of everything, a block's actions say which
// commands it leaves a unit out of, and one whose if doesn't hold leaves
// out none, though Terragrunt's queue alone would.
func TestExcludedNamesTheUnitsTerragruntLeavesOut(t *testing.T) {
	d := newDemo(t, "fresh")
	writeScratch(t, d, map[string]string{
		"plan-only": "exclude {\n  if      = true\n  actions = [\"plan\"]\n}\n",
		"never":     "exclude {\n  if      = false\n  actions = [\"all\"]\n}\n",
	})
	c := d.client()
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: unit.Root()})
	all := make([]unit.Path, len(units))
	for i, u := range units {
		all[i] = u.Path
	}

	plan, planErr := c.Excluded(t.Context(), terragrunt.ExcludedInput{Root: d.root, Units: all, Command: "plan"})
	output, outputErr := c.Excluded(t.Context(), terragrunt.ExcludedInput{Root: d.root, Units: all, Command: "output"})

	transit, planOnly := mustPath(t, "acme-shared/shared/network/eu-west-1/transit"), mustPath(t, "scratch/plan-only")
	if planErr != nil || !slices.Equal(plan, []unit.Path{transit, planOnly}) && !slices.Equal(plan, []unit.Path{planOnly, transit}) {
		t.Errorf("Excluded(plan) = %v, %v; want %s and %s", plan, planErr, transit, planOnly)
	}
	if outputErr != nil || !slices.Equal(output, []unit.Path{transit}) {
		t.Errorf("Excluded(output) = %v, %v; want %s alone", output, outputErr, transit)
	}
	rec := c.Runner.(*recording)
	d.sample(t, "find/exclude-blocks.json", rec.output(t, blockFind(all, "--exclude")...).Stdout)
	d.sample(t, "find/queued-plan.json", rec.output(t, blockFind(plan, "--queue-construct-as", "plan")...).Stdout)
}

// blockFind is the command line of a find of units with flags, as Excluded
// asks Terragrunt.
func blockFind(units []unit.Path, flags ...string) []string {
	args := append([]string{"find", "--no-filters-file", "--non-interactive", "--no-color", "--json"}, flags...)
	for _, u := range units {
		args = append(args, "--filter", "./"+u.String())
	}
	return args
}
