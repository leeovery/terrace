package terragrunt_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runner/runnertest"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

const terragruntVersionArgs = "terragrunt --version"

// toolVersionsArgv is the command line of a check of units' tools.
func toolVersionsArgv(units []unit.Path) string {
	args := []string{
		"terragrunt run --all --no-filters-file --non-interactive --no-color --log-format json --log-show-abs-paths",
		"--no-stack-generate --experiment optional-dependency-outputs --no-dependency-outputs",
	}
	for _, u := range units {
		args = append(args, "--filter ./"+u.String())
	}
	return strings.Join(append(args, "-- version"), " ")
}

func mustVersion(t *testing.T, s string) terragrunt.Version {
	t.Helper()
	v, err := terragrunt.ParseVersion(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// terragruntVersion checks the version of a Terragrunt that answers as res
// and err say.
func terragruntVersion(t *testing.T, res runner.Result, err error) (terragrunt.Version, error) {
	t.Helper()
	fake := runnertest.New()
	fake.Seed(sampleRoot, terragruntVersionArgs, res, err)
	return terragrunt.Client{Runner: fake}.TerragruntVersion(t.Context(), sampleRoot)
}

func TestTerragruntVersionReadsWhatItPrints(t *testing.T) {
	tests := []struct {
		name, stdout, want string
	}{
		{"reads the sample", string(readSample(t, "version/terragrunt.stdout")), "1.1.6"},
		{"takes its minimum", "terragrunt version v1.1.6\n", "1.1.6"},
		{"takes a pre-release past its minimum", "terragrunt version v1.2.0-rc1\n", "1.2.0-rc1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := terragruntVersion(t, runner.Result{Stdout: []byte(tt.stdout)}, nil)

			if err != nil || got.String() != tt.want {
				t.Errorf("TerragruntVersion() = %s, %v, want %s", got, err, tt.want)
			}
		})
	}
}

func TestTerragruntVersionRefusesOneTerraceCantRun(t *testing.T) {
	minimum := mustVersion(t, "1.1.6")
	tests := []struct {
		name   string
		stdout string
		err    error
		want   terragrunt.VersionError
	}{
		{"refuses one below its minimum", "terragrunt version v1.1.5\n", nil, terragrunt.VersionError{Tool: terragrunt.ToolTerragrunt, Found: "v1.1.5", Minimum: minimum}},
		{"refuses a pre-release of its minimum", "terragrunt version v1.1.6-rc2\n", nil, terragrunt.VersionError{Tool: terragrunt.ToolTerragrunt, Found: "v1.1.6-rc2", Minimum: minimum}},
		{"refuses one whose version can't be read", "terragrunt version latest\n", nil, terragrunt.VersionError{Tool: terragrunt.ToolTerragrunt, Found: "latest", Minimum: minimum}},
		{"refuses one not on the PATH", "", fmt.Errorf("terragrunt: %w", runner.ErrNotFound), terragrunt.VersionError{Tool: terragrunt.ToolTerragrunt, Minimum: minimum}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := terragruntVersion(t, runner.Result{Stdout: []byte(tt.stdout)}, tt.err)

			if got, ok := errors.AsType[*terragrunt.VersionError](err); !ok || *got != tt.want {
				t.Fatalf("TerragruntVersion() error = %v, want %v", err, &tt.want)
			}
			wantKind(t, err, errkind.KindVersion)
		})
	}
}

// toolVersions checks the tools of units, each unit's tool saying its
// version as says has it, Terragrunt's run ending with err and its stderr.
func toolVersions(t *testing.T, units []unit.Path, says map[unit.Path]string, stderr []byte, err error) (map[unit.Path]terragrunt.ToolVersion, error) {
	t.Helper()
	var stdout strings.Builder
	for _, u := range units {
		if said, ok := says[u]; ok {
			stdout.WriteString(logLine("stdout", u.String(), said))
		}
	}
	fake := runnertest.New()
	fake.Seed(sampleRoot, toolVersionsArgv(units), runner.Result{Stdout: []byte(stdout.String()), Stderr: stderr}, err)
	run := make([]terragrunt.Unit, len(units))
	for i, u := range units {
		run[i] = terragrunt.Unit{Path: u}
	}
	return terragrunt.Client{Runner: fake}.ToolVersions(t.Context(), sampleRoot, run)
}

func TestToolVersionsReadTheSamplesUnits(t *testing.T) {
	units := production(t)
	fake := runnertest.New()
	fake.Seed(sampleRoot, toolVersionsArgv(unitPaths(units)), runner.Result{Stdout: readSample(t, "version/tools.stdout")}, nil)

	got, err := terragrunt.Client{Runner: fake}.ToolVersions(t.Context(), sampleRoot, units)

	want := terragrunt.ToolVersion{Tool: terragrunt.ToolOpenTofu, Version: mustVersion(t, "1.12.1")}
	if err != nil || len(got) != len(units) {
		t.Fatalf("ToolVersions() = %v, %v, want each of %d units'", got, err, len(units))
	}
	for _, u := range units {
		if got[u.Path] != want {
			t.Errorf("ToolVersions() of %s = %+v, want %+v", u.Path, got[u.Path], want)
		}
	}
}

// Each unit names the tool it runs, which may be either, each checked.
func TestToolVersionsReadEachUnitsOwnTool(t *testing.T) {
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	says := map[unit.Path]string{a: "OpenTofu v1.7.0\non darwin_arm64\n", b: "Terraform v1.9.8\non darwin_arm64\n"}

	got, err := toolVersions(t, []unit.Path{a, b}, says, nil, nil)

	want := map[unit.Path]string{a: "OpenTofu 1.7.0", b: "Terraform 1.9.8"}
	for u, w := range want {
		if s := fmt.Sprintf("%s %s", got[u].Tool, got[u].Version); err != nil || s != w {
			t.Errorf("ToolVersions() of %s = %s, %v, want %s", u, s, err, w)
		}
	}
}

func TestToolVersionsRefuseAToolTerraceCantRun(t *testing.T) {
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	minimum := mustVersion(t, "1.7.0")
	tests := []struct {
		name string
		says string
		want terragrunt.VersionError
	}{
		{"refuses an OpenTofu below 1.7", "OpenTofu v1.6.2\n", terragrunt.VersionError{Tool: terragrunt.ToolOpenTofu, Found: "v1.6.2", Minimum: minimum, Unit: b}},
		{"refuses a Terraform below 1.7", "Terraform v1.5.7\n", terragrunt.VersionError{Tool: terragrunt.ToolTerraform, Found: "v1.5.7", Minimum: minimum, Unit: b}},
		{"refuses a tool that names itself as neither", "Tofoo v1.8.0\n", terragrunt.VersionError{Found: "Tofoo v1.8.0", Minimum: minimum, Unit: b}},
		{"refuses a unit whose tool said nothing", "", terragrunt.VersionError{Minimum: minimum, Unit: b}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			says := map[unit.Path]string{a: "OpenTofu v1.12.1\n"}
			if tt.says != "" {
				says[b] = tt.says
			}

			_, err := toolVersions(t, []unit.Path{a, b}, says, nil, nil)

			if got, ok := errors.AsType[*terragrunt.VersionError](err); !ok || *got != tt.want {
				t.Fatalf("ToolVersions() error = %v, want %v", err, &tt.want)
			}
			wantKind(t, err, errkind.KindVersion)
		})
	}
}

// Terragrunt names the unit whose tool it can't find, before any runs.
func TestToolVersionsPassOnWhatTerragruntSaidOfAFailure(t *testing.T) {
	vpc := mustPath(t, "acme-prod/production/platform/eu-west-1/vpc")
	tests := []struct {
		name   string
		stderr []byte
		said   string
		kind   errkind.Kind
	}{
		{
			"of a tool it can't find", readSample(t, "version/tool-not-found.stderr"),
			"failed to populate Terraform version for unit", errkind.KindVersion,
		},
		{
			"of anything else", []byte(`{"level":"error", "msg":"something else went wrong"}` + "\n"),
			"something else went wrong", errkind.KindConfig,
		},
		{
			"before its log began", []byte("flag provided but not defined: -experiment\n"),
			"flag provided but not defined", errkind.KindConfig,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := toolVersions(t, []unit.Path{vpc}, nil, tt.stderr, runnertest.Exit(1))

			if got, ok := errors.AsType[*terragrunt.Error](err); !ok || !strings.Contains(got.Said, tt.said) || strings.Contains(got.Said, `"level"`) {
				t.Errorf("ToolVersions() error = %v, want a *terragrunt.Error saying %q in Terragrunt's own words", err, tt.said)
			}
			wantKind(t, err, tt.kind)
		})
	}
}

func TestVersionsRunWithACleanedEnvironment(t *testing.T) {
	a := mustPath(t, "acme-prod/a")
	fake := runnertest.New()
	fake.Seed(sampleRoot, terragruntVersionArgs, runner.Result{Stdout: readSample(t, "version/terragrunt.stdout")}, nil)
	fake.Seed(sampleRoot, toolVersionsArgv([]unit.Path{a}), runner.Result{Stdout: []byte(logLine("stdout", "acme-prod/a", "OpenTofu v1.12.1\n"))}, nil)
	c := terragrunt.Client{Runner: fake, Environ: []string{"PATH=/bin", "TG_FILTER=./x", "AWS_PROFILE=acme-prod"}}

	if _, err := c.TerragruntVersion(t.Context(), sampleRoot); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ToolVersions(t.Context(), sampleRoot, []terragrunt.Unit{{Path: a}}); err != nil {
		t.Fatal(err)
	}

	for _, cmd := range fake.Ran() {
		if want := []string{"PATH=/bin", "AWS_PROFILE=acme-prod"}; !slices.Equal(cmd.Env, want) {
			t.Errorf("ran %q with %q, want %q", cmd, cmd.Env, want)
		}
	}
}

func TestVersionBefore(t *testing.T) {
	tests := []struct {
		v, w string
		want bool
	}{
		{"1.1.5", "1.1.6", true},
		{"1.1.6", "1.1.6", false},
		{"1.1.7", "1.1.6", false},
		{"1.9.0", "1.10.0", true},
		{"2.0.0", "1.99.99", false},
		{"1.7.0-rc1", "1.7.0", true},
		{"1.7.0", "1.7.0-rc1", false},
		{"1.7.0-alpha", "1.7.0-beta", true},
		{"1.7.0-rc1", "1.6.9", false},
	}
	for _, tt := range tests {
		t.Run(tt.v+" against "+tt.w, func(t *testing.T) {
			if got := mustVersion(t, tt.v).Before(mustVersion(t, tt.w)); got != tt.want {
				t.Errorf("%s.Before(%s) = %v, want %v", tt.v, tt.w, got, tt.want)
			}
		})
	}
}

func TestParseVersionReadsWhatTheToolsPrint(t *testing.T) {
	tests := []struct{ in, want string }{
		{"v1.1.6", "1.1.6"},
		{"1.12.1", "1.12.1"},
		{"v1.13.0-beta1", "1.13.0-beta1"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := terragrunt.ParseVersion(tt.in)

			if err != nil || got.String() != tt.want {
				t.Errorf("ParseVersion(%q) = %s, %v, want %s", tt.in, got, err, tt.want)
			}
		})
	}
}

func TestParseVersionRefusesWhatIsntAVersion(t *testing.T) {
	for _, in := range []string{"", "1.1", "1.1.6.1", "1.x.6", "01.1.6", "1.-1.6", "latest", "v"} {
		t.Run(in, func(t *testing.T) {
			_, err := terragrunt.ParseVersion(in)

			if !errors.Is(err, terragrunt.ErrUnreadableVersion) {
				t.Errorf("ParseVersion(%q) error = %v, want ErrUnreadableVersion", in, err)
			}
		})
	}
}
