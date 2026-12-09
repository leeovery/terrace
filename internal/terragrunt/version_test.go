package terragrunt_test

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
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

// toolVersionsArgv is the command line of a check of units' tools, its
// files in runDir.
func toolVersionsArgv(runDir string, units []unit.Path) string {
	return runArgv(runDir, units, "--experiment", "optional-dependency-outputs", "--no-dependency-outputs", "--", "version")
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
		{"refuses one not on the PATH", "", runnertest.NotFound("terragrunt"), terragrunt.VersionError{Tool: terragrunt.ToolTerragrunt, Minimum: minimum}},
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

// versionRun is how a scripted check of units' tools goes: what each
// unit's tool says, what Terragrunt writes to its stderr and how it ends,
// and its report, each unit succeeding where it's nil.
type versionRun struct {
	units  []unit.Path
	says   map[unit.Path]string
	log    []byte
	stderr []byte
	report []byte
	// noReport writes none, as a Terragrunt that fails before it runs.
	noReport bool
	err      error
	// logFile is the run's log the check is given; nil, none.
	logFile *os.File
}

// check checks v's units' tools from sampleRoot with c, its runner a fake
// answering as v says.
func (v versionRun) check(t *testing.T, c terragrunt.Client) (map[unit.Path]terragrunt.ToolVersion, *runnertest.Fake, error) {
	t.Helper()
	runDir := t.TempDir()
	run := make([]terragrunt.Unit, len(v.units))
	for i, u := range v.units {
		run[i] = terragrunt.Unit{Path: u}
	}
	log := slices.Clone(v.log)
	for _, u := range v.units {
		if said, ok := v.says[u]; ok {
			log = append(log, versionLine(u.String(), said)...)
		}
	}
	files := map[string][]byte{}
	switch {
	case v.noReport:
	case v.report != nil:
		files[filepath.Join(runDir, "report.json")] = v.report
	default:
		files[filepath.Join(runDir, "report.json")] = succeeded(run)
	}
	fake := runnertest.New()
	fake.SeedStream(sampleRoot, toolVersionsArgv(runDir, v.units), runnertest.Streamed{Files: files, Stdout: log, Stderr: v.stderr, Err: v.err})
	c.Runner = fake
	got, err := c.ToolVersions(t.Context(), terragrunt.RunInput{Root: sampleRoot, Units: run, Dir: runDir, Profile: "acme-prod", LogFile: v.logFile})
	return got, fake, err
}

// versionLine is the log's line of msg, what unit u's version command
// wrote to its stdout.
func versionLine(u, msg string) string {
	return toolLine("stdout", u, []string{"version", "-no-color"}, msg)
}

// A terragrunt --version that fails is a Terragrunt terrace can't run.
func TestTerragruntVersionThatFailsIsOfKindVersion(t *testing.T) {
	_, err := terragruntVersion(t, runner.Result{Stderr: []byte("ERROR  something went wrong\n")}, runnertest.Exit(1))

	if e, ok := errors.AsType[*terragrunt.Error](err); !ok || e.Said != "ERROR  something went wrong\n" || !errors.Is(err, terragrunt.ErrNoVersion) {
		t.Errorf("TerragruntVersion() error = %v, want a *terragrunt.Error saying Terragrunt's words, and ErrNoVersion", err)
	}
	wantKind(t, err, errkind.KindVersion)
}

// A version manager's shim that fails, as mise's or tenv's, says why on
// stdout: the error keeps it, before what went to stderr, each on lines
// of its own.
func TestTerragruntVersionThatFailsKeepsWhatItPrinted(t *testing.T) {
	_, err := terragruntVersion(t, runner.Result{Stdout: []byte("mise ERROR no version of terragrunt is set"), Stderr: []byte("exit\n")}, runnertest.Exit(42))

	if e, ok := errors.AsType[*terragrunt.Error](err); !ok || e.Said != "mise ERROR no version of terragrunt is set\nexit\n" {
		t.Errorf("TerragruntVersion() error = %v, want a *terragrunt.Error saying the shim's stdout, then its stderr", err)
	}
}

func TestToolVersionsReadTheSamplesUnits(t *testing.T) {
	units := production(t)
	v := versionRun{units: unitPaths(units), log: readSample(t, "version/tools.log")}

	got, _, err := v.check(t, terragrunt.Client{})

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

// The check of the units' tools runs before a run exists, and changes
// nothing: it reads Terragrunt through a pipe, writing nothing to a log
// it's given.
func TestToolVersionsReadTerragruntThroughAPipe(t *testing.T) {
	units := production(t)
	log := logFile(t)
	v := versionRun{units: unitPaths(units), log: readSample(t, "version/tools.log"), logFile: log}

	got, _, err := v.check(t, terragrunt.Client{})

	if written := logged(t, log); err != nil || len(got) != len(units) || len(written) != 0 {
		t.Errorf("ToolVersions() = %d units' tools, %v, writing %q to its log, want each of %d units', nothing written", len(got), err, written, len(units))
	}
}

// Each unit names the tool it runs, which may be either, each checked.
func TestToolVersionsReadEachUnitsOwnTool(t *testing.T) {
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	v := versionRun{units: []unit.Path{a, b}, says: map[unit.Path]string{a: "OpenTofu v1.7.0\non darwin_arm64\n", b: "Terraform v1.9.8\non darwin_arm64\n"}}

	got, _, err := v.check(t, terragrunt.Client{})

	want := map[unit.Path]string{a: "OpenTofu 1.7.0", b: "Terraform 1.9.8"}
	for u, w := range want {
		if s := fmt.Sprintf("%s %s", got[u].Tool, got[u].Version); err != nil || s != w {
			t.Errorf("ToolVersions() of %s = %s, %v, want %s", u, s, err, w)
		}
	}
}

// A unit's version is what its version command printed: a hook's output,
// which Terragrunt writes raw, of no unit, its init's, which Terragrunt
// 1.1.6 logs at info, and the unit's stdout from another command are no
// version.
func TestToolVersionsReadTheVersionCommandsOwnOutput(t *testing.T) {
	a := mustPath(t, "acme-prod/a")
	tests := []struct{ name, log string }{
		{"beside a hook's output", "OpenTofu v9.9.9\n"},
		{"beside its init's output", toolLine("info", "acme-prod/a", []string{"init", "-no-color"}, "OpenTofu v9.9.9\n")},
		{"beside another command's stdout", toolLine("stdout", "acme-prod/a", []string{"providers"}, "OpenTofu v9.9.9\n")},
		{"beside its output of no command", logLine("stdout", "acme-prod/a", "OpenTofu v9.9.9\n")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := versionRun{units: []unit.Path{a}, log: []byte(tt.log), says: map[unit.Path]string{a: "OpenTofu v1.12.1\n"}}

			got, _, err := v.check(t, terragrunt.Client{})

			if err != nil || got[a].Version.String() != "1.12.1" {
				t.Errorf("ToolVersions() of %s = %s, %v, want 1.12.1", a, got[a].Version, err)
			}
		})
	}
}

// A unit whose version command didn't succeed, as one whose module
// source can't be fetched, is refused in Terragrunt's and the tool's own
// words: a fault of the estate's config.
func TestToolVersionsRefuseAUnitWhoseVersionCommandFailed(t *testing.T) {
	a, b, c := mustPath(t, "scratch/a"), mustPath(t, "scratch/b"), mustPath(t, "scratch/c")
	v := versionRun{
		units: []unit.Path{a, b, c},
		says:  map[unit.Path]string{c: "OpenTofu v1.12.1\n"},
		log:   []byte(logLine("stderr", "scratch/b", "\nError: Unsupported block type\n")),
		report: reportOf(t,
			map[string]string{"Name": "scratch/a", "Result": "failed", "Reason": "run error",
				"Cause": "downloading source url file:///no/such/module\nerror occurred:\n\n* stat /no/such/module: no such file or directory\n"},
			map[string]string{"Name": "scratch/b", "Result": "failed", "Reason": "run error", "Cause": "exit status 1"},
			map[string]string{"Name": "scratch/c", "Result": "succeeded"}),
		err: runnertest.Exit(1),
	}

	_, _, err := v.check(t, terragrunt.Client{})

	want := map[string]string{
		filepath.Join(sampleRoot, "scratch", "a"): "downloading source url file:///no/such/module",
		filepath.Join(sampleRoot, "scratch", "b"): "exit status 1\n\nError: Unsupported block type",
	}
	joined, ok := errors.AsType[interface {
		error
		Unwrap() []error
	}](err)
	if !ok {
		t.Fatalf("ToolVersions() error = %v, want each failed unit's joined", err)
	}
	for _, e := range joined.Unwrap() {
		got, ok := errors.AsType[*terragrunt.Error](e)
		if !ok || !strings.Contains(got.Said, want[got.Dir]) {
			t.Errorf("ToolVersions() error %v, want a *terragrunt.Error in a failed unit's folder saying what it said", e)
			continue
		}
		delete(want, got.Dir)
	}
	if len(want) != 0 {
		t.Errorf("ToolVersions() error = %v, missing the errors in %v", err, slices.Collect(maps.Keys(want)))
	}
	wantKind(t, err, errkind.KindConfig)
}

// A unit Terragrunt's report says it excluded, by its own exclude block or
// a dependent's exclude_dependencies, runs no tool: it has no version,
// and isn't refused for having none.
func TestToolVersionsLeaveOutTheUnitsTerragruntExcludes(t *testing.T) {
	a, b, c := mustPath(t, "scratch/a"), mustPath(t, "scratch/b"), mustPath(t, "scratch/c")
	v := versionRun{
		units: []unit.Path{a, b, c},
		says:  map[unit.Path]string{c: "OpenTofu v1.12.1\n"},
		report: []byte(`[
			{"Name": "scratch/a", "Result": "excluded", "Reason": "exclude block"},
			{"Name": "scratch/b", "Result": "excluded", "Reason": "exclude block"},
			{"Name": "scratch/c", "Result": "succeeded"}
		]`),
	}

	got, _, err := v.check(t, terragrunt.Client{})

	if err != nil || len(got) != 1 || got[c].Version.String() != "1.12.1" {
		t.Errorf("ToolVersions() = %v, %v, want scratch/c's alone", got, err)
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

			_, _, err := versionRun{units: []unit.Path{a, b}, says: says}.check(t, terragrunt.Client{})

			if got, ok := errors.AsType[*terragrunt.VersionError](err); !ok || *got != tt.want {
				t.Fatalf("ToolVersions() error = %v, want %v", err, &tt.want)
			}
			wantKind(t, err, errkind.KindVersion)
		})
	}
}

// Terragrunt names the unit whose tool it can't find before any runs,
// reporting none; it refuses the experiment the check runs under, or its
// flag, before it writes a report.
func TestToolVersionsPassOnWhatTerragruntSaidOfAFailure(t *testing.T) {
	vpc := mustPath(t, "acme-prod/production/platform/eu-west-1/vpc")
	tests := []struct {
		name     string
		stderr   []byte
		noReport bool
		said     string
		class    error
		kind     errkind.Kind
	}{
		{
			"of a tool it can't find", readSample(t, "version/tool-not-found.log"), false,
			"failed to populate Terraform version for unit", terragrunt.ErrToolNotFound, errkind.KindVersion,
		},
		{
			"of the experiment refused",
			[]byte(`{"level":"error", "msg":"invalid value \"optional-dependency-outputs\" for flag -experiment: allowed experiment(s): oci"}` + "\n"), true,
			"invalid value", terragrunt.ErrRefusedExperiment, errkind.KindVersion,
		},
		{
			"of the experiment's flag refused",
			[]byte(`{"level":"error", "msg":"flag ` + "`-no-dependency-outputs`" + ` is not a Terragrunt flag"}` + "\n"), true,
			"is not a Terragrunt flag", terragrunt.ErrRefusedExperiment, errkind.KindVersion,
		},
		{
			"of a unit's constraint on its tool's version",
			[]byte(`{"level":"error", "msg":"terraform version check failed for unit scratch/tool: The currently installed version of Terraform (1.12.1) is not compatible with the version Terragrunt requires (>= 99.0)."}` + "\n"), false,
			"terraform version check failed", terragrunt.ErrVersionConstraint, errkind.KindVersion,
		},
		{
			"of a unit's constraint on Terragrunt's version",
			[]byte(`{"level":"error", "msg":"terragrunt version check failed for unit scratch/tg: The currently installed version of Terragrunt (1.1.6) is not compatible with the version constraint requiring (>= 99.0)."}` + "\n"), false,
			"terragrunt version check failed", terragrunt.ErrVersionConstraint, errkind.KindVersion,
		},
		{
			"of anything else", []byte(`{"level":"error", "msg":"something else went wrong"}` + "\n"), false,
			"something else went wrong", nil, errkind.KindConfig,
		},
		{
			"before its log began", []byte("flag provided but not defined: -experiment\n"), true,
			"flag provided but not defined", nil, errkind.KindConfig,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := versionRun{units: []unit.Path{vpc}, stderr: tt.stderr, report: []byte(`[]`), noReport: tt.noReport, err: runnertest.Exit(1)}

			_, _, err := v.check(t, terragrunt.Client{})

			if got, ok := errors.AsType[*terragrunt.Error](err); !ok || !strings.Contains(got.Said, tt.said) || strings.Contains(got.Said, `"level"`) {
				t.Errorf("ToolVersions() error = %v, want a *terragrunt.Error saying %q in Terragrunt's own words", err, tt.said)
			}
			if tt.class != nil && !errors.Is(err, tt.class) {
				t.Errorf("ToolVersions() error = %v, want %v", err, tt.class)
			}
			wantKind(t, err, tt.kind)
		})
	}
}

// The check of the units' tools evaluates their config as a plan does, so
// it runs under the run's profile; Terragrunt's own check runs under none.
func TestVersionsRunWithACleanedEnvironment(t *testing.T) {
	a := mustPath(t, "acme-prod/a")
	environ := []string{"PATH=/bin", "TG_FILTER=./x", "AWS_PROFILE=acme-staging"}
	fake := runnertest.New()
	fake.Seed(sampleRoot, terragruntVersionArgs, runner.Result{Stdout: readSample(t, "version/terragrunt.stdout")}, nil)
	if _, err := (terragrunt.Client{Runner: fake, Environ: environ}).TerragruntVersion(t.Context(), sampleRoot); err != nil {
		t.Fatal(err)
	}

	_, tools, err := versionRun{units: []unit.Path{a}, says: map[unit.Path]string{a: "OpenTofu v1.12.1\n"}}.check(t, terragrunt.Client{Environ: environ})

	if err != nil {
		t.Fatal(err)
	}
	ran := map[string][]string{
		"terragrunt's": {"PATH=/bin", "AWS_PROFILE=acme-staging"},
		"the units'":   {"PATH=/bin", "AWS_PROFILE=acme-prod"},
	}
	for whose, cmds := range map[string][]runner.Command{"terragrunt's": fake.Ran(), "the units'": tools.Ran()} {
		if len(cmds) != 1 || !slices.Equal(cmds[0].Env, ran[whose]) {
			t.Errorf("checked %s version with %v, want the environment %q", whose, cmds, ran[whose])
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
