package terragrunt_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runner/runnertest"
	"github.com/leeovery/terrace/internal/terragrunt"
)

const (
	terragruntVersion = "terragrunt --version"
	toolVersion       = "terragrunt --no-color --log-level error run --no-filters-file -- version"
)

// versionAnswers are what a versions check's two calls answer.
type versionAnswers struct {
	terragrunt    runner.Result
	terragruntErr error
	tool          runner.Result
	toolErr       error
}

// seedVersions answers a versions check in sampleRoot as a says, each of
// its calls answering as the samples do where a leaves it unset.
func seedVersions(t *testing.T, a versionAnswers) *runnertest.Fake {
	t.Helper()
	if a.terragrunt.Stdout == nil && a.terragruntErr == nil {
		a.terragrunt.Stdout = readSample(t, "version/terragrunt.stdout")
	}
	if a.tool.Stdout == nil && a.tool.Stderr == nil && a.toolErr == nil {
		a.tool.Stdout = readSample(t, "version/tool.stdout")
	}
	fake := runnertest.New()
	fake.Seed(sampleRoot, terragruntVersion, a.terragrunt, a.terragruntErr)
	fake.Seed(sampleRoot, toolVersion, a.tool, a.toolErr)
	return fake
}

func mustVersion(t *testing.T, s string) terragrunt.Version {
	t.Helper()
	v, err := terragrunt.ParseVersion(s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestVersionsReadEachTool(t *testing.T) {
	tests := []struct {
		name    string
		answers versionAnswers
		want    string
	}{
		{"reads Terragrunt and the OpenTofu it runs", versionAnswers{}, "1.1.6, OpenTofu 1.12.1"},
		{
			"reads the Terraform Terragrunt runs",
			versionAnswers{tool: runner.Result{Stdout: []byte("Terraform v1.9.8\non darwin_arm64\n")}},
			"1.1.6, Terraform 1.9.8",
		},
		{
			"takes each tool at its minimum",
			versionAnswers{
				terragrunt: runner.Result{Stdout: []byte("terragrunt version v1.1.6\n")},
				tool:       runner.Result{Stdout: []byte("OpenTofu v1.7.0\n")},
			},
			"1.1.6, OpenTofu 1.7.0",
		},
		{
			"takes a pre-release past the minimum",
			versionAnswers{tool: runner.Result{Stdout: []byte("OpenTofu v1.13.0-beta1\non darwin_arm64\n")}},
			"1.1.6, OpenTofu 1.13.0-beta1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := terragrunt.Client{Runner: seedVersions(t, tt.answers)}

			got, err := c.Versions(t.Context(), sampleRoot)

			if err != nil {
				t.Fatalf("Versions() error = %v", err)
			}
			if s := fmt.Sprintf("%s, %s %s", got.Terragrunt, got.Tool, got.ToolVersion); s != tt.want {
				t.Errorf("Versions() = %s, want %s", s, tt.want)
			}
		})
	}
}

func TestVersionsRunWithACleanedEnvironment(t *testing.T) {
	fake := seedVersions(t, versionAnswers{})
	c := terragrunt.Client{Runner: fake, Environ: []string{"PATH=/bin", "TG_FILTER=./x", "AWS_PROFILE=acme-prod"}}

	if _, err := c.Versions(t.Context(), sampleRoot); err != nil {
		t.Fatal(err)
	}

	for _, cmd := range fake.Ran() {
		if want := []string{"PATH=/bin", "AWS_PROFILE=acme-prod"}; !slices.Equal(cmd.Env, want) {
			t.Errorf("Versions() ran %q with %q, want %q", cmd, cmd.Env, want)
		}
	}
}

func TestVersionsRefuseAToolTerraceCantRun(t *testing.T) {
	tests := []struct {
		name    string
		answers versionAnswers
		want    terragrunt.VersionError
	}{
		{
			"refuses a Terragrunt below its minimum",
			versionAnswers{terragrunt: runner.Result{Stdout: []byte("terragrunt version v1.1.5\n")}},
			terragrunt.VersionError{Tool: terragrunt.ToolTerragrunt, Found: "v1.1.5", Minimum: mustVersion(t, "1.1.6")},
		},
		{
			"refuses a pre-release of Terragrunt's minimum",
			versionAnswers{terragrunt: runner.Result{Stdout: []byte("terragrunt version v1.1.6-rc2\n")}},
			terragrunt.VersionError{Tool: terragrunt.ToolTerragrunt, Found: "v1.1.6-rc2", Minimum: mustVersion(t, "1.1.6")},
		},
		{
			"refuses a Terragrunt whose version can't be read",
			versionAnswers{terragrunt: runner.Result{Stdout: []byte("terragrunt version latest\n")}},
			terragrunt.VersionError{Tool: terragrunt.ToolTerragrunt, Found: "latest", Minimum: mustVersion(t, "1.1.6")},
		},
		{
			"refuses a Terragrunt not on the PATH",
			versionAnswers{terragruntErr: fmt.Errorf("terragrunt: %w", runner.ErrNotFound)},
			terragrunt.VersionError{Tool: terragrunt.ToolTerragrunt, Minimum: mustVersion(t, "1.1.6")},
		},
		{
			"refuses an OpenTofu below 1.7",
			versionAnswers{tool: runner.Result{Stdout: []byte("OpenTofu v1.6.2\non darwin_arm64\n")}},
			terragrunt.VersionError{Tool: terragrunt.ToolOpenTofu, Found: "v1.6.2", Minimum: mustVersion(t, "1.7.0")},
		},
		{
			"refuses a Terraform below 1.7",
			versionAnswers{tool: runner.Result{Stdout: []byte("Terraform v1.5.7\non darwin_arm64\n")}},
			terragrunt.VersionError{Tool: terragrunt.ToolTerraform, Found: "v1.5.7", Minimum: mustVersion(t, "1.7.0")},
		},
		{
			"refuses a tool that names itself as neither",
			versionAnswers{tool: runner.Result{Stdout: []byte("Tofoo v1.8.0\n")}},
			terragrunt.VersionError{Found: "Tofoo v1.8.0", Minimum: mustVersion(t, "1.7.0")},
		},
		{
			"refuses a tool Terragrunt can't find",
			versionAnswers{tool: runner.Result{Stderr: readSample(t, "version/tool-not-found.stderr")}, toolErr: runnertest.Exit(1)},
			terragrunt.VersionError{Minimum: mustVersion(t, "1.7.0")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := terragrunt.Client{Runner: seedVersions(t, tt.answers)}

			_, err := c.Versions(t.Context(), sampleRoot)

			got, ok := errors.AsType[*terragrunt.VersionError](err)
			if !ok || *got != tt.want {
				t.Fatalf("Versions() error = %v, want %v", err, &tt.want)
			}
			if kind, _ := errkind.Of(err); kind != errkind.KindVersion {
				t.Errorf("Versions() error kind = %q, want %q", kind, errkind.KindVersion)
			}
		})
	}
}

func TestVersionsPassOnAFailureTheyCantRead(t *testing.T) {
	stderr := []byte("ERROR something else went wrong\n")
	c := terragrunt.Client{Runner: seedVersions(t, versionAnswers{tool: runner.Result{Stderr: stderr}, toolErr: runnertest.Exit(1)})}

	_, err := c.Versions(t.Context(), sampleRoot)

	got, ok := errors.AsType[*terragrunt.Error](err)
	if !ok || got.Said != string(stderr) {
		t.Fatalf("Versions() error = %v, want a *terragrunt.Error saying %q", err, stderr)
	}
	if _, ok := errors.AsType[*terragrunt.VersionError](err); ok {
		t.Errorf("Versions() error = %v, a refusal of the version for a failure that names none", err)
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
