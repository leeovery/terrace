package terragrunt_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runner/runnertest"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// outputRead is the command line that reads u's outputs in sampleRoot,
// with output's own args.
func outputRead(u unit.Path, args ...string) string {
	return strings.Join(append([]string{
		"terragrunt run --no-filters-file --non-interactive --no-color --log-format json",
		"--working-dir", sampleRoot + "/" + u.String(),
		"--experiment optional-dependency-outputs --no-dependency-outputs -- output -json",
	}, args...), " ")
}

// outputs reads units' outputs with fake, under profile, with args.
func outputs(t *testing.T, fake *runnertest.Fake, profile config.ProfileName, args []string, units ...unit.Path) (map[unit.Path][]terragrunt.Output, error) {
	t.Helper()
	c := terragrunt.Client{Runner: fake, Environ: []string{"PATH=/usr/bin:/bin", "AWS_PROFILE=admin"}}
	return c.Outputs(t.Context(), terragrunt.OutputsInput{Root: sampleRoot, Units: units, Profile: profile, Args: args})
}

// Each unit's outputs are read by a call of its own, under the plan
// profile's clean environment, with the tiers' output_args, sorted by
// name (spec 3.4.15, 6.1.2, 2.3.9).
func TestOutputsReadEachUnitAlone(t *testing.T) {
	database, service := mustPath(t, "acme-prod/production/api/eu-west-1/database"), mustPath(t, "acme-prod/production/api/eu-west-1/service")
	fake := runnertest.New()
	fake.Seed(sampleRoot, outputRead(database, "-lock=false"), runner.Result{Stdout: readSample(t, "output/database.stdout")}, nil)
	fake.Seed(sampleRoot, outputRead(service, "-lock=false"), runner.Result{Stdout: readSample(t, "output/none.stdout")}, nil)

	got, err := outputs(t, fake, "acme-prod", []string{"-lock=false"}, database, service)

	if err != nil {
		t.Fatalf("Outputs() error = %v", err)
	}
	want := map[unit.Path]string{
		database: `[{endpoint false "acme-prod-api.c9x2k4mzt1qa.eu-west-1.rds.amazonaws.com:5432"}]`,
		service:  `[]`,
	}
	for u, w := range want {
		if s := fmt.Sprintf("%v", stringed(got[u])); s != w {
			t.Errorf("Outputs() of %s = %s, want %s", u, s, w)
		}
	}
	for _, cmd := range fake.Ran() {
		if !slices.Contains(cmd.Env, "AWS_PROFILE=acme-prod") || slices.Contains(cmd.Env, "AWS_PROFILE=admin") {
			t.Errorf("%s ran with %v, want the plan profile's clean environment", cmd, cmd.Env)
		}
	}
}

// stringed is outputs with their values as text, for a test's message.
func stringed(outputs []terragrunt.Output) []string {
	out := make([]string, len(outputs))
	for i, o := range outputs {
		out[i] = fmt.Sprintf("{%s %t %s}", o.Name, o.Sensitive, o.Value)
	}
	return out
}

// A sensitive output keeps no value, from the moment it's read (spec
// 3.4.15).
func TestOutputsHoldNoSensitiveValue(t *testing.T) {
	secret := mustPath(t, "scratch/secret")
	fake := runnertest.New()
	fake.Seed(sampleRoot, outputRead(secret), runner.Result{Stdout: readSample(t, "output/sensitive.stdout")}, nil)

	got, err := outputs(t, fake, "", nil, secret)

	if err != nil {
		t.Fatalf("Outputs() error = %v", err)
	}
	o := got[secret]
	if len(o) != 2 || o[0].Name != "password" || !o[0].Sensitive || o[0].Value != nil || string(o[1].Value) != "5432" {
		t.Errorf("Outputs() = %v, want the password sensitive with no value, then the port", stringed(o))
	}
	if s := fmt.Sprintf("%#v", got); strings.Contains(s, "hunter2") {
		t.Errorf("Outputs() holds the sensitive value: %s", s)
	}
}

// JSON terrace can't read is refused as Terragrunt's fault, without the
// words JSON's own error would give, which may quote a value.
func TestOutputsRefuseJSONTheyCantRead(t *testing.T) {
	u := mustPath(t, "scratch/secret")
	fake := runnertest.New()
	fake.Seed(sampleRoot, outputRead(u), runner.Result{Stdout: []byte(`{"password": {"sensitive": true, "value": "hunter2"`)}, nil)

	_, err := outputs(t, fake, "", nil, u)

	if !errors.Is(err, terragrunt.ErrUnreadableOutputs) || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("Outputs() = %v, want ErrUnreadableOutputs, quoting nothing it read", err)
	}
	wantKind(t, err, errkind.KindVersion)
}

// A read that fails is Terragrunt's error, in its words: of kind version
// where it refuses the experiment the read runs under, else of kind config.
func TestOutputsRefuseAReadThatFails(t *testing.T) {
	tests := []struct {
		name, stderr string
		kind         errkind.Kind
	}{
		{"of the experiment refused", "ERROR  unknown experiment optional-dependency-outputs\n", errkind.KindVersion},
		{"of the unit's config", "ERROR  Error reading file at path terragrunt.hcl\n", errkind.KindConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := mustPath(t, "scratch/u")
			fake := runnertest.New()
			fake.Seed(sampleRoot, outputRead(u), runner.Result{Stderr: []byte(tt.stderr)}, runnertest.Exit(1))

			_, err := outputs(t, fake, "", nil, u)

			if e, ok := errors.AsType[*terragrunt.Error](err); !ok || e.Said != tt.stderr {
				t.Errorf("Outputs() = %v, want a *terragrunt.Error saying %q", err, tt.stderr)
			}
			wantKind(t, err, tt.kind)
		})
	}
}
