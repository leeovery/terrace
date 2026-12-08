package terragrunt_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runner/runnertest"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// production are the units of acme-prod/production as Discover finds them,
// in the order find lists them: the units the samples' plan ran.
func production(t *testing.T) []terragrunt.Unit {
	t.Helper()
	p := func(s string) unit.Path { return mustPath(t, "acme-prod/production/"+s) }
	stream, vpc := p("data/eu-west-1/stream"), p("platform/eu-west-1/vpc")
	alb, database := p("api/eu-west-1/alb"), p("api/eu-west-1/database")
	return []terragrunt.Unit{
		{Path: stream},
		{Path: vpc},
		{Path: alb, Dependencies: []unit.Path{vpc}},
		{Path: database, Dependencies: []unit.Path{vpc}},
		{Path: p("data/eu-west-1/etl"), Dependencies: []unit.Path{stream}},
		{Path: p("api/eu-west-1/service"), Dependencies: []unit.Path{database}},
		{Path: p("ops/eu-west-1/alarms"), Dependencies: []unit.Path{database}},
		{Path: p("web/eu-west-1/cdn"), Dependencies: []unit.Path{alb}},
	}
}

// withoutEtl are the production units the samples' apply ran.
func withoutEtl(t *testing.T) []terragrunt.Unit {
	t.Helper()
	etl := mustPath(t, "acme-prod/production/data/eu-west-1/etl")
	return slices.DeleteFunc(production(t), func(u terragrunt.Unit) bool { return u.Path == etl })
}

// productionPlans are the plan JSON of each production unit the samples'
// plan saved.
func productionPlans(t *testing.T) map[unit.Path][]byte {
	t.Helper()
	plans := map[unit.Path][]byte{}
	for _, u := range production(t) {
		plans[u.Path] = readSample(t, "plan/production/"+strings.TrimPrefix(u.Path.String(), "acme-prod/production/")+".json")
	}
	return plans
}

// runArgv is the command line of a run of units from sampleRoot whose
// files are in runDir, ending with tail.
func runArgv(runDir string, units []unit.Path, tail ...string) string {
	args := []string{
		"terragrunt", "run", "--all", "--no-filters-file", "--non-interactive", "--no-color",
		"--log-format", "json", "--log-show-abs-paths", "--no-stack-generate", "--report-file", filepath.Join(runDir, "report.json"),
	}
	for _, u := range units {
		f := "./" + u.String()
		if u.IsRoot() {
			f = "."
		}
		args = append(args, "--filter", f)
	}
	return strings.Join(append(args, tail...), " ")
}

// script is how a scripted Terragrunt run of units goes: the log it
// writes, the report it leaves, the plans it saves, and how it ends.
type script struct {
	units []terragrunt.Unit
	log   []byte
	// stderr is written after log, through the same pipe.
	stderr []byte
	// report is the report it writes; nil writes none.
	report []byte
	// files are other files the run writes, by their path from its folder.
	files map[string][]byte
	// saved are each unit's plan JSON a plan saves, a plan file beside it.
	saved map[unit.Path][]byte
	// rendered are the units' configs as render --json gives them, for
	// those whose plan read mock outputs, each render saying renderSaid
	// to its stderr and ending with renderErr.
	rendered   map[unit.Path][]byte
	renderSaid []byte
	renderErr  error
	// started are the ids Terragrunt starts with.
	started runner.Started
	ending  runner.Ending
	err     error
}

func (s script) streamed(runDir string) runnertest.Streamed {
	files := map[string][]byte{}
	if s.report != nil {
		files[filepath.Join(runDir, "report.json")] = s.report
	}
	for rel, data := range s.files {
		files[filepath.Join(runDir, rel)] = data
	}
	for u, plan := range s.saved {
		p := terragrunt.SavedPlanOf(terragrunt.PlanDir(runDir), u)
		files[p.File] = []byte("a saved plan of " + u.String())
		files[p.JSON] = plan
	}
	return runnertest.Streamed{Started: s.started, Files: files, Stdout: s.log, Stderr: s.stderr, Ending: s.ending, Err: s.err}
}

// prepared is in for a run of s's units from sampleRoot, its files and its
// log in a folder of the test's own where in names none.
func (s script) prepared(t *testing.T, in terragrunt.RunInput) terragrunt.RunInput {
	t.Helper()
	in.Root, in.Units = sampleRoot, s.units
	if in.Dir == "" {
		in.Dir = t.TempDir()
	}
	if in.LogFile == nil {
		in.LogFile = logFile(t)
	}
	return in
}

// plan plans s's units as in says, Terragrunt running as s says.
func (s script) plan(t *testing.T, in terragrunt.RunInput) (terragrunt.Outcome, error) {
	t.Helper()
	got, _, err := s.planned(t, terragrunt.PlanInput{RunInput: in})
	return got, err
}

// planned plans s's units as in says, Terragrunt running and rendering
// their configs as s says, and gives the fake it ran.
func (s script) planned(t *testing.T, in terragrunt.PlanInput) (terragrunt.Outcome, *runnertest.Fake, error) {
	t.Helper()
	in.RunInput = s.prepared(t, in.RunInput)
	planDir := terragrunt.PlanDir(in.Dir)
	tool := []string{"--", "plan"}
	if in.Destroy {
		tool = append(tool, "-destroy")
	}
	fake := runnertest.New()
	fake.SeedStream(sampleRoot, runArgv(in.Dir, unitPaths(s.units), slices.Concat([]string{"--out-dir", planDir, "--json-out-dir", planDir}, tool)...), s.streamed(in.Dir))
	for u, config := range s.rendered {
		fake.Seed(filepath.Join(sampleRoot, filepath.FromSlash(u.String())), renderArgv, runner.Result{Stdout: config, Stderr: s.renderSaid}, s.renderErr)
	}
	got, err := terragrunt.Client{Runner: fake}.Plan(t.Context(), in)
	return got, fake, err
}

// renderArgv is the command line of a render of a unit's config.
const renderArgv = "terragrunt render --json --non-interactive --no-color --experiment optional-dependency-outputs --no-dependency-outputs"

// apply applies s's units' saved plans, a reviewed plan's, as in says,
// Terragrunt running as s says.
func (s script) apply(t *testing.T, in terragrunt.RunInput) (terragrunt.Outcome, error) {
	t.Helper()
	in = s.prepared(t, in)
	plans := reviewedPlans(t, config.VerbApply, unitPaths(s.units)...)
	fake := runnertest.New()
	fake.SeedStream(sampleRoot, runArgv(in.Dir, unitPaths(s.units), "--out-dir", plans, "--", "apply"), s.streamed(in.Dir))
	return terragrunt.Client{Runner: fake}.Apply(t.Context(), terragrunt.ApplyInput{RunInput: in, Verb: config.VerbApply, Plans: plans})
}

// planDestroy plans the destruction of s's units as in says, Terragrunt
// running as s says.
func (s script) planDestroy(t *testing.T, in terragrunt.RunInput) (terragrunt.Outcome, error) {
	t.Helper()
	got, _, err := s.planned(t, terragrunt.PlanInput{RunInput: in, Destroy: true})
	return got, err
}

// destroy destroys s's units as in says, with no plan, Terragrunt running
// as s says.
func (s script) destroy(t *testing.T, in terragrunt.RunInput) (terragrunt.Outcome, error) {
	t.Helper()
	in = s.prepared(t, in)
	fake := runnertest.New()
	fake.SeedStream(sampleRoot, runArgv(in.Dir, unitPaths(s.units), "--", "destroy"), s.streamed(in.Dir))
	return terragrunt.Client{Runner: fake}.Apply(t.Context(), terragrunt.ApplyInput{RunInput: in, Verb: config.VerbDestroy})
}

// reviewedPlans is a folder of the test's own holding what a reviewed
// plan of units leaves for verb: each one's plan file to apply, or a
// destroy's plan JSON alone.
func reviewedPlans(t *testing.T, verb config.Verb, units ...unit.Path) string {
	t.Helper()
	plans := terragrunt.PlanDir(t.TempDir())
	for _, u := range units {
		plan := terragrunt.SavedPlanOf(plans, u)
		if verb == config.VerbDestroy {
			writeEmpty(t, plan.JSON)
		} else {
			writeEmpty(t, plan.File)
		}
	}
	return plans
}

// planOfProduction is the samples' plan of production, in which etl reads
// its dependency's mock outputs.
func planOfProduction(t *testing.T) script {
	t.Helper()
	return script{
		units: production(t), log: readSample(t, "plan/production.log"), report: readSample(t, "plan/production.report.json"), saved: productionPlans(t),
		rendered: map[unit.Path][]byte{mustPath(t, "acme-prod/production/data/eu-west-1/etl"): readSample(t, "render/etl.json")},
	}
}

// applyOfProduction is the samples' apply of production's saved plans,
// with its database's apply failing.
func applyOfProduction(t *testing.T) script {
	t.Helper()
	return script{units: withoutEtl(t), log: readSample(t, "apply/production-fail.log"), report: readSample(t, "apply/production-fail.report.json")}
}

// chain are the units at paths as Discover finds them, each depending on
// the one before it.
func chain(paths ...unit.Path) []terragrunt.Unit {
	units := make([]terragrunt.Unit, len(paths))
	for i, p := range paths {
		units[i] = terragrunt.Unit{Path: p}
		if i > 0 {
			units[i].Dependencies = []unit.Path{paths[i-1]}
		}
	}
	return units
}

func resultsByUnit(results []terragrunt.Result) map[unit.Path]terragrunt.Result {
	by := map[unit.Path]terragrunt.Result{}
	for _, r := range results {
		by[r.Unit] = r
	}
	return by
}

// The command line every run starts with, its folder as <run>.
const runFlags = "terragrunt run --all --no-filters-file --non-interactive --no-color --log-format json --log-show-abs-paths --no-stack-generate --report-file <run>/report.json"

// ranAsWanted checks that fake ran want alone, its folder <run> as runDir,
// from sampleRoot.
func ranAsWanted(t *testing.T, fake *runnertest.Fake, runDir, want string, err error) {
	t.Helper()
	want = strings.ReplaceAll(want, "<run>", runDir)
	if ran := fake.Ran(); err != nil || len(ran) != 1 || ran[0].Dir != sampleRoot || ran[0].String() != want {
		t.Errorf("ran %v, %v, want %q in %s", ran, err, want, sampleRoot)
	}
}

// succeeded is a report of units each succeeding, named as Terragrunt
// names them from sampleRoot.
func succeeded(units []terragrunt.Unit) []byte {
	rows := make([]string, len(units))
	for i, u := range units {
		name := u.Path.String()
		if u.Path.IsRoot() {
			name = filepath.Base(sampleRoot)
		}
		rows[i] = `{"Name": "` + name + `", "Result": "succeeded"}`
	}
	return []byte("[" + strings.Join(rows, ", ") + "]")
}

// seedRun answers want, its folder <run> as runDir, with a run of units
// each succeeding.
func seedRun(runDir, want string, units []terragrunt.Unit) *runnertest.Fake {
	fake := runnertest.New()
	fake.SeedStream(sampleRoot, strings.ReplaceAll(want, "<run>", runDir), runnertest.Streamed{
		Files: map[string][]byte{filepath.Join(runDir, "report.json"): succeeded(units)},
	})
	return fake
}

func TestPlanRunsTerragruntFromTheRoot(t *testing.T) {
	ab := []terragrunt.Unit{{Path: mustPath(t, "acme-prod/a")}, {Path: mustPath(t, "acme-prod/b")}}
	const flags = runFlags
	const outDirs = "--out-dir <run>/plans --json-out-dir <run>/plans"
	tests := []struct {
		name string
		in   terragrunt.PlanInput
		want string
	}{
		{
			"plans each unit, its plan saved in its folder",
			terragrunt.PlanInput{Units: ab},
			flags + " --filter ./acme-prod/a --filter ./acme-prod/b " + outDirs + " -- plan",
		},
		{
			"plans a destroy with the tiers' plan arguments",
			terragrunt.PlanInput{Units: ab, Destroy: true, Args: []string{"-refresh=false", "-lock-timeout=5m"}},
			flags + " --filter ./acme-prod/a --filter ./acme-prod/b " + outDirs + " -- plan -destroy -refresh=false -lock-timeout=5m",
		},
		{
			"caps the units run at once and maps sources to checkouts",
			terragrunt.PlanInput{
				Units:       ab,
				Parallelism: 4,
				SourceMap:   map[string]string{"git::https://example.com/modules.git": "/src/modules", "../catalog": "/src/catalog"}},
			flags + " --parallelism 4 --source-map ../catalog=/src/catalog --source-map git::https://example.com/modules.git=/src/modules" +
				" --filter ./acme-prod/a --filter ./acme-prod/b " + outDirs + " -- plan",
		},
		{
			"names the root's unit by the root",
			terragrunt.PlanInput{Units: []terragrunt.Unit{{Path: unit.Root()}}},
			flags + " --filter . " + outDirs + " -- plan",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runDir := t.TempDir()
			fake := seedRun(runDir, tt.want, tt.in.Units)
			tt.in.Root, tt.in.Dir, tt.in.LogFile = sampleRoot, runDir, logFile(t)

			_, err := terragrunt.Client{Runner: fake}.Plan(t.Context(), tt.in)

			ranAsWanted(t, fake, runDir, tt.want, err)
		})
	}
}

// Terragrunt applies saved plans dependencies first, the wrong way round
// for a destroy, so a destroy never applies its own, running Terragrunt's
// destroy of the units its plan reviewed (decision 49).
func TestApplyRunsTerragruntFromTheRoot(t *testing.T) {
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	ab := []terragrunt.Unit{{Path: a}, {Path: b}}
	const filters = " --filter ./acme-prod/a --filter ./acme-prod/b"
	tests := []struct {
		name     string
		verb     config.Verb
		reviewed bool
		want     string
	}{
		{"applies the reviewed plan's saved plans", config.VerbApply, true, runFlags + filters + " --out-dir <plans> -- apply"},
		{"applies with no plan phase", config.VerbApply, false, runFlags + filters + " -- apply"},
		{"destroys the units the plan reviewed, dependents first", config.VerbDestroy, true, runFlags + filters + " -- destroy"},
		{"destroys, dependents first, with no plan phase", config.VerbDestroy, false, runFlags + filters + " -- destroy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runDir := t.TempDir()
			var plans string
			if tt.reviewed {
				plans = reviewedPlans(t, tt.verb, a, b)
			}
			want := strings.ReplaceAll(tt.want, "<plans>", plans)
			fake := seedRun(runDir, want, ab)
			in := terragrunt.ApplyInput{Root: sampleRoot, Units: ab, Dir: runDir, Verb: tt.verb, Plans: plans, LogFile: logFile(t)}

			_, err := terragrunt.Client{Runner: fake}.Apply(t.Context(), in)

			ranAsWanted(t, fake, runDir, want, err)
		})
	}
}

// Terragrunt applies and destroys units a reviewed plan left out, as one
// an exclude block leaves out of plans alone, or whose plan failed: a run
// of a unit with nothing reviewed of it is refused before anything runs.
// A destroy's plan keeps no plan file, so a folder holding one is no
// destroy's review.
func TestApplyRefusesAUnitItsPlanDidntReview(t *testing.T) {
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	fileOnly := func(p terragrunt.SavedPlan) []string { return []string{p.File} }
	jsonOnly := func(p terragrunt.SavedPlan) []string { return []string{p.JSON} }
	both := func(p terragrunt.SavedPlan) []string { return []string{p.File, p.JSON} }
	tests := []struct {
		name string
		verb config.Verb
		// bLeft is what the plan left of b: its plan file, its JSON, both,
		// or nothing.
		bLeft func(terragrunt.SavedPlan) []string
	}{
		{"applies none with no saved plan", config.VerbApply, nil},
		{"applies none with a destroy's JSON alone", config.VerbApply, jsonOnly},
		{"destroys none with no plan JSON", config.VerbDestroy, fileOnly},
		{"destroys none from an apply's plan", config.VerbDestroy, both},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := runnertest.New()
			plans := reviewedPlans(t, tt.verb, a)
			if tt.bLeft != nil {
				for _, f := range tt.bLeft(terragrunt.SavedPlanOf(plans, b)) {
					writeEmpty(t, f)
				}
			}
			in := terragrunt.ApplyInput{Root: sampleRoot, Units: []terragrunt.Unit{{Path: a}, {Path: b}}, Dir: t.TempDir(), Verb: tt.verb, Plans: plans, LogFile: logFile(t)}

			_, err := terragrunt.Client{Runner: fake}.Apply(t.Context(), in)

			if got, ok := errors.AsType[*terragrunt.UnreviewedError](err); !ok || got.Plans != plans || !slices.Equal(got.Units, []unit.Path{b}) || len(fake.Ran()) != 0 {
				t.Errorf("Apply(%s of a and b) from %s = %v, running %v, want an UnreviewedError of b, nothing run", tt.verb, plans, err, fake.Ran())
			}
			wantKind(t, err, errkind.KindState)
		})
	}
}

func TestApplyRefusesAVerbOtherThanApplyOrDestroy(t *testing.T) {
	for _, verb := range []config.Verb{config.VerbPlan, config.VerbOutput, ""} {
		t.Run(string(verb), func(t *testing.T) {
			fake := runnertest.New()
			in := terragrunt.ApplyInput{Root: sampleRoot, Units: production(t), Dir: t.TempDir(), Verb: verb, LogFile: logFile(t)}

			_, err := terragrunt.Client{Runner: fake}.Apply(t.Context(), in)

			if !errors.Is(err, terragrunt.ErrNotAVerbToApply) || len(fake.Ran()) != 0 {
				t.Errorf("Apply(%q) = %v, running %v, want ErrNotAVerbToApply, nothing run", verb, err, fake.Ran())
			}
		})
	}
}

func TestRunRefusesARunOfNoUnits(t *testing.T) {
	fake := runnertest.New()

	_, err := terragrunt.Client{Runner: fake}.Plan(t.Context(), terragrunt.PlanInput{Root: sampleRoot, Dir: t.TempDir(), LogFile: logFile(t)})

	if !errors.Is(err, terragrunt.ErrNothingToRun) || len(fake.Ran()) != 0 {
		t.Errorf("Plan(no units) = %v, running %v, want ErrNothingToRun, nothing run", err, fake.Ran())
	}
}

// A unit whose path a filter reads as more than a path can't be named
// alone, so a run of it might run others.
func TestRunRefusesAUnitNoFilterNamesAlone(t *testing.T) {
	for _, p := range []string{"a/b*", "a/b?", "a/[b]", "a/{b}", "a/b|c", "a/!b", "a/^b", "a/b=c", "a/b,c", "a/b...c"} {
		t.Run(p, func(t *testing.T) {
			fake := runnertest.New()
			in := terragrunt.RunInput{Root: sampleRoot, Units: []terragrunt.Unit{{Path: mustPath(t, p)}}, Dir: t.TempDir(), LogFile: logFile(t)}

			_, err := terragrunt.Client{Runner: fake}.Plan(t.Context(), terragrunt.PlanInput{RunInput: in})

			if !errors.Is(err, terragrunt.ErrUnfilterable) || len(fake.Ran()) != 0 {
				t.Errorf("Plan(%s) = %v, running %v, want ErrUnfilterable, nothing run", p, err, fake.Ran())
			}
		})
	}
}

func TestRunGetsTheEnvironmentCleanedForItsProfile(t *testing.T) {
	runDir := t.TempDir()
	units := []terragrunt.Unit{{Path: mustPath(t, "acme-prod/a")}}
	fake := seedRun(runDir, runFlags+" --filter ./acme-prod/a -- apply", units)
	c := terragrunt.Client{Runner: fake, Environ: []string{"PATH=/bin", "AWS_ACCESS_KEY_ID=AKIA", "TG_FILTER=./b"}}

	got, err := c.Apply(t.Context(), terragrunt.ApplyInput{
		Root: sampleRoot, Units: units, Dir: runDir, Profile: "acme-prod",
		Verb: config.VerbApply, LogFile: logFile(t),
	})

	want := []string{"PATH=/bin", "AWS_PROFILE=acme-prod"}
	if ran := fake.Ran(); err != nil || len(ran) != 1 || !slices.Equal(ran[0].Env, want) {
		t.Errorf("Apply() ran %v, %v, want it run with %q", ran, err, want)
	}
	if want := []string{"AWS_ACCESS_KEY_ID", "TG_FILTER"}; !slices.Equal(got.Removed, want) {
		t.Errorf("Apply() says it removed %q, want %q for the run's record", got.Removed, want)
	}
}

// 6.1.1: an apply given keys runs with them in its profile's place.
func TestAnApplyGivenKeysRunsWithThemAndNoProfile(t *testing.T) {
	runDir := t.TempDir()
	units := []terragrunt.Unit{{Path: mustPath(t, "acme-prod/a")}}
	fake := seedRun(runDir, runFlags+" --filter ./acme-prod/a -- apply", units)
	c := terragrunt.Client{Runner: fake, Environ: []string{"PATH=/bin", "AWS_PROFILE=acme-shared"}}
	keys := cloud.NewKeys("ASIADELETE", "delete-secret", "delete-token", time.Now().Add(time.Hour))

	_, err := c.Apply(t.Context(), terragrunt.ApplyInput{
		Root: sampleRoot, Units: units, Dir: runDir, Profile: "acme-prod", Keyed: &terragrunt.Keyed{Keys: keys},
		Verb: config.VerbApply, LogFile: logFile(t),
	})

	want := []string{"PATH=/bin", "AWS_ACCESS_KEY_ID=ASIADELETE", "AWS_SECRET_ACCESS_KEY=delete-secret", "AWS_SESSION_TOKEN=delete-token"}
	if ran := fake.Ran(); err != nil || len(ran) != 1 || !slices.Equal(ran[0].Env, want) {
		t.Errorf("Apply() ran %v, %v, want it run with the keys alone", ran, err)
	}
}

func TestPlanFindsEachUnitsSavedPlan(t *testing.T) {
	s := planOfProduction(t)
	cdn := mustPath(t, "acme-prod/production/web/eu-west-1/cdn")
	delete(s.saved, cdn)
	runDir := t.TempDir()

	got, err := s.plan(t, terragrunt.RunInput{Dir: runDir})

	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	want := map[unit.Path]terragrunt.SavedPlan{}
	for u := range s.saved {
		want[u] = terragrunt.SavedPlanOf(terragrunt.PlanDir(runDir), u)
	}
	if got.PlanDir != terragrunt.PlanDir(runDir) || !maps.Equal(got.Plans, want) {
		t.Errorf("Plan() saved plans in %s: %v, want in %s, %s's left out: %v", got.PlanDir, got.Plans, terragrunt.PlanDir(runDir), cdn, want)
	}
}

// A plan's folder holds its own plans alone: whatever an earlier plan
// left there, for a unit of the run that saves none this time or for one
// of no unit of it, is gone before Terragrunt runs.
func TestPlanClearsItsWholeFolderFirst(t *testing.T) {
	s := planOfProduction(t)
	cdn := mustPath(t, "acme-prod/production/web/eu-west-1/cdn")
	delete(s.saved, cdn)
	runDir := t.TempDir()
	planDir := terragrunt.PlanDir(runDir)
	earlier := terragrunt.SavedPlanOf(planDir, cdn)
	other := terragrunt.SavedPlanOf(planDir, mustPath(t, "acme-staging/app"))
	stray := filepath.Join(planDir, "stray")
	for _, f := range []string{earlier.File, earlier.JSON, other.File, other.JSON, stray} {
		writeEmpty(t, f)
	}

	got, err := s.plan(t, terragrunt.RunInput{Dir: runDir})

	if _, kept := got.Plans[cdn]; err != nil || kept {
		t.Errorf("Plan() = %v, %s's plan kept %v, want none", err, cdn, kept)
	}
	for _, f := range []string{earlier.File, earlier.JSON, other.File, other.JSON, stray} {
		if _, err := os.Lstat(f); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Plan() left %s an earlier plan left, want it gone", f)
		}
	}
}

// A destroy's plan is the summary approved before Terragrunt's destroy,
// which runs with no plan: arguments that narrow what it plans would
// approve less than it destroys, so are refused before anything runs.
func TestPlanOfADestroyRefusesArgsThatNarrowIt(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"a target", []string{"-lock-timeout=5m", "-target=aws_s3_bucket.logs"}, []string{"-target=aws_s3_bucket.logs"}},
		{"a target given apart", []string{"-target", "aws_s3_bucket.logs"}, []string{"-target", "aws_s3_bucket.logs"}},
		{"an exclusion by two dashes", []string{"--exclude=module.cdn"}, []string{"--exclude=module.cdn"}},
		{"targets from a file", []string{"-target-file=targets.txt"}, []string{"-target-file=targets.txt"}},
		{"exclusions from a file", []string{"-exclude-file", "skip.txt"}, []string{"-exclude-file", "skip.txt"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := runnertest.New()
			in := terragrunt.PlanInput{Root: sampleRoot, Units: production(t), Dir: t.TempDir(), Destroy: true, Args: tt.args, LogFile: logFile(t)}

			_, err := terragrunt.Client{Runner: fake}.Plan(t.Context(), in)

			if e, ok := errors.AsType[*terragrunt.NarrowedDestroyError](err); !ok || !slices.Equal(e.Args, tt.want) || len(fake.Ran()) != 0 {
				t.Errorf("Plan(destroy, %q) = %v, ran %v, want a NarrowedDestroyError of %q, nothing run", tt.args, err, fake.Ran(), tt.want)
			}
			wantKind(t, err, errkind.KindConfig)
		})
	}
}

// A plan that isn't a destroy's narrows as its arguments say, and a
// destroy's takes arguments that narrow nothing.
func TestPlanTakesArgsThatNarrowNoDestroy(t *testing.T) {
	tests := []struct {
		name    string
		destroy bool
		args    []string
	}{
		{"a plan's target", false, []string{"-target=aws_s3_bucket.logs"}},
		{"a destroy's lock timeout", true, []string{"-lock-timeout=5m", "-var", "note=-target"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := planOfProduction(t)
			in := s.prepared(t, terragrunt.RunInput{})
			planDir := terragrunt.PlanDir(in.Dir)
			tool := []string{"--", "plan"}
			if tt.destroy {
				tool = append(tool, "-destroy")
			}
			fake := runnertest.New()
			fake.SeedStream(sampleRoot, runArgv(in.Dir, unitPaths(s.units), slices.Concat([]string{"--out-dir", planDir, "--json-out-dir", planDir}, tool, tt.args)...), s.streamed(in.Dir))
			for u, config := range s.rendered {
				fake.Seed(filepath.Join(sampleRoot, filepath.FromSlash(u.String())), renderArgv, runner.Result{Stdout: config}, nil)
			}

			_, err := terragrunt.Client{Runner: fake}.Plan(t.Context(), terragrunt.PlanInput{RunInput: in, Destroy: tt.destroy, Args: tt.args})

			if err != nil {
				t.Errorf("Plan(destroy %v, %q) = %v, want it run", tt.destroy, tt.args, err)
			}
		})
	}
}

func regularFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// A unit's plan is for applying only where it succeeded: a failed unit's,
// and one whose error was ignored, which Terragrunt reports succeeded,
// saved nothing to apply, whatever files it left, which go, so the plans'
// folder holds what was reviewed alone.
func TestPlanSavesPlansOnlyOfTheUnitsThatSucceeded(t *testing.T) {
	for _, destroy := range []bool{false, true} {
		t.Run(fmt.Sprintf("destroy %v", destroy), func(t *testing.T) {
			a, b, c := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b"), mustPath(t, "acme-prod/c")
			s := script{
				units: []terragrunt.Unit{{Path: a}, {Path: b}, {Path: c}},
				report: []byte(`[{"Name": "acme-prod/a", "Result": "succeeded"},
					{"Name": "acme-prod/b", "Result": "succeeded", "Reason": "error ignored", "Cause": "all"},
					{"Name": "acme-prod/c", "Result": "failed", "Reason": "run error", "Cause": "exit status 1"}]`),
				saved: map[unit.Path][]byte{a: []byte(`{}`), b: []byte(`{}`), c: []byte(`{}`)},
				err:   runnertest.Exit(1),
			}

			got, _, err := s.planned(t, terragrunt.PlanInput{Destroy: destroy})

			if _, ok := got.Plans[a]; err != nil || len(got.Plans) != 1 || !ok {
				t.Errorf("Plan() saved %v, %v, want %s's alone", got.Plans, err, a)
			}
			for _, u := range []unit.Path{b, c} {
				if left := terragrunt.SavedPlanOf(got.PlanDir, u); regularFile(left.File) || regularFile(left.JSON) {
					t.Errorf("Plan() left %s's plan files in %s, want them gone", u, got.PlanDir)
				}
			}
			if r := resultsByUnit(got.Results)[b]; r.Status != terragrunt.StatusErrorIgnored || r.Cause != "all" {
				t.Errorf("Plan() result of %s = %s for %q, want its error ignored by the rule all", b, r.Status, r.Cause)
			}
		})
	}
}

// A destroy's plan is the summary a person approves, never applied
// (decision 49): its plan files go once Terragrunt has written their JSON,
// which is kept.
func TestPlanOfADestroyKeepsTheJSONAlone(t *testing.T) {
	s := planOfProduction(t)
	runDir := t.TempDir()
	planDir := terragrunt.PlanDir(runDir)

	got, _, err := s.planned(t, terragrunt.PlanInput{Dir: runDir, Destroy: true})

	if err != nil || len(got.Plans) != len(s.units) {
		t.Fatalf("Plan(destroy) = %d plans, %v, want each unit's", len(got.Plans), err)
	}
	for u, p := range got.Plans {
		saved := terragrunt.SavedPlanOf(planDir, u)
		if p.File != "" || regularFile(saved.File) || p.JSON != saved.JSON || !regularFile(saved.JSON) {
			t.Errorf("Plan(destroy) saved %s's as %+v, its plan file there %v, want its JSON alone", u, p, regularFile(saved.File))
		}
	}
}

func TestPlanReadsEachUnitsResultFromTheReport(t *testing.T) {
	got, err := planOfProduction(t).plan(t, terragrunt.RunInput{})

	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	ran := resultsByUnit(got.Results)
	for _, u := range production(t) {
		r, ok := ran[u.Path]
		if !ok || r.Status != terragrunt.StatusSucceeded || r.Started.IsZero() || r.Ended.Before(r.Started) {
			t.Errorf("Plan() result of %s = %+v, want it succeeded, started and ended", u.Path, r)
		}
	}
	if len(got.Results) != len(production(t)) {
		t.Errorf("Plan() gave %d results, want one for each of %d units", len(got.Results), len(production(t)))
	}
}

func TestPlanNotesTheMockOutputsAUnitRead(t *testing.T) {
	etl, stream := mustPath(t, "acme-prod/production/data/eu-west-1/etl"), mustPath(t, "acme-prod/production/data/eu-west-1/stream")

	got, err := planOfProduction(t).plan(t, terragrunt.RunInput{})

	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	for _, r := range got.Results {
		var want []unit.Path
		if r.Unit == etl {
			want = []unit.Path{stream}
		}
		if !slices.Equal(r.MockFrom, want) {
			t.Errorf("Plan() result of %s read mock outputs of %v, want %v", r.Unit, r.MockFrom, want)
		}
	}
}

// Terragrunt warns of mock outputs read from a dependency whose outputs
// a unit skips, which it reads none of: as Terragrunt renders the unit's
// config, a dependency every block of which skips its outputs is no mock
// read. The render runs in the unit's folder under the plan's profile.
func TestPlanDropsTheMocksOfADependencyWhoseOutputsAreSkipped(t *testing.T) {
	etl, stream := mustPath(t, "acme-prod/production/data/eu-west-1/etl"), mustPath(t, "acme-prod/production/data/eu-west-1/stream")
	block := func(name, path, skip string) string {
		return `"` + name + `": {"config_path": "` + path + `", "skip": ` + skip + `}`
	}
	tests := []struct {
		name   string
		blocks string
		want   []unit.Path
	}{
		{"drops one skipped", block("stream", "../stream", "true"), nil},
		{"drops one named by its config file", block("stream", sampleRoot+"/acme-prod/production/data/eu-west-1/stream/terragrunt.hcl", "true"), nil},
		{"keeps one read", block("stream", "../stream", "false"), []unit.Path{stream}},
		{"keeps one also read by another block", block("stream", "../stream", "true") + ", " + block("again", "../stream/terragrunt.hcl", "null"), []unit.Path{stream}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := planOfProduction(t)
			s.rendered[etl] = []byte(`{"dependency": {` + tt.blocks + `}}`)

			got, fake, err := s.planned(t, terragrunt.PlanInput{Profile: "acme-prod"})

			if r := resultsByUnit(got.Results)[etl]; err != nil || !slices.Equal(r.MockFrom, tt.want) {
				t.Errorf("Plan() = %s read mock outputs of %v, %v, want %v", etl, r.MockFrom, err, tt.want)
			}
			if render := fake.Ran()[1]; !slices.Contains(render.Env, "AWS_PROFILE=acme-prod") {
				t.Errorf("Plan() rendered %s's config with %q, want the plan's profile", etl, render.Env)
			}
		})
	}
}

// A unit whose config can't be rendered keeps every mock read Terragrunt
// warned of, and the plan says why.
func TestPlanKeepsTheMocksOfAUnitItCantRender(t *testing.T) {
	etl, stream := mustPath(t, "acme-prod/production/data/eu-west-1/etl"), mustPath(t, "acme-prod/production/data/eu-west-1/stream")
	failed := runnertest.Exit(1)
	refused := []byte(`ERROR  invalid value "optional-dependency-outputs" for flag -experiment: allowed experiment(s): oci` + "\n")
	tests := []struct {
		name      string
		rendered  []byte
		said      []byte
		renderErr error
		want      error
		kind      errkind.Kind
	}{
		{"of a render that isn't JSON", []byte("text"), nil, nil, terragrunt.ErrUnreadableRender, errkind.KindVersion},
		{"of a render that failed", nil, []byte("ERROR  something went wrong\n"), failed, failed, errkind.KindConfig},
		{"of a render refusing the experiment", nil, refused, failed, terragrunt.ErrRefusedExperiment, errkind.KindVersion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := planOfProduction(t)
			s.rendered[etl], s.renderSaid, s.renderErr = tt.rendered, tt.said, tt.renderErr

			got, err := s.plan(t, terragrunt.RunInput{})

			if r := resultsByUnit(got.Results)[etl]; !errors.Is(err, tt.want) || !slices.Equal(r.MockFrom, []unit.Path{stream}) {
				t.Errorf("Plan() = %s read mock outputs of %v, %v, want %s's, and %v", etl, r.MockFrom, err, stream, tt.want)
			}
			wantKind(t, err, tt.kind)
		})
	}
}

func TestRunStreamsEachLineAsEventsNamingItsUnit(t *testing.T) {
	var events []terragrunt.Event
	units := unitPaths(production(t))

	_, err := planOfProduction(t).plan(t, terragrunt.RunInput{Events: func(e terragrunt.Event) { events = append(events, e) }})

	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	kinds := map[terragrunt.EventKind]int{}
	for _, e := range events {
		kinds[e.Kind]++
		if strings.Contains(e.Text, "\n") {
			t.Errorf("Plan() streamed %q, more than a line", e.Text)
		}
		if e.Kind == terragrunt.EventOutput && !slices.Contains(units, e.Unit) {
			t.Errorf("Plan() streamed %s's output %q, want it named by a unit of the run", e.Unit, e.Text)
		}
	}
	if kinds[terragrunt.EventOutput] == 0 || kinds[terragrunt.EventLog] == 0 || kinds[terragrunt.EventText] == 0 || kinds[terragrunt.EventMockOutputs] != 1 {
		t.Errorf("Plan() streamed events of kinds %v, want output, Terragrunt's own, its summary's text and one of mock outputs", kinds)
	}
}

// Terragrunt's retry warning is a unit's retry where it names the unit:
// one of no unit is a line of Terragrunt's own, no unit's retry.
func TestRunStreamsARetryOfNoUnitAsTerragruntsOwnLine(t *testing.T) {
	a := mustPath(t, "acme-prod/a")
	s := script{
		units:  []terragrunt.Unit{{Path: a}},
		log:    []byte(`{"level": "warn", "msg": "Encountered retryable error: any"}` + "\n"),
		report: []byte(`[{"Name": "acme-prod/a", "Result": "succeeded"}]`),
	}
	var kinds []terragrunt.EventKind

	_, err := s.plan(t, terragrunt.RunInput{Events: func(e terragrunt.Event) { kinds = append(kinds, e.Kind) }})

	if err != nil || !slices.Equal(kinds, []terragrunt.EventKind{terragrunt.EventLog}) {
		t.Errorf("Plan() = %v, streamed events of kinds %v, want one of Terragrunt's own", err, kinds)
	}
}

// A plan and an apply have Terragrunt write its output to the run's log,
// as Terragrunt wrote it, both its streams in the order written, after
// what the log held: an earlier phase's.
func TestRunWritesTheLogAsTerragruntWroteIt(t *testing.T) {
	s := planOfProduction(t)
	s.stderr = []byte("a line of Terragrunt's stderr\n")
	const held = "a line an earlier phase wrote\n"
	tests := []struct {
		name string
		run  func(script, *testing.T, terragrunt.RunInput) (terragrunt.Outcome, error)
	}{
		{"a plan", script.plan},
		{"a destroy's plan", script.planDestroy},
		{"an apply of a plan", script.apply},
		{"a destroy", script.destroy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			log := logFile(t)
			if _, err := log.WriteString(held); err != nil {
				t.Fatal(err)
			}

			_, err := tt.run(s, t, terragrunt.RunInput{LogFile: log})

			if got, want := logged(t, log), held+string(s.log)+string(s.stderr); err != nil || string(got) != want {
				t.Errorf("%s wrote a log of %d bytes, %v, want the %d it held, then the %d Terragrunt wrote", tt.name, len(got), err, len(held), len(want)-len(held))
			}
		})
	}
}

// A plan or an apply given no log would have Terragrunt write through a
// pipe, which would end it, and the OpenTofu it runs, should terrace die:
// it's refused before anything runs.
func TestRunRefusesAPlanOrAnApplyWithNoLogFile(t *testing.T) {
	tests := []struct {
		name string
		run  func(context.Context, terragrunt.Client, terragrunt.RunInput) error
	}{
		{"a plan", func(ctx context.Context, c terragrunt.Client, in terragrunt.RunInput) error {
			_, err := c.Plan(ctx, terragrunt.PlanInput{RunInput: in})
			return err
		}},
		{"an apply", func(ctx context.Context, c terragrunt.Client, in terragrunt.RunInput) error {
			_, err := c.Apply(ctx, terragrunt.ApplyInput{RunInput: in, Verb: config.VerbApply})
			return err
		}},
		{"a destroy", func(ctx context.Context, c terragrunt.Client, in terragrunt.RunInput) error {
			_, err := c.Apply(ctx, terragrunt.ApplyInput{RunInput: in, Verb: config.VerbDestroy})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := runnertest.New()
			in := terragrunt.RunInput{Root: sampleRoot, Units: production(t), Dir: t.TempDir()}

			err := tt.run(t.Context(), terragrunt.Client{Runner: fake}, in)

			if !errors.Is(err, terragrunt.ErrNoLogFile) || len(fake.Ran()) != 0 {
				t.Errorf("%s with no log file = %v, running %v, want ErrNoLogFile, nothing run", tt.name, err, fake.Ran())
			}
		})
	}
}

// diagnostic is the message of the sample log's line of OpenTofu's
// stderr, read as the log's JSON, without its last newline.
func diagnostic(t *testing.T, log []byte) []string {
	t.Helper()
	for line := range strings.Lines(string(log)) {
		var l struct {
			Level string `json:"level"`
			Msg   string `json:"msg"`
		}
		if json.Unmarshal([]byte(line), &l) == nil && l.Level == "stderr" {
			return strings.Split(strings.TrimSuffix(l.Msg, "\n"), "\n")
		}
	}
	t.Fatal("no line of OpenTofu's stderr in the log")
	return nil
}

func TestApplyKeepsAFailedUnitsDiagnosticVerbatim(t *testing.T) {
	s := applyOfProduction(t)
	database := mustPath(t, "acme-prod/production/api/eu-west-1/database")

	got, err := s.apply(t, terragrunt.RunInput{})

	if err != nil {
		t.Fatalf("Apply() error = %v, want the failure in its results", err)
	}
	r := resultsByUnit(got.Results)[database]
	if want := diagnostic(t, s.log); r.Status != terragrunt.StatusFailed || r.Reason != terragrunt.ReasonRunError || !slices.Equal(r.Diagnostic, want) {
		t.Errorf("Apply() result of %s = %s for %q with diagnostic %q, want failed for a run error with %q", database, r.Status, r.Reason, r.Diagnostic, want)
	}
	for _, other := range got.Results {
		if other.Unit != database && other.Diagnostic != nil {
			t.Errorf("Apply() result of %s has diagnostic %q, want none", other.Unit, other.Diagnostic)
		}
	}
}

func TestApplyNamesTheFailedUnitAnEarlyExitNeeded(t *testing.T) {
	database := mustPath(t, "acme-prod/production/api/eu-west-1/database")

	got, err := applyOfProduction(t).apply(t, terragrunt.RunInput{})

	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	ran := resultsByUnit(got.Results)
	for _, u := range mustPaths(t, "acme-prod/production/api/eu-west-1/service", "acme-prod/production/ops/eu-west-1/alarms") {
		if r := ran[u]; r.Status != terragrunt.StatusEarlyExit || r.Reason != terragrunt.ReasonAncestorError || r.Ancestor != database {
			t.Errorf("Apply() result of %s = %s for %q needing %q, want an early exit for an ancestor's error needing %s", u, r.Status, r.Reason, r.Ancestor, database)
		}
	}
}

// An early exit's ancestor is the unit of those it depends on that
// stopped it, failed or exited early itself, so each early exit leads to
// the failure: the one alone that stopped, else the one of them its cause
// names by folder name, where one alone has the name. A failed unit it
// doesn't depend on is never it, whatever its name. The cause keeps
// Terragrunt's own words.
func TestRunReadsWhichUnitAnEarlyExitNeeded(t *testing.T) {
	a, b, cache, c := mustPath(t, "x/database"), mustPath(t, "y/database"), mustPath(t, "x/cache"), mustPath(t, "x/service")
	failed := func(name string) string {
		return `{"Name": "` + name + `", "Result": "failed", "Reason": "run error", "Cause": "error occurred"}`
	}
	succeeded := func(name string) string { return `{"Name": "` + name + `", "Result": "succeeded"}` }
	earlyExit := func(name string) string {
		return `{"Name": "` + name + `", "Result": "early exit", "Reason": "ancestor error", "Cause": "other"}`
	}
	exited := `{"Name": "x/service", "Result": "early exit", "Reason": "ancestor error", "Cause": "database"}`
	tests := []struct {
		name  string
		needs []unit.Path
		rows  []string
		want  unit.Path
	}{
		{"names the one it needs that failed", []unit.Path{a, cache}, []string{failed("x/database"), succeeded("y/database"), succeeded("x/cache")}, a},
		{"names the one it needs that failed, whatever its name", []unit.Path{a, cache}, []string{succeeded("x/database"), succeeded("y/database"), failed("x/cache")}, cache},
		{"names the one of those that failed its cause names", []unit.Path{a, cache}, []string{failed("x/database"), succeeded("y/database"), failed("x/cache")}, a},
		{"names none of two that failed of its cause's name", []unit.Path{a, b}, []string{failed("x/database"), failed("y/database"), succeeded("x/cache")}, unit.Path{}},
		{"names none that failed it doesn't need", []unit.Path{a}, []string{succeeded("x/database"), failed("y/database"), succeeded("x/cache")}, unit.Path{}},
		{"names none it needs that didn't fail", []unit.Path{a, b}, []string{succeeded("x/database"), succeeded("y/database"), succeeded("x/cache")}, unit.Path{}},
		{"names the one it needs that exited early itself", []unit.Path{a}, []string{earlyExit("x/database"), succeeded("y/database"), succeeded("x/cache")}, a},
		{"names the one of those that stopped its cause names", []unit.Path{a, cache}, []string{earlyExit("x/database"), succeeded("y/database"), failed("x/cache")}, a},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{
				units:  []terragrunt.Unit{{Path: a}, {Path: b}, {Path: cache}, {Path: c, Dependencies: tt.needs}},
				report: []byte(`[` + strings.Join(append(tt.rows, exited), ", ") + `]`),
				err:    runnertest.Exit(1),
			}

			got, err := s.plan(t, terragrunt.RunInput{})

			if r := resultsByUnit(got.Results)[c]; r.Ancestor != tt.want || r.Cause != "database" {
				t.Errorf("Plan() = %v, result of %s needed %q for %q, want %q for Terragrunt's %q", err, c, r.Ancestor, r.Cause, tt.want, "database")
			}
		})
	}
}

func TestRunNamesEachUnitAsTheReportDoes(t *testing.T) {
	a := mustPath(t, "acme-prod/a")
	tests := []struct {
		name   string
		unit   unit.Path
		report string
	}{
		{"reads a unit's path from the root", a, `[{"Name": "acme-prod/a", "Result": "succeeded"}]`},
		{"reads a unit's absolute path", a, `[{"Name": "` + sampleRoot + `/acme-prod/a", "Result": "succeeded"}]`},
		{"reads the root's unit by the root's folder name", unit.Root(), `[{"Name": "infra", "Result": "succeeded"}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{units: []terragrunt.Unit{{Path: tt.unit}}, report: []byte(tt.report)}

			got, err := s.plan(t, terragrunt.RunInput{})

			if err != nil || len(got.Results) != 1 || got.Results[0].Unit != tt.unit {
				t.Errorf("Plan() = %v, %v, want a result of %s", got.Results, err, tt.unit)
			}
		})
	}
}

// logLine is a line of the log Terragrunt writes, at level, from the
// folder of u below sampleRoot, saying msg.
func logLine(level, u, msg string) string {
	b, err := json.Marshal(map[string]string{"level": level, "working-dir": sampleRoot + "/" + u, "msg": msg})
	if err != nil {
		panic(err)
	}
	return string(b) + "\n"
}

// toolLine is the log's line at level of msg, what OpenTofu, run with
// args, wrote for unit u.
func toolLine(level, u string, args []string, msg string) string {
	b, err := json.Marshal(map[string]any{"level": level, "working-dir": sampleRoot + "/" + u, "tf-command-args": args, "msg": msg})
	if err != nil {
		panic(err)
	}
	return string(b) + "\n"
}

// A unit's diagnostic is its stderr as OpenTofu wrote it, joined from the
// pieces Terragrunt logs it in before it's read as lines, then the lines
// of any error Terragrunt raised for the unit itself, such as a
// dependency's outputs it couldn't read.
func TestRunKeepsEachUnitsDiagnosticWhole(t *testing.T) {
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	log := logLine("stderr", "acme-prod/a", "\nError: local-exec provisioner error\n\n  with terraform_data.x,\n  on main") +
		logLine("stderr", "acme-prod/a", ".tf line 2:\n") +
		logLine("error", "acme-prod/b", "Error: Unknown variable") +
		logLine("error", "acme-prod/b", "  on terragrunt.hcl line 4:\n   4: inputs = { o = dependency.a.outputs.o }") +
		`{"level":"error", "msg":"Run failed: 1 error occurred"}` + "\n"
	s := script{
		units: []terragrunt.Unit{{Path: a}, {Path: b}},
		log:   []byte(log),
		report: []byte(`[{"Name": "acme-prod/a", "Result": "failed", "Reason": "run error"},
			{"Name": "acme-prod/b", "Result": "failed", "Reason": "run error"}]`),
		err: runnertest.Exit(1),
	}

	got, err := s.plan(t, terragrunt.RunInput{})

	want := map[unit.Path][]string{
		a: {"", "Error: local-exec provisioner error", "", "  with terraform_data.x,", "  on main.tf line 2:"},
		b: {"Error: Unknown variable", "  on terragrunt.hcl line 4:", "   4: inputs = { o = dependency.a.outputs.o }"},
	}
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	for _, r := range got.Results {
		if !slices.Equal(r.Diagnostic, want[r.Unit]) {
			t.Errorf("Plan() result of %s has diagnostic %q, want %q", r.Unit, r.Diagnostic, want[r.Unit])
		}
	}
}

// A log the runner can't stream Terragrunt through, as one open to write
// from its start, is a fault of the run's own files, of kind state: never
// Terragrunt's, nor the estate's config. Nothing runs.
func TestRunRefusesALogItCantStreamThrough(t *testing.T) {
	log, err := os.OpenFile(filepath.Join(t.TempDir(), "log"), os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })

	got, fake, err := planOfProduction(t).planned(t, terragrunt.PlanInput{LogFile: log})

	if _, ok := errors.AsType[*terragrunt.FolderError](err); !ok || !errors.Is(err, runner.ErrUnfollowable) || len(fake.Ran()) != 0 || len(got.Results) != 0 {
		t.Errorf("Plan() through a log open to write from its start = %v, %v, running %v, want a *FolderError of ErrUnfollowable, nothing run", got.Results, err, fake.Ran())
	}
	wantKind(t, err, errkind.KindState)
}

// A run whose log couldn't be followed whole, its watch or its read
// failing, never reads as a clean end, whatever Terragrunt's exit: a unit
// its report leaves out reads unknown, never not run, as one that may
// have run (decision 56), and the run is ErrLogReadShort, of kind state.
func TestRunWhoseLogWasReadShortIsNoCleanEnd(t *testing.T) {
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	short := fmt.Errorf("%w: read the output: %w", runner.ErrFollowFailed, io.ErrUnexpectedEOF)
	tests := []struct {
		name   string
		report []byte
		err    error
		// wantA is how a, the unit the report gives, reads.
		wantA terragrunt.Status
	}{
		{"exiting 0", []byte(`[{"Name": "acme-prod/a", "Result": "succeeded"}]`), short, terragrunt.StatusSucceeded},
		{"exiting 1, a unit failed", []byte(`[{"Name": "acme-prod/a", "Result": "failed", "Reason": "run error", "Cause": "exit status 1"}]`),
			errors.Join(runnertest.Exit(1), short), terragrunt.StatusFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{units: []terragrunt.Unit{{Path: a}, {Path: b}}, report: tt.report, err: tt.err}

			got, err := s.plan(t, terragrunt.RunInput{})

			byUnit := resultsByUnit(got.Results)
			if byUnit[a].Status != tt.wantA || byUnit[b].Status != terragrunt.StatusUnknown {
				t.Errorf("Plan() read %s %s and %s %s, want %s and unknown", a, byUnit[a].Status, b, byUnit[b].Status, tt.wantA)
			}
			if !errors.Is(err, terragrunt.ErrLogReadShort) || !errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, terragrunt.ErrUnreported) {
				t.Errorf("Plan() error = %v, want ErrLogReadShort, carrying the read's error, never ErrUnreported", err)
			}
			wantKind(t, err, errkind.KindState)
		})
	}
}

// Each unit of the run has one result: a unit the report of a run that
// ended cleanly, exiting 0 or 1 by itself, gives no row reads as not run,
// the report's own rows kept, and the run says so.
func TestRunReadsAUnitTheReportLeavesOutAsNotRun(t *testing.T) {
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	tests := []struct {
		name   string
		status terragrunt.Status
		err    error
	}{
		{"exiting 0", terragrunt.StatusSucceeded, nil},
		{"exiting 1", terragrunt.StatusFailed, runnertest.Exit(1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{
				units:  []terragrunt.Unit{{Path: a}, {Path: b}},
				report: []byte(`[{"Name": "acme-prod/a", "Result": "` + string(tt.status) + `"}]`),
				err:    tt.err,
			}

			got, err := s.plan(t, terragrunt.RunInput{})

			if !errors.Is(err, terragrunt.ErrUnreported) || len(got.Results) != 2 ||
				got.Results[0].Unit != a || got.Results[0].Status != tt.status ||
				got.Results[1].Unit != b || got.Results[1].Status != terragrunt.StatusNotRun {
				t.Errorf("Plan() = %v, %v, want %s %s, %s not run, and ErrUnreported", got.Results, err, a, tt.status, b)
			}
			wantKind(t, err, errkind.KindVersion)
		})
	}
}

// A run that didn't end cleanly may have run a unit it gives no row: one
// that wrote no report, or one it can't read, one Terragrunt didn't end
// itself, crashing or ended by another's signal, one signalled, and one
// that left processes running. Each such unit reads unknown, its missing
// row no error of the report's; a signalled run's error is its context's
// alone, of no kind, as it had no chance to write its report whole. A run
// Terragrunt didn't end itself is an error whatever its units say, one
// failing among them.
func TestRunThatDidntEndCleanlyReadsTheUnitsItDidntReportAsUnknown(t *testing.T) {
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	some := []byte(`[{"Name": "acme-prod/a", "Result": "succeeded"}]`)
	failed := []byte(`[{"Name": "acme-prod/a", "Result": "failed", "Reason": "run error", "Cause": "exit status 1"}]`)
	unreadable := []byte(`[{"Name": `)
	crashed, killedByAnother := runnertest.Exit(2), runnertest.Exit(-1)
	panicked := []byte("panic: runtime error: invalid memory address or nil pointer dereference\n\ngoroutine 1 [running]:\nmain.main()\n")
	fatal := []byte("fatal error: concurrent map writes\n\ngoroutine 7 [running]:\n")
	banner := []byte(`{"level": "error", "msg": "\n***************************** TERRAGRUNT CRASH *****************************\n"}` + "\n")
	cancelled := fmt.Errorf("terragrunt: %w", context.Canceled)
	interrupted := runner.Ending{Signals: []syscall.Signal{syscall.SIGINT}}
	killed := runner.Ending{Signals: []syscall.Signal{syscall.SIGINT, syscall.SIGKILL}}
	left := runner.Ending{Left: []syscall.Signal{syscall.SIGTERM}}
	unknown, succeeded := terragrunt.StatusUnknown, terragrunt.StatusSucceeded
	tests := []struct {
		name   string
		report []byte
		ending runner.Ending
		err    error
		// said is what Terragrunt wrote that isn't its log.
		said []byte
		// wantA is how a reads.
		wantA terragrunt.Status
		// want is what the run's error is, as errors.Is reads it; nil,
		// none.
		want error
	}{
		{"with no report", nil, runner.Ending{}, nil, nil, unknown, terragrunt.ErrNoReport},
		{"panicking with no report", nil, runner.Ending{}, crashed, panicked, unknown, crashed},
		{"failing fatally with no report", nil, runner.Ending{}, crashed, fatal, unknown, crashed},
		{"panicking with a report it can't read", unreadable, runner.Ending{}, crashed, panicked, unknown, crashed},
		{"recovering its own crash with a report of some", some, runner.Ending{}, runnertest.Exit(1), banner, succeeded, terragrunt.ErrCrashed},
		{"recovering its own crash with a report of a failure", failed, runner.Ending{}, runnertest.Exit(1), banner, terragrunt.StatusFailed, terragrunt.ErrCrashed},
		{"ended by another's signal", some, runner.Ending{}, killedByAnother, nil, succeeded, killedByAnother},
		{"leaving processes running", some, left, nil, nil, succeeded, nil},
		{"leaving processes running, with a report it can't read", unreadable, left, nil, nil, unknown, terragrunt.ErrUnreadableReport},
		{"interrupted with no report", nil, interrupted, cancelled, nil, unknown, context.Canceled},
		{"interrupted with a report of some", some, interrupted, cancelled, nil, succeeded, context.Canceled},
		{"interrupted with a report it can't read", unreadable, interrupted, cancelled, nil, unknown, context.Canceled},
		{"killed with no report", nil, killed, cancelled, nil, unknown, context.Canceled},
		{"killed with a report of some", some, killed, cancelled, nil, succeeded, context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{units: []terragrunt.Unit{{Path: a}, {Path: b}}, report: tt.report, ending: tt.ending, err: tt.err, stderr: tt.said}
			var interrupts int

			got, err := s.plan(t, terragrunt.RunInput{OnInterrupt: func() { interrupts++ }})

			byUnit := resultsByUnit(got.Results)
			if byUnit[a].Status != tt.wantA || byUnit[b].Status != terragrunt.StatusUnknown {
				t.Errorf("Plan() read %s %s and %s %s, want %s and unknown", a, byUnit[a].Status, b, byUnit[b].Status, tt.wantA)
			}
			if tt.want == nil && err != nil || tt.want != nil && !errors.Is(err, tt.want) || errors.Is(err, terragrunt.ErrUnreported) {
				t.Errorf("Plan() error = %v, want %v, never ErrUnreported", err, tt.want)
			}
			if tt.ending.Signalled() {
				if !got.Signalled || errors.Is(err, terragrunt.ErrNoReport) || errors.Is(err, terragrunt.ErrUnreadableReport) {
					t.Errorf("Plan(signalled) = signalled %v, %v, want signalled, without ErrNoReport or ErrUnreadableReport", got.Signalled, err)
				}
				wantKind(t, err, "")
			}
			if got.Killed != tt.ending.Killed() {
				t.Errorf("Plan() = killed %v, want %v, as the runner's ending says (4.8.11)", got.Killed, tt.ending.Killed())
			}
			if want := len(tt.ending.Signals) > 0; (interrupts == 1) != want || interrupts > 1 {
				t.Errorf("Plan() called OnInterrupt %d times, want it once only where Terragrunt was interrupted (4.8.9)", interrupts)
			}
		})
	}
}

// Terragrunt crashing, or ended by a signal terrace didn't send, is a
// fault of Terragrunt's, of kind version, whatever its units say. Go's
// words of a crash, its trace following or not, are one only where
// Terragrunt wrote no report, which a crash in them never reaches: beside
// a report they're a hook's output, as of a Go tool it runs, and its
// failure is the unit's. Terragrunt's own banner for a crash it
// recovered, exiting 1, is one, but for a unit's line quoting another
// Terragrunt's.
func TestRunThatCrashedIsTerragruntsFault(t *testing.T) {
	a := mustPath(t, "acme-prod/a")
	failed := []byte(`[{"Name": "acme-prod/a", "Result": "failed", "Reason": "run error", "Cause": "exit status 1"}]`)
	bannerSaid := "\n***************************** TERRAGRUNT CRASH *****************************\n\nTerragrunt crashed."
	banner := `{"level": "error", "msg": ` + strconv.Quote(bannerSaid) + "}\n"
	goTrace := "panic: runtime error: index out of range [1] with length 1\n\ngoroutine 1 [running]:\nmain.main()\n\t/x/main.go:5 +0x1d\nexit status 2\n"
	tests := []struct {
		name   string
		log    string
		said   string
		report []byte
		err    error
		// want is the error's class, nil for no error.
		want error
	}{
		{"panicking with no report", "", goTrace, nil, runnertest.Exit(2), terragrunt.ErrCrashed},
		{"failing fatally with no report", "", "fatal error: concurrent map writes\n", nil, runnertest.Exit(2), terragrunt.ErrCrashed},
		{"recovering its own crash", banner, "", failed, runnertest.Exit(1), terragrunt.ErrCrashed},
		{"ended by another's signal", "", "", failed, runnertest.Exit(-1), terragrunt.ErrKilled},
		{"with a hook's Go tool panicking, its trace following", "", goTrace, failed, runnertest.Exit(2), nil},
		{"with a hook saying a fatal error", "", "fatal error: disk check\n", failed, runnertest.Exit(1), nil},
		{"with a unit's line quoting another Terragrunt's crash", logLine("error", "acme-prod/a", bannerSaid), "", failed, runnertest.Exit(1), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{units: []terragrunt.Unit{{Path: a}}, log: []byte(tt.log), stderr: []byte(tt.said), report: tt.report, err: tt.err}

			_, err := s.plan(t, terragrunt.RunInput{})

			if tt.want == nil {
				if err != nil {
					t.Errorf("Plan() = %v, want no error: the unit's failure is the run's", err)
				}
				return
			}
			if _, ok := errors.AsType[*terragrunt.Error](err); !ok || !errors.Is(err, tt.want) || !errors.Is(err, tt.err) {
				t.Errorf("Plan() = %v, want a *terragrunt.Error of %v and %v", err, tt.want, tt.err)
			}
			wantKind(t, err, errkind.KindVersion)
		})
	}
}

// Terragrunt exits with the status of the child that failed, a hook's or
// OpenTofu's, so any status it exits with is its own: a unit's failure
// accounts for it, and a unit its report gives no row it never ran.
func TestRunReadsAnyStatusTerragruntExitsWithAsItsOwn(t *testing.T) {
	a, b, c := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b"), mustPath(t, "acme-prod/c")
	report := []byte(`[
		{"Name": "acme-prod/a", "Result": "failed", "Reason": "run error", "Cause": "exit status 3"},
		{"Name": "acme-prod/b", "Result": "early exit", "Reason": "ancestor error", "Cause": "a"}
	]`)
	for _, code := range []int{1, 2, 3, 127} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			s := script{units: chain(a, b, c), log: []byte(logLine("error", "acme-prod/a", "exit status 3")), report: report, err: runnertest.Exit(code)}

			got, err := s.plan(t, terragrunt.RunInput{})

			byUnit := resultsByUnit(got.Results)
			if byUnit[a].Status != terragrunt.StatusFailed || byUnit[b].Ancestor != a || byUnit[c].Status != terragrunt.StatusNotRun {
				t.Errorf("Plan() exiting %d read %v, want %s failed, %s an early exit needing it, %s not run", code, got.Results, a, b, c)
			}
			if _, isErr := errors.AsType[*terragrunt.Error](err); isErr || !errors.Is(err, terragrunt.ErrUnreported) {
				t.Errorf("Plan() exiting %d = %v, want the report's ErrUnreported alone: the unit's failure is the run's", code, err)
			}
		})
	}
}

// A report that's there but can't be read, for a reason of the system's,
// says nothing of how the run's units ended, so each reads unknown, its
// error of kind state.
func TestRunReadsAReportItCantOpenAsUnknown(t *testing.T) {
	units := production(t)
	s := script{units: units, files: map[string][]byte{filepath.Join("report.json", "inside"): nil}}

	got, err := s.plan(t, terragrunt.RunInput{})

	if _, ok := errors.AsType[*terragrunt.FolderError](err); !ok || !allRead(got.Results, units, terragrunt.StatusUnknown) {
		t.Errorf("Plan() = %v, %v, want each unit unknown, and a FolderError", got.Results, err)
	}
	wantKind(t, err, errkind.KindState)
}

// childCause is the cause Terragrunt's report gives a unit whose OpenTofu
// failed, its failure ending as why says.
func childCause(u, why string) string {
	return "error occurred:\n\n* Failed to execute \"tofu apply -no-color -auto-approve -input=false\" in " +
		sampleRoot + "/" + u + "/.terragrunt-cache/x/y\n  \n  " + why + "\n"
}

// canceledCause is the cause Terragrunt's report gives a unit whose
// OpenTofu it stopped waiting for, interrupted: its own context's.
func canceledCause(u string) string { return childCause(u, "context canceled") }

// reportOf is a report of rows, each its fields.
func reportOf(t *testing.T, rows ...map[string]string) []byte {
	t.Helper()
	b, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Interrupted, Terragrunt passes the interrupt on to OpenTofu once it has
// waited, and reports a unit still running failed. A unit of an
// interrupted run failed only where its words give a reason before any
// says the interrupt reached it: OpenTofu's stderr, Terragrunt's error
// lines about it, and its row's cause, but for a child's failure, whose
// words the log holds. Terragrunt's cancel of what it ran, Go's status
// for a hook the forwarded interrupt ended, a child's "signal: interrupt",
// and OpenTofu's own words of the interrupt say it, excusing the words
// that follow, as an after hook's. Else the interrupt stopped the unit:
// where its OpenTofu ran the run's command, it may have applied, so reads
// unknown; where it never did, as for a unit whose init or hook the
// interrupt stopped, or one only another command's output names, it
// can't have, so reads cancelled. Either way, the units that needed it,
// as far down as they go, were cancelled, not skipped. A unit of a run
// not interrupted failed.
func TestRunInterruptedReadsAUnitItStoppedWaitingForAsUnknown(t *testing.T) {
	quick, after, last := mustPath(t, "acme-prod/quick"), mustPath(t, "acme-prod/after"), mustPath(t, "acme-prod/last")
	interrupted := runner.Ending{Signals: []syscall.Signal{syscall.SIGINT}}
	failed := []terragrunt.Status{terragrunt.StatusFailed, terragrunt.StatusEarlyExit, terragrunt.StatusEarlyExit}
	unknown := []terragrunt.Status{terragrunt.StatusUnknown, terragrunt.StatusCancelled, terragrunt.StatusCancelled}
	cancelled := []terragrunt.Status{terragrunt.StatusCancelled, terragrunt.StatusCancelled, terragrunt.StatusCancelled}
	apply, initArgs := []string{"apply", "-no-color"}, []string{"init", "-no-color"}
	applying := toolLine("stdout", "acme-prod/quick", apply, "terraform_data.x: Creating...\n")
	initialising := toolLine("info", "acme-prod/quick", initArgs, "Initializing the backend...\n")
	reading := toolLine("stdout", "acme-prod/quick", []string{"output", "-json"}, "{}\n")
	hookFailed := logLine("error", "acme-prod/quick", "Hook \"pre\" (command: sh -c exit 1) exited with non-zero exit code 1:\npolicy check failed")
	notRunning := logLine("error", "acme-prod/quick", "Errors encountered running before_hooks. Not running 'terraform'.")
	hookCancelled := logLine("error", "acme-prod/quick", "Hook \"pre\" failed to execute: Failed to execute \"sh -c sleep 4\" in ./.terragrunt-cache/x/y\n\ncontext canceled")
	afterHookCancelled := logLine("error", "acme-prod/quick", "Hook \"post\" failed to execute: Failed to execute \"sh -c true\" in ./.terragrunt-cache/x/y\n\ncontext canceled")
	hookEnded := logLine("error", "acme-prod/quick", "Hook \"pre\" (command: sh -c sleep 30) exited with non-zero exit code -1")
	both := logLine("error", "acme-prod/quick", "2 errors occurred:\n\n* context canceled\n\n* Hook \"pre\" exited with non-zero exit code 1\n")
	tofuStopped := toolLine("stdout", "acme-prod/quick", apply, "\nInterrupt received.\nPlease wait for OpenTofu to exit or data loss may occur.\nGracefully shutting down...\n\n") +
		toolLine("stderr", "acme-prod/quick", apply, "\nError: execution halted\n\n\nError: local-exec provisioner error\n\nError running command 'sleep 30': signal: killed. Output: \n")
	initStopped := toolLine("error", "acme-prod/quick", initArgs, "\nError: Module installation canceled\n\nModule installation was canceled by an interrupt signal.\n\n") +
		toolLine("error", "acme-prod/quick", initArgs, "\nError: Failed to download module\n\nCould not download module \"m\" (slow.tf:1) source code\n")
	exited := childCause("acme-prod/quick", "exit status 1")
	outputsMissing := "resolving dependency \"vpc\" outputs: " + sampleRoot + "/acme-prod/vpc/terragrunt.hcl is a dependency of " +
		sampleRoot + "/acme-prod/quick/terragrunt.hcl but detected no outputs."
	tests := []struct {
		name   string
		cause  string
		log    string
		ending runner.Ending
		// want are quick's, after's and last's.
		want []terragrunt.Status
	}{
		{"for the interrupt alone, as OpenTofu ran", canceledCause("acme-prod/quick"), applying, interrupted, unknown},
		{"for the interrupt alone, before OpenTofu ran", canceledCause("acme-prod/quick"), "", interrupted, cancelled},
		{"for the interrupt alone, in its init", canceledCause("acme-prod/quick"), initialising, interrupted, cancelled},
		{"for the interrupt alone, after another command's output", canceledCause("acme-prod/quick"), reading, interrupted, cancelled},
		{"for the interrupt alone, in its hook", canceledCause("acme-prod/quick"), hookCancelled + notRunning, interrupted, cancelled},
		{"for the interrupt alone, its line led by a carriage return", canceledCause("acme-prod/quick"), "\r" + applying, interrupted, unknown},
		{"for the forwarded interrupt, in its hook", childCause("acme-prod/quick", "signal: interrupt"), hookEnded + notRunning, interrupted, cancelled},
		{"for the forwarded interrupt, OpenTofu saying so as it ran", exited, applying + tofuStopped, interrupted, unknown},
		{"for the forwarded interrupt, OpenTofu saying so in its init", exited, initStopped, interrupted, cancelled},
		{"for the forwarded interrupt, its cause saying so", "running hook \"pre\": signal: interrupt", "", interrupted, cancelled},
		{"with OpenTofu's word", canceledCause("acme-prod/quick"),
			applying + toolLine("stderr", "acme-prod/quick", apply, "\nError: creating bucket: AccessDenied\n"), interrupted, failed},
		{"with Terragrunt's word, before OpenTofu ran", exited, hookFailed + notRunning, interrupted, failed},
		{"with Terragrunt's word, an after hook's cancel following", exited, hookFailed + notRunning + afterHookCancelled, interrupted, failed},
		{"with Terragrunt's word, the cancel named before it", canceledCause("acme-prod/quick"), both, interrupted, failed},
		{"with its cause's word alone, before OpenTofu ran", outputsMissing, "", interrupted, failed},
		{"with its cause's word, after the cancel said", outputsMissing, hookCancelled, interrupted, cancelled},
		{"for another cause it says nothing of, as OpenTofu ran", exited, applying, interrupted, unknown},
		{"for another cause it says nothing of, before OpenTofu ran", exited, "", interrupted, cancelled},
		{"for no cause, OpenTofu writing a blank line to its stderr", "", applying + toolLine("stderr", "acme-prod/quick", apply, "\n"), interrupted, unknown},
		{"in a run not interrupted", canceledCause("acme-prod/quick"), applying, runner.Ending{}, failed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{
				units: chain(quick, after, last),
				log:   []byte(tt.log),
				report: reportOf(t,
					map[string]string{"Name": "acme-prod/quick", "Result": "failed", "Reason": "run error", "Cause": tt.cause},
					map[string]string{"Name": "acme-prod/after", "Result": "early exit", "Reason": "ancestor error", "Cause": "quick"},
					map[string]string{"Name": "acme-prod/last", "Result": "early exit", "Reason": "ancestor error", "Cause": "after"}),
				ending: tt.ending,
				err:    runnertest.Exit(1),
			}

			got, _ := s.apply(t, terragrunt.RunInput{})

			byUnit := resultsByUnit(got.Results)
			if read := []terragrunt.Status{byUnit[quick].Status, byUnit[after].Status, byUnit[last].Status}; !slices.Equal(read, tt.want) {
				t.Errorf("Apply() read quick, after and last %v, want %v", read, tt.want)
			}
		})
	}
}

// Decision 56: in an interrupted run whose log couldn't be followed whole,
// the lines that would show a unit's OpenTofu ran may be the ones missing:
// a unit the interrupt stopped reads unknown, never cancelled, though its
// log says nothing of OpenTofu, and the units that needed it were
// cancelled. A unit whose words give a reason still failed. The run's
// error carries the log read short beside the interrupt.
func TestRunInterruptedWhoseLogWasReadShortReadsAUnitItStoppedAsUnknown(t *testing.T) {
	quick, after, last := mustPath(t, "acme-prod/quick"), mustPath(t, "acme-prod/after"), mustPath(t, "acme-prod/last")
	short := fmt.Errorf("%w: read the output: %w", runner.ErrFollowFailed, io.ErrUnexpectedEOF)
	hookCancelled := logLine("error", "acme-prod/quick", "Hook \"pre\" failed to execute: Failed to execute \"sh -c sleep 4\" in ./.terragrunt-cache/x/y\n\ncontext canceled")
	notRunning := logLine("error", "acme-prod/quick", "Errors encountered running before_hooks. Not running 'terraform'.")
	hookFailed := logLine("error", "acme-prod/quick", "Hook \"pre\" (command: sh -c exit 1) exited with non-zero exit code 1:\npolicy check failed")
	unknown := []terragrunt.Status{terragrunt.StatusUnknown, terragrunt.StatusCancelled, terragrunt.StatusCancelled}
	tests := []struct {
		name string
		log  string
		err  error
		// want are quick's, after's and last's.
		want []terragrunt.Status
	}{
		{"with nothing said of it", "", errors.Join(runnertest.Exit(1), short), unknown},
		{"its hook cancelled", hookCancelled + notRunning, errors.Join(runnertest.Exit(1), short), unknown},
		{"its words giving a reason", hookFailed + notRunning, errors.Join(runnertest.Exit(1), short),
			[]terragrunt.Status{terragrunt.StatusFailed, terragrunt.StatusEarlyExit, terragrunt.StatusEarlyExit}},
		{"with nothing said of it, the log read whole", "", runnertest.Exit(1),
			[]terragrunt.Status{terragrunt.StatusCancelled, terragrunt.StatusCancelled, terragrunt.StatusCancelled}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{
				units: chain(quick, after, last),
				log:   []byte(tt.log),
				report: reportOf(t,
					map[string]string{"Name": "acme-prod/quick", "Result": "failed", "Reason": "run error", "Cause": canceledCause("acme-prod/quick")},
					map[string]string{"Name": "acme-prod/after", "Result": "early exit", "Reason": "ancestor error", "Cause": "quick"},
					map[string]string{"Name": "acme-prod/last", "Result": "early exit", "Reason": "ancestor error", "Cause": "after"}),
				ending: runner.Ending{Signals: []syscall.Signal{syscall.SIGINT}},
				err:    tt.err,
			}

			got, err := s.apply(t, terragrunt.RunInput{})

			byUnit := resultsByUnit(got.Results)
			if read := []terragrunt.Status{byUnit[quick].Status, byUnit[after].Status, byUnit[last].Status}; !slices.Equal(read, tt.want) {
				t.Errorf("Apply() read quick, after and last %v, want %v", read, tt.want)
			}
			if !got.Signalled || errors.Is(err, runner.ErrFollowFailed) != errors.Is(tt.err, runner.ErrFollowFailed) {
				t.Errorf("Apply() = signalled %t, %v, want signalled, carrying the log read short where it was", got.Signalled, err)
			}
		})
	}
}

// The sample's apply failed a unit by itself before OpenTofu ran, reading
// a dependency's outputs, which only its report's cause words, then was
// interrupted as another unit applied: the unit still failed, and the one
// applying reads unknown.
func TestApplyReadsTheSamplesFailureOnlyItsCauseSays(t *testing.T) {
	vpc, app, slow := mustPath(t, "scratch/vpc"), mustPath(t, "scratch/app"), mustPath(t, "scratch/slow")
	s := script{
		units:  []terragrunt.Unit{{Path: vpc}, {Path: app, Dependencies: []unit.Path{vpc}}, {Path: slow}},
		log:    readSample(t, "apply/config-failed-interrupted.log"),
		report: readSample(t, "apply/config-failed-interrupted.report.json"),
		ending: runner.Ending{Signals: []syscall.Signal{syscall.SIGINT}},
		err:    fmt.Errorf("terragrunt: %w", context.Canceled),
	}

	got, err := s.apply(t, terragrunt.RunInput{})

	byUnit := resultsByUnit(got.Results)
	if r := byUnit[app]; r.Status != terragrunt.StatusFailed || !strings.Contains(r.Cause, "detected no outputs") {
		t.Errorf("Apply() read app %s, its cause %q, want failed, its cause saying its dependency has no outputs", r.Status, r.Cause)
	}
	if byUnit[vpc].Status != terragrunt.StatusSucceeded || byUnit[slow].Status != terragrunt.StatusUnknown {
		t.Errorf("Apply() read vpc %s and slow %s, want succeeded and unknown", byUnit[vpc].Status, byUnit[slow].Status)
	}
	if !got.Signalled || !errors.Is(err, context.Canceled) {
		t.Errorf("Apply() = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
	}
}

// The sample's apply was interrupted as quick applied: Terragrunt reports
// it failed for its own context alone, and after and last, which need it
// in turn, early exits.
func TestApplyReadsTheSamplesInterruptedApply(t *testing.T) {
	quick, after, last := mustPath(t, "scratch/quick"), mustPath(t, "scratch/after"), mustPath(t, "scratch/last")
	s := script{
		units:  chain(quick, after, last),
		log:    readSample(t, "apply/cancelled.log"),
		report: readSample(t, "apply/cancelled.report.json"),
		ending: runner.Ending{Signals: []syscall.Signal{syscall.SIGINT}},
		err:    fmt.Errorf("terragrunt: %w", context.Canceled),
	}

	got, err := s.apply(t, terragrunt.RunInput{})

	byUnit := resultsByUnit(got.Results)
	if read := []terragrunt.Status{byUnit[quick].Status, byUnit[after].Status, byUnit[last].Status}; !slices.Equal(read, []terragrunt.Status{
		terragrunt.StatusUnknown, terragrunt.StatusCancelled, terragrunt.StatusCancelled,
	}) {
		t.Errorf("Apply() read quick, after and last %v, want unknown, cancelled, cancelled", read)
	}
	if !got.Signalled || !errors.Is(err, context.Canceled) {
		t.Errorf("Apply() = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
	}
	wantKind(t, err, "")
}

// An early exit of an interrupted run waits on its own dependencies alone:
// it was cancelled where none of them failed by itself, whatever another
// unit of the run that shares a dependency's folder name did, and it's
// still an early exit where one did, as that failure could have stopped
// it.
func TestRunInterruptedCancelsNoUnitAFailureCouldHaveStopped(t *testing.T) {
	quick, other, after := mustPath(t, "acme-prod/quick"), mustPath(t, "acme-staging/quick"), mustPath(t, "acme-prod/after")
	tests := []struct {
		name  string
		needs []unit.Path
		want  terragrunt.Status
	}{
		{"needing the unit it stopped waiting for alone", []unit.Path{quick}, terragrunt.StatusCancelled},
		{"needing a unit that failed by itself too", []unit.Path{quick, other}, terragrunt.StatusEarlyExit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{
				units: []terragrunt.Unit{{Path: quick}, {Path: other}, {Path: after, Dependencies: tt.needs}},
				log:   []byte(toolLine("stderr", "acme-staging/quick", []string{"apply", "-no-color"}, "\nError: Unsupported argument\n")),
				report: reportOf(t,
					map[string]string{"Name": "acme-prod/quick", "Result": "failed", "Reason": "run error", "Cause": canceledCause("acme-prod/quick")},
					map[string]string{"Name": "acme-staging/quick", "Result": "failed", "Reason": "run error", "Cause": "exit status 1"},
					map[string]string{"Name": "acme-prod/after", "Result": "early exit", "Reason": "ancestor error", "Cause": "quick"}),
				ending: runner.Ending{Signals: []syscall.Signal{syscall.SIGINT}},
			}

			got, _ := s.apply(t, terragrunt.RunInput{})

			if r := resultsByUnit(got.Results)[after]; r.Status != tt.want {
				t.Errorf("Apply() read %s %s, want %s", after, r.Status, tt.want)
			}
		})
	}
}

// An interrupted run's report that gives no row for a unit says nothing
// of it, so it reads unknown, as it may have run: an early exit that
// waited on it alone was cancelled.
func TestRunInterruptedCancelsAnEarlyExitWaitingOnAUnitItGaveNoRow(t *testing.T) {
	quick, after := mustPath(t, "acme-prod/quick"), mustPath(t, "acme-prod/after")
	s := script{
		units:  chain(quick, after),
		report: reportOf(t, map[string]string{"Name": "acme-prod/after", "Result": "early exit", "Reason": "ancestor error", "Cause": "quick"}),
		ending: runner.Ending{Signals: []syscall.Signal{syscall.SIGINT}},
	}

	got, _ := s.apply(t, terragrunt.RunInput{})

	byUnit := resultsByUnit(got.Results)
	if byUnit[quick].Status != terragrunt.StatusUnknown || byUnit[after].Status != terragrunt.StatusCancelled {
		t.Errorf("Apply() read %s %s and %s %s, want unknown and cancelled", quick, byUnit[quick].Status, after, byUnit[after].Status)
	}
}

// An interrupted run cancels only an early exit for an ancestor's error
// that waited on a unit gone: one waiting on none of the run's units, or
// one for no ancestor's error, stays an early exit.
func TestRunInterruptedCancelsOnlyAnEarlyExitWaitingOnAUnitGone(t *testing.T) {
	quick, x := mustPath(t, "acme-prod/quick"), mustPath(t, "acme-prod/x")
	tests := []struct {
		name   string
		needs  []unit.Path
		reason string
		want   terragrunt.Status
	}{
		{"waiting on the unit gone", []unit.Path{quick}, "ancestor error", terragrunt.StatusCancelled},
		{"waiting on none of the run's units", nil, "ancestor error", terragrunt.StatusEarlyExit},
		{"for no ancestor's error", []unit.Path{quick}, "", terragrunt.StatusEarlyExit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{
				units: []terragrunt.Unit{{Path: quick}, {Path: x, Dependencies: tt.needs}},
				log:   []byte(toolLine("stdout", "acme-prod/quick", []string{"apply", "-no-color"}, "terraform_data.x: Creating...\n")),
				report: reportOf(t,
					map[string]string{"Name": "acme-prod/quick", "Result": "failed", "Reason": "run error", "Cause": canceledCause("acme-prod/quick")},
					map[string]string{"Name": "acme-prod/x", "Result": "early exit", "Reason": tt.reason}),
				ending: runner.Ending{Signals: []syscall.Signal{syscall.SIGINT}},
			}

			got, _ := s.apply(t, terragrunt.RunInput{})

			byUnit := resultsByUnit(got.Results)
			if byUnit[quick].Status != terragrunt.StatusUnknown || byUnit[x].Status != tt.want {
				t.Errorf("Apply() read %s %s and %s %s, want unknown and %s", quick, byUnit[quick].Status, x, byUnit[x].Status, tt.want)
			}
		})
	}
}

// A report's row that gives no result says nothing of how the unit ended,
// which may have run: it reads unknown.
func TestRunReadsARowWithNoResultAsUnknown(t *testing.T) {
	a := mustPath(t, "acme-prod/a")
	s := script{units: []terragrunt.Unit{{Path: a}}, report: []byte(`[{"Name": "acme-prod/a", "Result": ""}]`)}

	got, _ := s.plan(t, terragrunt.RunInput{})

	if r := resultsByUnit(got.Results)[a]; r.Status != terragrunt.StatusUnknown {
		t.Errorf("Plan() read %s %s, want unknown", a, r.Status)
	}
}

// OpenTofu refuses a saved plan the state changed after: the unit's
// result says so, read from OpenTofu's own diagnostic, whatever pieces
// Terragrunt logs it in, and never from Terragrunt's words.
func TestApplyReadsAStalePlan(t *testing.T) {
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	s := script{
		units: []terragrunt.Unit{{Path: a}, {Path: b}},
		log: []byte(logLine("stderr", "acme-prod/a", "\nError: Saved plan ") +
			logLine("stderr", "acme-prod/a", "is stale\n\nThe given plan file can no longer be applied because the state was changed by\n") +
			logLine("stderr", "acme-prod/b", "\nError: Unsupported argument\n") +
			logLine("error", "acme-prod/b", "Error: Saved plan is stale")),
		report: []byte(`[{"Name": "acme-prod/a", "Result": "failed"}, {"Name": "acme-prod/b", "Result": "failed"}]`),
		err:    runnertest.Exit(1),
	}

	got, err := s.apply(t, terragrunt.RunInput{})

	byUnit := resultsByUnit(got.Results)
	if err != nil || !byUnit[a].Stale || byUnit[b].Stale {
		t.Errorf("Apply() = %v, read a stale %v and b stale %v, want a's plan alone stale", err, byUnit[a].Stale, byUnit[b].Stale)
	}
}

// Terragrunt's warning of a mock read names the dependency's folder, which
// for one outside the root is no unit's: the unit's result names the
// folder. Its rendered config clears it only where each of the unit's
// dependency blocks of that folder skips its outputs, as another outside
// the root, read or not, says nothing of it.
func TestPlanNotesAMockReadOutsideTheRoot(t *testing.T) {
	a := mustPath(t, "acme-prod/a")
	warning := "Config /srv/shared/net/terragrunt.hcl is a dependency of " + sampleRoot +
		"/acme-prod/a/terragrunt.hcl that has no outputs, but mock outputs provided and returning those in dependency output."
	block := func(name, path, skip string) string {
		return `"` + name + `": {"config_path": "` + path + `", "skip": ` + skip + `}`
	}
	rendered := func(blocks ...string) string { return `{"dependency": {` + strings.Join(blocks, ", ") + `}}` }
	net := []string{"/srv/shared/net"}
	tests := []struct {
		name     string
		rendered string
		want     []string
	}{
		{"reads one", rendered(block("net", "/srv/shared/net", "false")), net},
		{"skips its outputs", rendered(block("net", "/srv/shared/net", "true")), nil},
		{"skips its outputs, named by its config", rendered(block("net", "/srv/shared/net/terragrunt.hcl", "true")), nil},
		{"skips them in one block of two", rendered(block("net", "/srv/shared/net", "true"), block("again", "/srv/shared/net", "false")), net},
		{"renders none outside", rendered(block("b", "../b", "true")), net},
		{"skips another's outputs, reading this one's", rendered(block("net", "/srv/shared/net", "false"), block("dns", "/srv/shared/dns", "true")), net},
		{"reads another's outputs, skipping this one's", rendered(block("net", "/srv/shared/net", "true"), block("dns", "/srv/shared/dns", "false")), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{
				units:    []terragrunt.Unit{{Path: a}},
				log:      []byte(logLine("warn", "acme-prod/a", warning)),
				report:   []byte(`[{"Name": "acme-prod/a", "Result": "succeeded"}]`),
				rendered: map[unit.Path][]byte{a: []byte(tt.rendered)},
			}

			got, err := s.plan(t, terragrunt.RunInput{})

			if r := resultsByUnit(got.Results)[a]; err != nil || !slices.Equal(r.MockOutside, tt.want) || len(r.MockFrom) != 0 {
				t.Errorf("Plan() = %v, read %s mock outputs from outside %q, from %v, want outside %q and none named", err, a, r.MockOutside, r.MockFrom, tt.want)
			}
		})
	}
}

// Terragrunt warns of a mock read each time it reads the dependency, as
// for each of a unit's blocks naming it: the unit's result names the
// folder once.
func TestPlanNamesAMockReadOutsideTheRootOnce(t *testing.T) {
	a := mustPath(t, "acme-prod/a")
	warning := logLine("warn", "acme-prod/a", "Config /srv/shared/net/terragrunt.hcl is a dependency of "+sampleRoot+
		"/acme-prod/a/terragrunt.hcl that has no outputs, but mock outputs provided and returning those in dependency output.")
	s := script{
		units:    []terragrunt.Unit{{Path: a}},
		log:      []byte(warning + warning),
		report:   []byte(`[{"Name": "acme-prod/a", "Result": "succeeded"}]`),
		rendered: map[unit.Path][]byte{a: []byte(`{"dependency": {"net": {"config_path": "/srv/shared/net", "skip": false}}}`)},
	}

	got, err := s.plan(t, terragrunt.RunInput{})

	if r := resultsByUnit(got.Results)[a]; err != nil || !slices.Equal(r.MockOutside, []string{"/srv/shared/net"}) {
		t.Errorf("Plan() = %v, read %s mock outputs from outside %q, want /srv/shared/net once", err, a, r.MockOutside)
	}
}

// downChain are base, vpc and app, each depending on the one before, and
// a report of a run in which Terragrunt 1.1.6 ran app alone, which failed
// or was interrupted, as it reports a destroy and a destroy's plan: each
// unit an early exit, app's cause one of its dependencies.
func downChain(t *testing.T) (base, vpc, app unit.Path, report []byte) {
	t.Helper()
	base, vpc, app = mustPath(t, "acme-prod/base"), mustPath(t, "acme-prod/vpc"), mustPath(t, "acme-prod/app")
	report = reportOf(t,
		map[string]string{"Name": "acme-prod/app", "Result": "early exit", "Reason": "ancestor error", "Cause": "vpc"},
		map[string]string{"Name": "acme-prod/vpc", "Result": "early exit", "Reason": "ancestor error", "Cause": "base"},
		map[string]string{"Name": "acme-prod/base", "Result": "early exit", "Reason": "ancestor error"})
	return base, vpc, app, report
}

// A destroy, or a destroy's plan, runs a unit's dependents first, and
// Terragrunt 1.1.6's report of one gives the unit it ran and failed as an
// early exit, with the reason and cause of one of its dependencies.
// Terragrunt runs a unit of such a run only once the units it waits on,
// its dependents, have succeeded, so an early exit none of whose dependents
// stopped is the unit it ran: it failed, in OpenTofu's words, or
// Terragrunt's where a hook or init failed before OpenTofu ran, with no
// borrowed cause. Each unit that waited on another names the one that
// stopped it, so its early exits lead to the failure. A run taking
// dependencies first isn't read so: the run's failure is then one its
// report doesn't account for.
func TestDownRunReadsTheUnitItsReportGivesAsAnEarlyExitFailed(t *testing.T) {
	base, vpc, app, report := downChain(t)
	failedIn := func(args ...string) string {
		return toolLine("stdout", "acme-prod/app", args, "terraform_data.y: Destroying...\n") +
			toolLine("stderr", "acme-prod/app", args, "\nError: local-exec provisioner error\n")
	}
	initArgs := []string{"init", "-no-color"}
	initFailed := toolLine("info", "acme-prod/app", initArgs, "Initializing modules...\n") +
		toolLine("error", "acme-prod/app", initArgs, "\nError: Module not installed\n") +
		logLine("error", "acme-prod/app", "Failed to execute \"tofu init -no-color\" in ./.terragrunt-cache/x/y\n\nexit status 1")
	hookFailed := logLine("info", "acme-prod/app", "Executing hook: pre") +
		logLine("error", "acme-prod/app", "Hook \"pre\" (command: sh -c exit 3) exited with non-zero exit code 3") +
		logLine("error", "acme-prod/app", "Errors encountered running before_hooks. Not running 'terraform'.")
	tests := []struct {
		name string
		run  func(script, *testing.T, terragrunt.RunInput) (terragrunt.Outcome, error)
		log  string
		// failed reports whether app reads failed, its diagnostic holding
		// said, else an early exit, with ErrUnreportedFailure.
		failed bool
		said   string
	}{
		{"of a destroy", script.destroy, failedIn("destroy", "-no-color"), true, "Error: local-exec provisioner error"},
		{"of a destroy's plan", script.planDestroy, failedIn("plan", "-destroy", "-no-color"), true, "Error: local-exec provisioner error"},
		{"of a destroy whose unit failed in its init", script.destroy, initFailed, true, "Error: Module not installed"},
		{"of a destroy whose unit's hook failed", script.destroy, hookFailed, true, "Hook \"pre\" (command: sh -c exit 3) exited with non-zero exit code 3"},
		{"of a destroy whose log says nothing of it", script.destroy, "", true, ""},
		{"of an apply", script.apply, failedIn("apply", "-no-color"), false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{units: chain(base, vpc, app), log: []byte(tt.log), report: report, err: runnertest.Exit(1)}

			got, err := tt.run(s, t, terragrunt.RunInput{})

			byUnit := resultsByUnit(got.Results)
			if !tt.failed {
				if byUnit[app].Status != terragrunt.StatusEarlyExit || !errors.Is(err, terragrunt.ErrUnreportedFailure) {
					t.Errorf("run = %s %s, %v, want an early exit, and ErrUnreportedFailure", app, byUnit[app].Status, err)
				}
				wantKind(t, err, errkind.KindVersion)
				return
			}
			if r := byUnit[app]; err != nil || r.Status != terragrunt.StatusFailed || r.Reason != "" || r.Cause != "" ||
				tt.said != "" && !slices.Contains(r.Diagnostic, tt.said) {
				t.Errorf("run = %v, %s %+v, want it failed, saying %q, with no cause, and no error", err, app, r, tt.said)
			}
			if r := byUnit[vpc]; r.Status != terragrunt.StatusEarlyExit || r.Ancestor != app {
				t.Errorf("run read %s %s needing %q, want an early exit needing %s", vpc, r.Status, r.Ancestor, app)
			}
			if r := byUnit[base]; r.Status != terragrunt.StatusEarlyExit || r.Ancestor != vpc {
				t.Errorf("run read %s %s needing %q, want an early exit needing %s", base, r.Status, r.Ancestor, vpc)
			}
		})
	}
}

// A down run's unit that failed before OpenTofu ran, as reading a
// dependency's outputs, can have no words of its own: Terragrunt says why
// only in its failure of the whole run, which the outcome keeps. Such a
// unit's diagnostic is the entries of that failure that name it, each
// once, though Terragrunt logs its list twice. A unit with words of its
// own keeps them alone, and one an up run's report gives failed, its
// cause saying why, gets none.
func TestDownRunGivesAUnitWithNoWordsTheRunsOwnOfIt(t *testing.T) {
	base, vpc, app := mustPath(t, "acme-prod/base"), mustPath(t, "acme-prod/vpc"), mustPath(t, "acme-prod/app")
	_, _, _, down := downChain(t)
	up := reportOf(t,
		map[string]string{"Name": "acme-prod/base", "Result": "succeeded"},
		map[string]string{"Name": "acme-prod/vpc", "Result": "succeeded"},
		map[string]string{"Name": "acme-prod/app", "Result": "failed", "Reason": "run error", "Cause": "resolving dependency outputs"})
	entry := "* resolving dependency \"vpc\" outputs: " + sampleRoot + "/acme-prod/vpc/terragrunt.hcl is a dependency of " +
		sampleRoot + "/acme-prod/app/terragrunt.hcl but detected no outputs.\n  \n  For more info, see the docs."
	others := "* Unit '" + sampleRoot + "/acme-prod/vpc' did not run due to an earlier failure\n\n* Unit '" + sampleRoot + "/acme-prod/app2' did not run\n"
	list := "3 errors occurred:\n\n" + entry + "\n\n" + others
	failure := func(msg string) string {
		b, err := json.Marshal(map[string]string{"level": "error", "msg": msg})
		if err != nil {
			t.Fatal(err)
		}
		return string(b) + "\n"
	}
	runSaid := failure("Run failed: "+list) + failure(list)
	own := logLine("error", "acme-prod/app", "Hook \"pre\" (command: sh -c exit 1) exited with non-zero exit code 1")
	tests := []struct {
		name   string
		run    func(script, *testing.T, terragrunt.RunInput) (terragrunt.Outcome, error)
		report []byte
		log    string
		want   []string
	}{
		{"with no words of its own", script.destroy, down, runSaid, strings.Split(entry, "\n")},
		{"with words of its own", script.destroy, down, own + runSaid, []string{"Hook \"pre\" (command: sh -c exit 1) exited with non-zero exit code 1"}},
		{"of an up run", script.apply, up, runSaid, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{units: chain(base, vpc, app), log: []byte(tt.log), report: tt.report, err: runnertest.Exit(1)}

			got, err := tt.run(s, t, terragrunt.RunInput{})

			byUnit := resultsByUnit(got.Results)
			if r := byUnit[app]; err != nil || r.Status != terragrunt.StatusFailed || !slices.Equal(r.Diagnostic, tt.want) {
				t.Errorf("run = %v, %s %s saying %q, want it failed saying %q, and no error", err, app, r.Status, r.Diagnostic, tt.want)
			}
			if r := byUnit[vpc]; len(r.Diagnostic) != 0 {
				t.Errorf("run read %s saying %q, want nothing: it's no unit that failed", vpc, r.Diagnostic)
			}
			if want := "Run failed: " + list + "\n" + list; got.Said != want {
				t.Errorf("run said %q, want Terragrunt's failure of the run, %q", got.Said, want)
			}
		})
	}
}

// In an interrupted down run, the entries of the run's failure that name
// a unit the report misnames, with no words of its own, are its words: it
// failed where they give a reason, and was cancelled where they say the
// interrupt reached what it ran. A unit with words of its own takes none.
func TestDownRunInterruptedHearsTheRunsWordsOfAUnit(t *testing.T) {
	base, vpc, app, down := downChain(t)
	failure := func(entry string) string {
		b, err := json.Marshal(map[string]string{"level": "error", "msg": "Run failed: 1 error occurred:\n\n" + entry + "\n"})
		if err != nil {
			t.Fatal(err)
		}
		return string(b) + "\n"
	}
	missing := "* resolving dependency \"vpc\" outputs: " + sampleRoot + "/acme-prod/app/terragrunt.hcl detected no outputs."
	stopped := "* Failed to execute \"tofu destroy\" in " + sampleRoot + "/acme-prod/app/.terragrunt-cache/x/y\n  \n  context canceled"
	hookCancelled := logLine("error", "acme-prod/app", "Hook \"pre\" failed to execute: Failed to execute \"sh -c sleep 4\" in ./.terragrunt-cache/x/y\n\ncontext canceled")
	cancelled := []terragrunt.Status{terragrunt.StatusCancelled, terragrunt.StatusCancelled, terragrunt.StatusCancelled}
	tests := []struct {
		name string
		log  string
		// want are app's, vpc's and base's.
		want []terragrunt.Status
	}{
		{"giving a reason", failure(missing), []terragrunt.Status{terragrunt.StatusFailed, terragrunt.StatusEarlyExit, terragrunt.StatusEarlyExit}},
		{"saying the interrupt reached it", failure(stopped), cancelled},
		{"giving a reason, to a unit with words of its own", hookCancelled + failure(missing), cancelled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{units: chain(base, vpc, app), log: []byte(tt.log), report: down, ending: runner.Ending{Signals: []syscall.Signal{syscall.SIGINT}}}

			got, _ := s.destroy(t, terragrunt.RunInput{})

			byUnit := resultsByUnit(got.Results)
			if read := []terragrunt.Status{byUnit[app].Status, byUnit[vpc].Status, byUnit[base].Status}; !slices.Equal(read, tt.want) {
				t.Errorf("Apply(destroy) read app, vpc and base %v, want %v", read, tt.want)
			}
		})
	}
}

// In a down run, a unit two units it waits on stopped needs both: neither
// is its ancestor. A run taking dependencies first breaks the tie by the
// name its report gives.
func TestRunNamesNoAncestorOfTwoADownRunsUnitWaitedOn(t *testing.T) {
	base, left, right := mustPath(t, "acme-prod/base"), mustPath(t, "acme-prod/left"), mustPath(t, "acme-prod/right")
	tests := []struct {
		name   string
		run    func(script, *testing.T, terragrunt.RunInput) (terragrunt.Outcome, error)
		units  []terragrunt.Unit
		report []byte
		want   unit.Path
	}{
		{"of a destroy", script.destroy,
			[]terragrunt.Unit{{Path: base}, {Path: left, Dependencies: []unit.Path{base}}, {Path: right, Dependencies: []unit.Path{base}}},
			reportOf(t,
				map[string]string{"Name": "acme-prod/left", "Result": "failed", "Reason": "run error", "Cause": "exit status 1"},
				map[string]string{"Name": "acme-prod/right", "Result": "failed", "Reason": "run error", "Cause": "exit status 1"},
				map[string]string{"Name": "acme-prod/base", "Result": "early exit", "Reason": "ancestor error", "Cause": "left"}),
			unit.Path{}},
		{"of an apply", script.apply,
			[]terragrunt.Unit{{Path: left}, {Path: right}, {Path: base, Dependencies: []unit.Path{left, right}}},
			reportOf(t,
				map[string]string{"Name": "acme-prod/left", "Result": "failed", "Reason": "run error", "Cause": "exit status 1"},
				map[string]string{"Name": "acme-prod/right", "Result": "failed", "Reason": "run error", "Cause": "exit status 1"},
				map[string]string{"Name": "acme-prod/base", "Result": "early exit", "Reason": "ancestor error", "Cause": "left"}),
			left},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{units: tt.units, report: tt.report, err: runnertest.Exit(1)}

			got, _ := tt.run(s, t, terragrunt.RunInput{})

			if r := resultsByUnit(got.Results)[base]; r.Status != terragrunt.StatusEarlyExit || r.Ancestor != tt.want {
				t.Errorf("run read %s %s needing %q, want an early exit needing %q", base, r.Status, r.Ancestor, tt.want)
			}
		})
	}
}

// Interrupted, a destroy's report gives each unit an early exit, the one
// it ran too. Where its OpenTofu ran the destroy, it may have destroyed
// what it holds: it reads unknown where OpenTofu wrote nothing to its
// stderr, else failed. Where the interrupt stopped it before OpenTofu ran,
// in a hook, Terragrunt saying its context's cancel stopped it, or with
// nothing said of it at all, as one queued or in its init, it destroyed
// nothing: it reads cancelled, but failed where its hook failed by
// itself. The units that waited on it, its dependencies, were cancelled
// where it reads unknown or cancelled.
func TestDestroyInterruptedReadsTheUnitItRanAsUnknown(t *testing.T) {
	base, vpc, app, report := downChain(t)
	ran := toolLine("stdout", "acme-prod/app", []string{"destroy", "-no-color"}, "\nDestroy complete! Resources: 1 destroyed.\n")
	said := toolLine("stderr", "acme-prod/app", []string{"destroy", "-no-color"}, "\nError: operation canceled\n")
	notRunning := logLine("error", "acme-prod/app", "Errors encountered running before_hooks. Not running 'terraform'.")
	hookCancelled := logLine("error", "acme-prod/app", "Hook \"slow\" failed to execute: Failed to execute \"sh -c sleep 4\" in ./.terragrunt-cache/x/y\n\ncontext canceled") + notRunning
	hookFailed := logLine("error", "acme-prod/app", "Hook \"fail\" (command: sh -c exit 1) exited with non-zero exit code 1") + notRunning
	cancelled := []terragrunt.Status{terragrunt.StatusCancelled, terragrunt.StatusCancelled, terragrunt.StatusCancelled}
	failed := []terragrunt.Status{terragrunt.StatusFailed, terragrunt.StatusEarlyExit, terragrunt.StatusEarlyExit}
	tests := []struct {
		name string
		log  string
		// want are app's, vpc's and base's.
		want []terragrunt.Status
	}{
		{"with nothing from OpenTofu", ran, []terragrunt.Status{terragrunt.StatusUnknown, terragrunt.StatusCancelled, terragrunt.StatusCancelled}},
		{"with OpenTofu's word", ran + said, failed},
		{"in its hook", hookCancelled, cancelled},
		{"with its hook failed by itself", hookFailed, failed},
		{"with nothing said of it", "", cancelled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{
				units: chain(base, vpc, app), log: []byte(tt.log), report: report,
				ending: runner.Ending{Signals: []syscall.Signal{syscall.SIGINT}}, err: fmt.Errorf("terragrunt: %w", context.Canceled),
			}

			got, err := s.destroy(t, terragrunt.RunInput{})

			byUnit := resultsByUnit(got.Results)
			if read := []terragrunt.Status{byUnit[app].Status, byUnit[vpc].Status, byUnit[base].Status}; !slices.Equal(read, tt.want) {
				t.Errorf("Apply(destroy) read app, vpc and base %v, want %v", read, tt.want)
			}
			if !got.Signalled || !errors.Is(err, context.Canceled) {
				t.Errorf("Apply(destroy) = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
			}
		})
	}
}

// reading is how a scratch unit reads: its status, and the name in
// scratch of the unit it needed, "" for none.
type reading struct {
	status terragrunt.Status
	needs  string
}

// wantRead checks results read as want gives each unit's reading, by its
// name in scratch, and that each unit read failed says why.
func wantRead(t *testing.T, results map[unit.Path]terragrunt.Result, want map[string]reading) {
	t.Helper()
	for name, w := range want {
		var needs unit.Path
		if w.needs != "" {
			needs = mustPath(t, "scratch/"+w.needs)
		}
		r := results[mustPath(t, "scratch/"+name)]
		if r.Status != w.status || r.Ancestor != needs {
			t.Errorf("read %s %s needing %q, want %s needing %q", name, r.Status, r.Ancestor, w.status, needs)
		}
		if r.Status == terragrunt.StatusFailed && !slices.ContainsFunc(r.Diagnostic, func(l string) bool { return strings.TrimSpace(l) != "" }) {
			t.Errorf("read %s failed, saying nothing of why", name)
		}
	}
}

// The samples of real runs read as they ran. Down runs, Terragrunt
// reporting the unit it ran and failed an early exit: a unit that failed
// in OpenTofu, mid-chain, in its hook, exiting with the hook's status, in
// its init, or reading a dependency's outputs, which only Terragrunt's
// failure of the whole run words, reads failed in its own words, and the
// units that waited on it are early exits needing it, or where it shared
// them, needing none. A hook's Go tool panicking is the unit's failure.
// Interrupted runs: a unit whose OpenTofu ran reads unknown, though
// OpenTofu, given the interrupt Terragrunt forwards, writes errors that
// follow from it; one stopped before it could, in a hook, the forwarded
// interrupt ending it or not, in its init, or queued behind the run's
// parallelism, cancelled, as do the units that waited on them; and one
// whose hook failed by itself, an after hook's cancel following, failed.
func TestRunReadsTheSamplesOfRealRuns(t *testing.T) {
	base, vpc, app := mustPath(t, "scratch/base"), mustPath(t, "scratch/vpc"), mustPath(t, "scratch/app")
	tofu, hook, init := mustPath(t, "scratch/tofu"), mustPath(t, "scratch/hook"), mustPath(t, "scratch/init")
	a, b, x := mustPath(t, "scratch/a"), mustPath(t, "scratch/b"), mustPath(t, "scratch/x")
	p, q := mustPath(t, "scratch/p"), mustPath(t, "scratch/q")
	after, quick := mustPath(t, "scratch/after"), mustPath(t, "scratch/quick")
	hooked := []terragrunt.Unit{{Path: app}, {Path: after, Dependencies: []unit.Path{app}}}
	downChain := chain(base, vpc, app)
	siblings := []terragrunt.Unit{
		{Path: base}, {Path: vpc, Dependencies: []unit.Path{base}},
		{Path: tofu, Dependencies: []unit.Path{vpc}}, {Path: hook, Dependencies: []unit.Path{vpc}}, {Path: init, Dependencies: []unit.Path{vpc}},
	}
	queued := []terragrunt.Unit{{Path: a}, {Path: b}, {Path: x, Dependencies: []unit.Path{a, b}}}
	queuedDown := []terragrunt.Unit{{Path: base}, {Path: p, Dependencies: []unit.Path{base}}, {Path: q, Dependencies: []unit.Path{base}}}
	interrupted, cancelled := runner.Ending{Signals: []syscall.Signal{syscall.SIGINT}}, fmt.Errorf("terragrunt: %w", context.Canceled)
	failed, early := terragrunt.StatusFailed, terragrunt.StatusEarlyExit
	tests := []struct {
		name   string
		sample string
		run    func(script, *testing.T, terragrunt.RunInput) (terragrunt.Outcome, error)
		units  []terragrunt.Unit
		ending runner.Ending
		err    error
		want   map[string]reading
		// wantErr is the run's error, as errors.Is reads it; nil, none.
		wantErr error
	}{
		{"of a failed destroy", "destroy/failed", script.destroy, downChain, runner.Ending{}, runnertest.Exit(1),
			map[string]reading{"app": {failed, ""}, "vpc": {early, "app"}, "base": {early, "vpc"}}, nil},
		{"of a destroy's plan that failed", "plan/destroy-failed", script.planDestroy, downChain, runner.Ending{}, runnertest.Exit(1),
			map[string]reading{"app": {failed, ""}, "vpc": {early, "app"}, "base": {early, "vpc"}}, nil},
		{"of a destroy that failed mid-chain", "destroy/mid-chain-failed", script.destroy, downChain, runner.Ending{}, runnertest.Exit(1),
			map[string]reading{"app": {terragrunt.StatusSucceeded, ""}, "vpc": {failed, ""}, "base": {early, "vpc"}}, nil},
		{"of a destroy whose units failed before OpenTofu ran", "destroy/before-opentofu", script.destroy, siblings, runner.Ending{}, runnertest.Exit(1),
			map[string]reading{"tofu": {failed, ""}, "hook": {failed, ""}, "init": {failed, ""}, "vpc": {early, ""}, "base": {early, "vpc"}}, nil},
		{"of a destroy whose hook exited 3", "destroy/hook-failed", script.destroy, downChain, runner.Ending{}, runnertest.Exit(3),
			map[string]reading{"app": {failed, ""}, "vpc": {early, "app"}, "base": {early, "vpc"}}, nil},
		{"of a destroy interrupted as it destroyed", "destroy/interrupted", script.destroy, downChain, interrupted, cancelled,
			map[string]reading{"app": {terragrunt.StatusUnknown, ""}, "vpc": {terragrunt.StatusCancelled, ""}, "base": {terragrunt.StatusCancelled, ""}}, context.Canceled},
		{"of a destroy interrupted mid-chain", "destroy/mid-chain-interrupted", script.destroy, downChain, interrupted, cancelled,
			map[string]reading{"app": {terragrunt.StatusSucceeded, ""}, "vpc": {terragrunt.StatusUnknown, ""}, "base": {terragrunt.StatusCancelled, ""}}, context.Canceled},
		{"of a destroy interrupted in a hook", "destroy/hook-interrupted", script.destroy, downChain, interrupted, cancelled,
			map[string]reading{"app": {terragrunt.StatusCancelled, ""}, "vpc": {terragrunt.StatusCancelled, ""}, "base": {terragrunt.StatusCancelled, ""}}, context.Canceled},
		{"of a destroy that failed reading a dependency's outputs", "destroy/config-failed", script.destroy, downChain, runner.Ending{}, runnertest.Exit(1),
			map[string]reading{"app": {failed, ""}, "vpc": {early, "app"}, "base": {early, "vpc"}}, nil},
		{"of an apply interrupted with a unit queued", "apply/queued-interrupted", script.apply, queued, interrupted, cancelled,
			map[string]reading{"a": {terragrunt.StatusUnknown, ""}, "b": {terragrunt.StatusCancelled, ""}, "x": {terragrunt.StatusCancelled, ""}}, context.Canceled},
		{"of a destroy interrupted with a unit queued", "destroy/queued-interrupted", script.destroy, queuedDown, interrupted, cancelled,
			map[string]reading{"p": {terragrunt.StatusUnknown, ""}, "q": {terragrunt.StatusCancelled, ""}, "base": {terragrunt.StatusCancelled, ""}}, context.Canceled},
		{"of a destroy interrupted in a unit's init", "destroy/init-interrupted", script.destroy, downChain, interrupted, cancelled,
			map[string]reading{"app": {terragrunt.StatusCancelled, ""}, "vpc": {terragrunt.StatusCancelled, ""}, "base": {terragrunt.StatusCancelled, ""}}, context.Canceled},
		{"of an apply whose hook's Go tool panicked", "apply/hook-go-trace", script.apply, []terragrunt.Unit{{Path: app}, {Path: x}}, runner.Ending{}, runnertest.Exit(2),
			map[string]reading{"app": {failed, ""}, "x": {terragrunt.StatusSucceeded, ""}}, nil},
		{"of an apply interrupted as a hook failed by itself", "apply/hook-failed-interrupted", script.apply, hooked, interrupted, cancelled,
			map[string]reading{"app": {failed, ""}, "after": {early, "app"}}, context.Canceled},
		{"of an apply whose hook got the forwarded interrupt", "apply/hook-forwarded", script.apply, hooked, interrupted, cancelled,
			map[string]reading{"app": {terragrunt.StatusCancelled, ""}, "after": {terragrunt.StatusCancelled, ""}}, context.Canceled},
		{"of an apply whose OpenTofu got the forwarded interrupt", "apply/tofu-forwarded", script.apply, []terragrunt.Unit{{Path: quick}}, interrupted, cancelled,
			map[string]reading{"quick": {terragrunt.StatusUnknown, ""}}, context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{
				units: tt.units, log: readSample(t, tt.sample+".log"), report: readSample(t, tt.sample+".report.json"),
				ending: tt.ending, err: tt.err,
			}

			got, err := tt.run(s, t, terragrunt.RunInput{})

			wantRead(t, resultsByUnit(got.Results), tt.want)
			if tt.wantErr == nil && err != nil || tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Errorf("run error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

// Terragrunt failing a run by itself, its report giving units it ran or
// stopped but no unit failed, is an error of kind version: the report
// doesn't say how the run failed.
func TestRunThatFailsWithNoUnitFailedIsAnError(t *testing.T) {
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	tests := []struct {
		name, report string
		code         int
	}{
		{"each unit an early exit", `[{"Name": "acme-prod/a", "Result": "early exit", "Reason": "ancestor error", "Cause": "b"}, {"Name": "acme-prod/b", "Result": "early exit", "Reason": "ancestor error"}]`, 1},
		{"each unit succeeded", `[{"Name": "acme-prod/a", "Result": "succeeded"}, {"Name": "acme-prod/b", "Result": "succeeded"}]`, 1},
		{"each unit succeeded, exiting a child's status", `[{"Name": "acme-prod/a", "Result": "succeeded"}, {"Name": "acme-prod/b", "Result": "succeeded"}]`, 3},
	}
	failure := `{"level": "error", "msg": "Run failed: 1 error occurred"}` + "\n"
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{units: chain(b, a), log: []byte(failure), report: []byte(tt.report), err: runnertest.Exit(tt.code)}

			_, err := s.plan(t, terragrunt.RunInput{})

			if e, ok := errors.AsType[*terragrunt.Error](err); !ok || !errors.Is(err, terragrunt.ErrUnreportedFailure) || e.Said != "Run failed: 1 error occurred" {
				t.Errorf("Plan() error = %v, want a *terragrunt.Error in Terragrunt's words, and ErrUnreportedFailure", err)
			}
			if exit, ok := errors.AsType[*runner.ExitError](err); !ok || exit.Code != tt.code {
				t.Errorf("Plan() error = %v, want it to carry Terragrunt's exit status", err)
			}
			wantKind(t, err, errkind.KindVersion)
		})
	}
}

// Terragrunt failing a run whose report gives every unit excluded failed
// before any unit ran, in its own words: an error of the estate's config,
// not a report that hides how the run failed.
func TestRunThatFailsExcludingEveryUnitIsTerragruntsOwnFailure(t *testing.T) {
	a := mustPath(t, "acme-prod/a")
	s := script{
		units:  []terragrunt.Unit{{Path: a}},
		log:    []byte(`{"level": "error", "msg": "Run failed: 1 error occurred"}` + "\n"),
		report: []byte(`[{"Name": "acme-prod/a", "Result": "excluded", "Reason": "exclude block"}]`),
		err:    runnertest.Exit(1),
	}

	_, err := s.plan(t, terragrunt.RunInput{})

	if _, ok := errors.AsType[*terragrunt.Error](err); !ok || errors.Is(err, terragrunt.ErrUnreportedFailure) {
		t.Errorf("Plan() error = %v, want a *terragrunt.Error, not ErrUnreportedFailure", err)
	}
	wantKind(t, err, errkind.KindConfig)
}

// Terragrunt's error carries every fact in its own words: what it said,
// then each error that came beside them a line apiece, those fmt wraps
// together in their own words, but the runner's exit, which its words
// explain, where it ended the run itself: a signal it didn't send is told
// in its own words. Where it said nothing, the run's error is given whole.
func TestTerragruntsErrorSaysEveryFactBesideItsWords(t *testing.T) {
	exit := errors.Join(&runner.ExitError{Code: 1}, nil)
	followed := fmt.Errorf("%w: %w", runner.ErrFollowFailed, errors.New("watch the log: too many open files"))
	folder := fmt.Errorf("read terragrunt's report: %w", &terragrunt.FolderError{Err: syscall.EIO})
	call := "terragrunt run --all plan in /srv/infra: "
	tests := []struct {
		name    string
		said    string
		runErr  error
		readErr error
		want    string
	}{
		{"its words beside the runner's exit", "Run failed: 1 error occurred", exit, nil,
			call + "Run failed: 1 error occurred"},
		{"its words beside a report's folder failing", "Run failed: 1 error occurred", exit, folder,
			call + "Run failed: 1 error occurred\nread terragrunt's report: input/output error"},
		{"its words beside a log followed short", "Run failed: 1 error occurred", errors.Join(&runner.ExitError{Code: 1}, followed), folder,
			call + "Run failed: 1 error occurred\n" + runner.ErrFollowFailed.Error() + ": watch the log: too many open files\nread terragrunt's report: input/output error"},
		{"its words beside a signal that ended it", "Run failed: 1 error occurred",
			errors.Join(&runner.ExitError{Code: -1, Err: errors.New("signal: killed")}, nil), nil,
			call + "Run failed: 1 error occurred\nsignal: killed"},
		{"no words", "", exit, folder,
			call + "exit status 1\nread terragrunt's report: input/output error"},
		{"its words as it wrote them, but the blank lines at either end", "\n\t* boom   \n  at line 3\n\n", exit, nil,
			call + "\t* boom   \n  at line 3"},
		{"its words, but lines of blanks at either end and carriage returns", " \t\r\n\t* boom   \r\n\r\n  at line 3\r\n  \n", exit, nil,
			call + "\t* boom   \n\n  at line 3"},
		{"only blanks", " \n\t\n", exit, nil, call + "exit status 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ended := terragrunt.Ended{Dir: "/srv/infra", Args: []string{"run", "--all", "plan"}, Said: tt.said, RunErr: tt.runErr}

			err := ended.Failure(nil, tt.readErr)

			if _, ok := errors.AsType[*terragrunt.Error](err); !ok || err.Error() != tt.want {
				t.Errorf("Failure() = %q, want a *terragrunt.Error saying %q", err, tt.want)
			}
		})
	}
}

// Terragrunt failing a run before any unit runs, as on a config it can't
// evaluate, reports none of them: its error is in its own words alone, the
// rows its report lacks for the units it never ran no error of the
// report's.
func TestRunThatFailsBeforeAnyUnitRunsIsInTerragruntsWordsAlone(t *testing.T) {
	units := []terragrunt.Unit{{Path: mustPath(t, "scratch/broken")}}
	s := script{units: units, log: readSample(t, "plan/broken.log"), report: readSample(t, "plan/broken.report.json"), err: runnertest.Exit(1)}

	got, err := s.plan(t, terragrunt.RunInput{})

	e, ok := errors.AsType[*terragrunt.Error](err)
	if !ok || errors.Is(err, terragrunt.ErrUnreported) || !strings.HasPrefix(e.Says(), "Error: Can't evaluate expression") || e.Says() != strings.TrimSpace(e.Said) {
		t.Errorf("Plan() error = %q, want a *terragrunt.Error in Terragrunt's words alone", err)
	}
	if !allRead(got.Results, units, terragrunt.StatusNotRun) {
		t.Errorf("Plan() results = %+v, want each unit not run", got.Results)
	}
	wantKind(t, err, errkind.KindConfig)
}

// Terragrunt runs a unit's command again where its errors block retries
// it: what OpenTofu said in an attempt that's over says nothing of how the
// unit ended. A plan stale before a retry isn't, and an interrupted unit
// OpenTofu has said nothing of since reads unknown. Its diagnostic keeps
// every attempt's, and the retry is an event of its own.
func TestRunReadsAUnitByItsLastAttempt(t *testing.T) {
	a := mustPath(t, "acme-prod/a")
	applying := []string{"apply", "-no-color"}
	stale := toolLine("stderr", "acme-prod/a", applying, "\nError: Saved plan is stale\n")
	other := toolLine("stderr", "acme-prod/a", applying, "\nError: Unsupported argument\n")
	retry := logLine("warn", "acme-prod/a", "Encountered retryable error: any\nAttempt 1 of 2. Waiting 1 second(s) before retrying...")
	failed := reportOf(t, map[string]string{"Name": "acme-prod/a", "Result": "failed", "Reason": "run error", "Cause": "exit status 1"})
	interrupted := reportOf(t, map[string]string{"Name": "acme-prod/a", "Result": "failed", "Reason": "run error", "Cause": canceledCause("acme-prod/a")})
	signalled := runner.Ending{Signals: []syscall.Signal{syscall.SIGINT}}
	tests := []struct {
		name   string
		log    string
		report []byte
		ending runner.Ending
		stale  bool
		status terragrunt.Status
	}{
		{"stale, then retried", stale + retry + other, failed, runner.Ending{}, false, terragrunt.StatusFailed},
		{"retried, then stale", other + retry + stale, failed, runner.Ending{}, true, terragrunt.StatusFailed},
		{"interrupted, OpenTofu silent since a retry", other + retry, interrupted, signalled, false, terragrunt.StatusUnknown},
		{"interrupted, OpenTofu and Terragrunt silent since a retry", other + logLine("error", "acme-prod/a", "Hook \"pre\" exited with non-zero exit code 1") + retry,
			interrupted, signalled, false, terragrunt.StatusUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{units: []terragrunt.Unit{{Path: a}}, log: []byte(tt.log), report: tt.report, ending: tt.ending, err: runnertest.Exit(1)}
			var retries []unit.Path
			events := func(e terragrunt.Event) {
				if e.Kind == terragrunt.EventRetry {
					retries = append(retries, e.Unit)
				}
			}

			got, _ := s.apply(t, terragrunt.RunInput{Events: events})

			r := resultsByUnit(got.Results)[a]
			if r.Stale != tt.stale || r.Status != tt.status {
				t.Errorf("Apply() read %s %s, stale %v, want %s, stale %v", a, r.Status, r.Stale, tt.status, tt.stale)
			}
			if !slices.Contains(r.Diagnostic, "Error: Unsupported argument") {
				t.Errorf("Apply() read %s's diagnostic %q, want every attempt's", a, r.Diagnostic)
			}
			if len(retries) == 0 || retries[0] != a {
				t.Errorf("Apply() streamed retries of %v, want one of %s", retries, a)
			}
		})
	}
}

// A plan whose arguments change what terrace reads of it is refused before
// anything runs: -destroy makes a down run terrace would read as an up
// one, -json stops Terragrunt wrapping OpenTofu's output, -out is
// terrace's own, and -detailed-exitcode has Terragrunt exit 2 for a plan
// with changes, a failure no unit accounts for.
func TestPlanRefusesArgsThatChangeItsReading(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"a destroy", []string{"-lock-timeout=5m", "-destroy"}, []string{"-destroy"}},
		{"a destroy by two dashes, with a value", []string{"--destroy=true"}, []string{"--destroy=true"}},
		{"JSON output", []string{"-json"}, []string{"-json"}},
		{"a plan file", []string{"-out=other.tfplan"}, []string{"-out=other.tfplan"}},
		{"a plan file given apart", []string{"-out", "other.tfplan", "-lock=false"}, []string{"-out", "other.tfplan"}},
		{"the detailed exit code", []string{"-detailed-exitcode"}, []string{"-detailed-exitcode"}},
		{"the detailed exit code by two dashes", []string{"--detailed-exitcode"}, []string{"--detailed-exitcode"}},
		{"the detailed exit code with a value", []string{"-detailed-exitcode=true"}, []string{"-detailed-exitcode=true"}},
		{"several", []string{"-json", "-lock=false", "-destroy"}, []string{"-json", "-destroy"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := runnertest.New()
			in := terragrunt.PlanInput{Root: sampleRoot, Units: production(t), Dir: t.TempDir(), Args: tt.args, LogFile: logFile(t)}

			_, err := terragrunt.Client{Runner: fake}.Plan(t.Context(), in)

			if e, ok := errors.AsType[*terragrunt.PlanArgsError](err); !ok || !slices.Equal(e.Args, tt.want) || len(fake.Ran()) != 0 {
				t.Errorf("Plan(%q) = %v, ran %v, want a PlanArgsError of %q, nothing run", tt.args, err, fake.Ran(), tt.want)
			}
			wantKind(t, err, errkind.KindConfig)
		})
	}
}

// Arguments are refused by their flag's name whole: a flag whose name
// only starts like a refused one, or a value that names one, is taken.
func TestPlanTakesArgsThatOnlyLookRefused(t *testing.T) {
	for _, args := range [][]string{{"-output=x"}, {"-destroyer"}, {"-var=destroy=true"}, {"-lock-timeout", "5m"}} {
		if refused := terragrunt.RefusedPlanArgs(args); len(refused) > 0 {
			t.Errorf("RefusedPlanArgs(%q) = %q, want none", args, refused)
		}
	}
}

// The caller has Terragrunt's process ids as soon as it starts, so a
// terrace that dies before the run ends can be followed by one that ends
// Terragrunt's group.
func TestRunHandsOverTerragruntsIDsAsItStarts(t *testing.T) {
	s := planOfProduction(t)
	s.started = runner.Started{Pid: 4242, Group: 4242}
	var got []runner.Started

	_, err := s.plan(t, terragrunt.RunInput{OnStart: func(ids runner.Started) { got = append(got, ids) }})

	if err != nil || !slices.Equal(got, []runner.Started{s.started}) {
		t.Errorf("Plan() handed over %+v, %v, want %+v once", got, err, s.started)
	}
}

// The root's unit and a unit at the root's folder name read alike in the
// report, so a row of that name is refused as naming neither.
func TestRunRefusesARowNamingTheRootsUnitAndAnotherAlike(t *testing.T) {
	s := script{
		units:  []terragrunt.Unit{{Path: unit.Root()}, {Path: mustPath(t, "infra")}},
		report: []byte(`[{"Name": "infra", "Result": "succeeded"}, {"Name": "infra", "Result": "succeeded"}]`),
	}

	_, err := s.plan(t, terragrunt.RunInput{})

	if !errors.Is(err, terragrunt.ErrUnreadableReport) {
		t.Errorf("Plan() error = %v, want ErrUnreadableReport", err)
	}
	wantKind(t, err, errkind.KindVersion)
}

// A report terrace can't read says nothing of how the run's units ended,
// so each reads unknown, as with no report.
func TestRunRefusesAReportItCantRead(t *testing.T) {
	tests := []struct{ name, report string }{
		{"refuses one that isn't JSON", `[{"Name": `},
		{"refuses one naming a unit the run didn't run", `[{"Name": "acme-prod/b", "Result": "succeeded"}]`},
		{"refuses one naming a unit outside the root", `[{"Name": "/elsewhere/acme-prod/a", "Result": "succeeded"}]`},
		{"refuses one giving a unit twice", `[{"Name": "acme-prod/a", "Result": "failed"}, {"Name": "acme-prod/a", "Result": "succeeded"}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			units := []terragrunt.Unit{{Path: mustPath(t, "acme-prod/a")}}
			s := script{units: units, report: []byte(tt.report)}

			got, err := s.plan(t, terragrunt.RunInput{})

			if !errors.Is(err, terragrunt.ErrUnreadableReport) || !allRead(got.Results, units, terragrunt.StatusUnknown) {
				t.Errorf("Plan() = %v, %v, want the unit unknown, and ErrUnreadableReport", got.Results, err)
			}
			wantKind(t, err, errkind.KindVersion)
		})
	}
}

// allRead reports whether results are units', in order, each read as
// status.
func allRead(results []terragrunt.Result, units []terragrunt.Unit, status terragrunt.Status) bool {
	return slices.EqualFunc(results, units, func(r terragrunt.Result, u terragrunt.Unit) bool {
		return r.Unit == u.Path && r.Status == status
	})
}

// A run that ends without a report of its own can't say how its units
// ended, so each reads unknown: one an earlier run left in its folder is
// none of its own.
func TestRunWithNoReportOfItsOwnIsAnError(t *testing.T) {
	tests := []struct {
		name    string
		earlier []byte
	}{
		{"with none in its folder", nil},
		{"with an earlier run's in its folder", readSample(t, "plan/production.report.json")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runDir := t.TempDir()
			if tt.earlier != nil {
				if err := os.WriteFile(filepath.Join(runDir, "report.json"), tt.earlier, 0o600); err != nil {
					t.Fatal(err)
				}
			}

			got, err := planOfProduction(t).withoutReport().plan(t, terragrunt.RunInput{Dir: runDir})

			if !errors.Is(err, terragrunt.ErrNoReport) || !allRead(got.Results, production(t), terragrunt.StatusUnknown) || len(got.Plans) != 0 {
				t.Errorf("Plan() = %v, %d plans, %v, want each unit unknown, no plan, and ErrNoReport", got.Results, len(got.Plans), err)
			}
			wantKind(t, err, errkind.KindVersion)
		})
	}
}

func (s script) withoutReport() script {
	s.report = nil
	return s
}

// Terragrunt fails a unit whose dependency has no outputs and no mocks
// itself: the unit's diagnostic is Terragrunt's own error about it, its
// lines verbatim, and its cause says why.
func TestRunKeepsTerragruntsErrorAboutAUnitAsItsDiagnostic(t *testing.T) {
	b := mustPath(t, "scratch/b")
	s := script{
		units:  []terragrunt.Unit{{Path: b}},
		log:    readSample(t, "plan/no-outputs.log"),
		report: readSample(t, "plan/no-outputs.report.json"),
		err:    runnertest.Exit(1),
	}

	got, err := s.plan(t, terragrunt.RunInput{})

	want := []string{
		"Error: Unknown variable",
		"  on " + sampleRoot + "/scratch/b/terragrunt.hcl line 4:",
		"   4: inputs = { o = dependency.a.outputs.o }",
		`There is no variable named "dependency".`,
	}
	if err != nil || len(got.Results) != 1 {
		t.Fatalf("Plan() = %v, %v, want %s's result", got.Results, err, b)
	}
	r := got.Results[0]
	if r.Status != terragrunt.StatusFailed || !slices.Equal(r.Diagnostic, want) || !strings.Contains(r.Cause, "detected no outputs") {
		t.Errorf("Plan() result of %s = %s, diagnostic %q, cause %q, want failed, %q, for its dependency's having no outputs", b, r.Status, r.Diagnostic, r.Cause, want)
	}
}

// Terragrunt reports a unit whose error its config ignores as succeeded;
// it reads as its own result, and what its plan left isn't one to apply.
func TestPlanReadsTheSamplesIgnoredError(t *testing.T) {
	ignored := mustPath(t, "scratch/ignored")
	s := script{
		units:  []terragrunt.Unit{{Path: ignored}},
		report: readSample(t, "plan/ignored.report.json"),
		saved:  map[unit.Path][]byte{ignored: []byte(`{}`)},
	}

	got, err := s.plan(t, terragrunt.RunInput{})

	if err != nil || len(got.Results) != 1 || got.Results[0].Status != terragrunt.StatusErrorIgnored || got.Results[0].Cause != "everything" || len(got.Plans) != 0 {
		t.Errorf("Plan() = %+v, plans %v, %v, want %s's error ignored by the rule everything, and no plan", got.Results, got.Plans, err, ignored)
	}
}

// Terragrunt fails a run whose config it can't read before any unit runs,
// so only its own error lines say why.
func TestRunThatFailsBeforeAnyUnitIsAnErrorSayingWhatTerragruntSaid(t *testing.T) {
	broken := []terragrunt.Unit{{Path: mustPath(t, "scratch/broken")}}
	s := script{units: broken, log: readSample(t, "plan/broken.log"), report: readSample(t, "plan/broken.report.json"), err: runnertest.Exit(1)}

	got, err := s.plan(t, terragrunt.RunInput{})

	want := strings.Join([]string{
		"Error: Can't evaluate expression",
		"  on " + sampleRoot + "/scratch/broken/terragrunt.hcl line 2, in locals:",
		"   2:   x = local.y",
		"The local reference 'y' is not evaluated. Either it is not ready yet in the current pass, or there was an error evaluating it in an earlier stage.",
		"Could not evaluate all locals in block.",
	}, "\n")
	e, ok := errors.AsType[*terragrunt.Error](err)
	if !ok || e.Said != want || !allRead(got.Results, broken, terragrunt.StatusNotRun) {
		t.Fatalf("Plan() = %v, %v, want the unit not run and an error saying %q", got.Results, err, want)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
		t.Errorf("Plan() error kind = %q, want %q", kind, errkind.KindConfig)
	}
	if exit, ok := errors.AsType[*runner.ExitError](err); !ok || exit.Code != 1 {
		t.Errorf("Plan() error = %v, want it to carry Terragrunt's exit status", err)
	}
}

// A Terragrunt that never started ran nothing, whatever stopped it.
func TestRunThatNeverStartedRanNothing(t *testing.T) {
	s := script{units: production(t), err: fmt.Errorf("run terragrunt: %w: %w", runner.ErrNotStarted, syscall.E2BIG)}

	got, err := s.plan(t, terragrunt.RunInput{})

	if _, ok := errors.AsType[*terragrunt.Error](err); !ok || !errors.Is(err, syscall.E2BIG) || !allRead(got.Results, production(t), terragrunt.StatusNotRun) {
		t.Errorf("Plan() = %v, %v, want each unit not run, and a *terragrunt.Error of why it never started", got.Results, err)
	}
}

// A Terragrunt that isn't there never started, so ran nothing.
func TestRunWithTerragruntMissingIsErrNotInstalled(t *testing.T) {
	s := script{units: production(t), err: runnertest.NotFound("terragrunt")}

	got, err := s.plan(t, terragrunt.RunInput{})

	if !errors.Is(err, terragrunt.ErrNotInstalled) || !allRead(got.Results, production(t), terragrunt.StatusNotRun) {
		t.Errorf("Plan() = %v, %v, want each unit not run, and ErrNotInstalled", got.Results, err)
	}
	wantKind(t, err, errkind.KindVersion)
}

// Terragrunt exits 0 after a signal, its report saying its units
// succeeded or failed: a run signalled is never a success, whatever it
// says, and its units' results are still read.
func TestRunSignalledIsNeverASuccess(t *testing.T) {
	tests := []struct {
		name string
		run  script
	}{
		{"with every unit succeeded", planOfProduction(t)},
		{"with a unit failed", applyOfProduction(t)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := tt.run
			s.ending = runner.Ending{Signals: []syscall.Signal{syscall.SIGINT}}
			s.err = fmt.Errorf("terragrunt: %w", context.Canceled)

			got, err := s.plan(t, terragrunt.RunInput{})

			if !got.Signalled || !errors.Is(err, context.Canceled) {
				t.Errorf("Plan(signalled) = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
			}
			if len(got.Results) != len(s.units) {
				t.Errorf("Plan(signalled) gave %d results, want the report's %d", len(got.Results), len(s.units))
			}
		})
	}
}

// cancelledFirst is a runner whose context ends as it's asked to start a
// run.
type cancelledFirst struct {
	*runnertest.Fake
	cancel context.CancelFunc
}

func (c cancelledFirst) StreamFile(ctx context.Context, cmd runner.Command, out runner.FileOutput) (runner.Ending, error) {
	c.cancel()
	return c.Fake.StreamFile(ctx, cmd, out)
}

// cancelling is a runner whose context ends as its run does, before it
// returns.
type cancelling struct {
	*runnertest.Fake
	cancel context.CancelFunc
}

func (c cancelling) StreamFile(ctx context.Context, cmd runner.Command, out runner.FileOutput) (runner.Ending, error) {
	ending, err := c.Fake.StreamFile(ctx, cmd, out)
	c.cancel()
	return ending, err
}

// A run whose context ends, before it starts or as it runs, the runner
// signalling Terragrunt, is cancelled, whatever Terragrunt says of it:
// never Terragrunt's failure. One that never started ran none of its
// units. A context that ends once Terragrunt has exited by itself changes
// nothing: the run reads as Terragrunt ended it, its failures its own.
func TestRunWhoseContextEndsIsSignalled(t *testing.T) {
	t.Run("before it starts", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		fake := runnertest.New()
		in := terragrunt.PlanInput{Root: sampleRoot, Units: production(t), Dir: t.TempDir(), LogFile: logFile(t)}

		got, err := terragrunt.Client{Runner: fake}.Plan(ctx, in)

		if !got.Signalled || !errors.Is(err, context.Canceled) || len(fake.Ran()) != 0 || !allRead(got.Results, production(t), terragrunt.StatusNotRun) {
			t.Errorf("Plan() cancelled = %v, signalled %v, %v, ran %v, want each unit not run, signalled, context.Canceled, nothing run",
				got.Results, got.Signalled, err, fake.Ran())
		}
	})
	t.Run("as the runner would start it", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		fake := runnertest.New()
		in := terragrunt.PlanInput{Root: sampleRoot, Units: production(t), Dir: t.TempDir(), LogFile: logFile(t)}

		got, err := terragrunt.Client{Runner: cancelledFirst{fake, cancel}}.Plan(ctx, in)

		if !got.Signalled || !errors.Is(err, context.Canceled) || len(fake.Ran()) != 0 || !allRead(got.Results, production(t), terragrunt.StatusNotRun) {
			t.Errorf("Plan() cancelled as it started = %v, signalled %v, %v, ran %v, want each unit not run, signalled, context.Canceled, nothing run",
				got.Results, got.Signalled, err, fake.Ran())
		}
	})
	t.Run("as it runs", func(t *testing.T) {
		s := planOfProduction(t).withoutReport()
		s.err, s.ending = runnertest.Exit(1), runner.Ending{Signals: []syscall.Signal{syscall.SIGINT}}
		ctx, cancel := context.WithCancel(t.Context())
		in := s.prepared(t, terragrunt.RunInput{})
		planDir := terragrunt.PlanDir(in.Dir)
		fake := runnertest.New()
		fake.SeedStream(sampleRoot, runArgv(in.Dir, unitPaths(s.units), "--out-dir", planDir, "--json-out-dir", planDir, "--", "plan"), s.streamed(in.Dir))

		got, err := terragrunt.Client{Runner: cancelling{fake, cancel}}.Plan(ctx, terragrunt.PlanInput{RunInput: in})

		if _, isTerragrunts := errors.AsType[*terragrunt.Error](err); !got.Signalled || !errors.Is(err, context.Canceled) || isTerragrunts {
			t.Errorf("Plan() cancelled as it ran = signalled %v, %v, want signalled and context.Canceled, no *terragrunt.Error", got.Signalled, err)
		}
	})
	t.Run("once Terragrunt exited by itself", func(t *testing.T) {
		quick, after := mustPath(t, "acme-prod/quick"), mustPath(t, "acme-prod/after")
		s := script{
			units: chain(quick, after),
			log:   []byte(toolLine("stdout", "acme-prod/quick", []string{"plan", "-no-color"}, "terraform_data.x: Refreshing state...\n")),
			report: reportOf(t,
				map[string]string{"Name": "acme-prod/quick", "Result": "failed", "Reason": "run error", "Cause": childCause("acme-prod/quick", "exit status 1")},
				map[string]string{"Name": "acme-prod/after", "Result": "early exit", "Reason": "ancestor error", "Cause": "quick"}),
			err: runnertest.Exit(1),
		}
		ctx, cancel := context.WithCancel(t.Context())
		in := s.prepared(t, terragrunt.RunInput{})
		planDir := terragrunt.PlanDir(in.Dir)
		fake := runnertest.New()
		fake.SeedStream(sampleRoot, runArgv(in.Dir, unitPaths(s.units), "--out-dir", planDir, "--json-out-dir", planDir, "--", "plan"), s.streamed(in.Dir))

		got, err := terragrunt.Client{Runner: cancelling{fake, cancel}}.Plan(ctx, terragrunt.PlanInput{RunInput: in})

		byUnit := resultsByUnit(got.Results)
		if got.Signalled || err != nil || byUnit[quick].Status != terragrunt.StatusFailed || byUnit[after].Status != terragrunt.StatusEarlyExit {
			t.Errorf("Plan() cancelled once it exited = signalled %v, %v, read %s %s and %s %s, want unsignalled, no error, failed and early exit",
				got.Signalled, err, quick, byUnit[quick].Status, after, byUnit[after].Status)
		}
	})
}

// Terragrunt can exit leaving processes of its group running, which the
// runner ends: the outcome says so.
func TestRunSaysTerragruntLeftProcessesRunning(t *testing.T) {
	for _, left := range [][]syscall.Signal{nil, {syscall.SIGINT}} {
		t.Run(fmt.Sprint(left), func(t *testing.T) {
			s := planOfProduction(t)
			s.ending = runner.Ending{Left: left}

			got, err := s.plan(t, terragrunt.RunInput{})

			if err != nil || got.Left != (left != nil) {
				t.Errorf("Plan() leaving %v = left %v, %v, want %v", left, got.Left, err, left != nil)
			}
		})
	}
}

// The run's folder is in terrace's state folder: one it can't make is a
// fault of the state's.
func TestRunWhoseFolderCantBeMadeIsOfKindState(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "file")
	writeEmpty(t, blocked)
	fake := runnertest.New()

	_, err := terragrunt.Client{Runner: fake}.Plan(t.Context(), terragrunt.PlanInput{
		Root: sampleRoot, Units: production(t), Dir: filepath.Join(blocked, "run"), LogFile: logFile(t)})

	if _, ok := errors.AsType[*terragrunt.FolderError](err); !ok || len(fake.Ran()) != 0 {
		t.Errorf("Plan() in a folder under a file = %v, ran %v, want a FolderError, nothing run", err, fake.Ran())
	}
	wantKind(t, err, errkind.KindState)
}

// A plan clears its folder whole before it runs: a folder that isn't an
// absolute path, which would be read from wherever terrace runs, is
// refused first.
func TestPlanRefusesAFolderThatIsntAnAbsolutePath(t *testing.T) {
	fake := runnertest.New()

	_, err := terragrunt.Client{Runner: fake}.Plan(t.Context(), terragrunt.PlanInput{
		Root: sampleRoot, Units: production(t), Dir: "run", LogFile: logFile(t)})

	if _, ok := errors.AsType[*terragrunt.FolderError](err); !ok || len(fake.Ran()) != 0 {
		t.Errorf("Plan() in run = %v, ran %v, want a FolderError, nothing run", err, fake.Ran())
	}
	wantKind(t, err, errkind.KindState)
}

// The runner hands the log over as it reads it, a line in pieces and the
// last line with no newline. Hand-made lines.
func TestRunReadsALineWrittenInPieces(t *testing.T) {
	a := mustPath(t, "acme-prod/a")
	line := `{"level":"stdout", "working-dir":"` + sampleRoot + `/acme-prod/a", "tf-command-args":["plan"], "msg":"No changes."}`
	var events []terragrunt.Event
	s := script{
		units:  []terragrunt.Unit{{Path: a}},
		log:    []byte(line[:20]),
		stderr: []byte(line[20:] + "\n" + line),
		report: []byte(`[{"Name": "acme-prod/a", "Result": "succeeded"}]`),
	}

	_, err := s.plan(t, terragrunt.RunInput{Events: func(e terragrunt.Event) { events = append(events, e) }})

	want := terragrunt.Event{Kind: terragrunt.EventOutput, Unit: a, Level: terragrunt.LevelStdout, Command: "plan", Text: "No changes."}
	if err != nil || len(events) != 2 || events[0] != want || events[1] != want {
		t.Errorf("Plan() streamed %+v, %v, want %+v twice", events, err, want)
	}
}
