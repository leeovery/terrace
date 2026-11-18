package terragrunt_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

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
	// saved are each unit's plan JSON a plan saves, a plan file beside it.
	saved  map[unit.Path][]byte
	ending runner.Ending
	err    error
}

func (s script) streamed(runDir string) runnertest.Streamed {
	files := map[string][]byte{}
	if s.report != nil {
		files[filepath.Join(runDir, "report.json")] = s.report
	}
	for u, plan := range s.saved {
		p := terragrunt.SavedPlanOf(terragrunt.PlanDir(runDir), u)
		files[p.File] = []byte("a saved plan of " + u.String())
		files[p.JSON] = plan
	}
	return runnertest.Streamed{Files: files, Stdout: s.log, Stderr: s.stderr, Ending: s.ending, Err: s.err}
}

// prepared is in for a run of s's units from sampleRoot, its files in a
// folder of the test's own where in names none.
func (s script) prepared(t *testing.T, in terragrunt.RunInput) terragrunt.RunInput {
	t.Helper()
	in.Root, in.Units = sampleRoot, s.units
	if in.Dir == "" {
		in.Dir = t.TempDir()
	}
	return in
}

// plan plans s's units as in says, Terragrunt running as s says.
func (s script) plan(t *testing.T, in terragrunt.RunInput) (terragrunt.Outcome, error) {
	t.Helper()
	in = s.prepared(t, in)
	planDir := terragrunt.PlanDir(in.Dir)
	fake := runnertest.New()
	fake.SeedStream(sampleRoot, runArgv(in.Dir, unitPaths(s.units), "--out-dir", planDir, "--json-out-dir", planDir, "--", "plan"), s.streamed(in.Dir))
	return terragrunt.Client{Runner: fake}.Plan(t.Context(), terragrunt.PlanInput{RunInput: in})
}

// apply applies the saved plans in plans to s's units as in says,
// Terragrunt running as s says.
func (s script) apply(t *testing.T, in terragrunt.RunInput, plans string) (terragrunt.Outcome, error) {
	t.Helper()
	in = s.prepared(t, in)
	fake := runnertest.New()
	fake.SeedStream(sampleRoot, runArgv(in.Dir, unitPaths(s.units), "--out-dir", plans, "--", "apply"), s.streamed(in.Dir))
	return terragrunt.Client{Runner: fake}.Apply(t.Context(), terragrunt.ApplyInput{RunInput: in, Verb: config.VerbApply, Plans: plans})
}

// planOfProduction is the samples' plan of production.
func planOfProduction(t *testing.T) script {
	t.Helper()
	return script{units: production(t), log: readSample(t, "plan/production.log"), report: readSample(t, "plan/production.report.json"), saved: productionPlans(t)}
}

// applyOfProduction is the samples' apply of production's saved plans,
// with its database's apply failing.
func applyOfProduction(t *testing.T) script {
	t.Helper()
	return script{units: withoutEtl(t), log: readSample(t, "apply/production-fail.log"), report: readSample(t, "apply/production-fail.report.json")}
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
			tt.in.Root, tt.in.Dir = sampleRoot, runDir

			_, err := terragrunt.Client{Runner: fake}.Plan(t.Context(), tt.in)

			ranAsWanted(t, fake, runDir, tt.want, err)
		})
	}
}

func TestApplyRunsTerragruntFromTheRoot(t *testing.T) {
	ab := []terragrunt.Unit{{Path: mustPath(t, "acme-prod/a")}, {Path: mustPath(t, "acme-prod/b")}}
	const filters = " --filter ./acme-prod/a --filter ./acme-prod/b"
	tests := []struct {
		name  string
		verb  config.Verb
		plans string
		want  string
	}{
		{"applies the saved plans", config.VerbApply, "/plans", runFlags + filters + " --out-dir /plans -- apply"},
		{"applies with no plan phase", config.VerbApply, "", runFlags + filters + " -- apply"},
		{"destroys, dependents first, with no plan phase", config.VerbDestroy, "", runFlags + filters + " -- destroy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runDir := t.TempDir()
			fake := seedRun(runDir, tt.want, ab)
			in := terragrunt.ApplyInput{Root: sampleRoot, Units: ab, Dir: runDir, Verb: tt.verb, Plans: tt.plans}

			_, err := terragrunt.Client{Runner: fake}.Apply(t.Context(), in)

			ranAsWanted(t, fake, runDir, tt.want, err)
		})
	}
}

// Terragrunt applies saved plans dependencies first, the wrong way round
// for a destroy, so a destroy never applies its own (decision 49).
func TestApplyRefusesToDestroyFromSavedPlans(t *testing.T) {
	fake := runnertest.New()
	in := terragrunt.ApplyInput{Root: sampleRoot, Units: production(t), Dir: t.TempDir(), Verb: config.VerbDestroy, Plans: "/plans"}

	_, err := terragrunt.Client{Runner: fake}.Apply(t.Context(), in)

	if !errors.Is(err, terragrunt.ErrDestroyFromPlans) || len(fake.Ran()) != 0 {
		t.Errorf("Apply(a destroy from /plans) = %v, running %v, want ErrDestroyFromPlans, nothing run", err, fake.Ran())
	}
}

func TestApplyRefusesAVerbOtherThanApplyOrDestroy(t *testing.T) {
	for _, verb := range []config.Verb{config.VerbPlan, config.VerbOutput, ""} {
		t.Run(string(verb), func(t *testing.T) {
			fake := runnertest.New()
			in := terragrunt.ApplyInput{Root: sampleRoot, Units: production(t), Dir: t.TempDir(), Verb: verb}

			_, err := terragrunt.Client{Runner: fake}.Apply(t.Context(), in)

			if !errors.Is(err, terragrunt.ErrNotAVerbToApply) || len(fake.Ran()) != 0 {
				t.Errorf("Apply(%q) = %v, running %v, want ErrNotAVerbToApply, nothing run", verb, err, fake.Ran())
			}
		})
	}
}

func TestRunRefusesARunOfNoUnits(t *testing.T) {
	fake := runnertest.New()

	_, err := terragrunt.Client{Runner: fake}.Plan(t.Context(), terragrunt.PlanInput{Root: sampleRoot, Dir: t.TempDir()})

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
			in := terragrunt.RunInput{Root: sampleRoot, Units: []terragrunt.Unit{{Path: mustPath(t, p)}}, Dir: t.TempDir()}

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
		Verb: config.VerbApply,
	})

	want := []string{"PATH=/bin", "AWS_PROFILE=acme-prod"}
	if ran := fake.Ran(); err != nil || len(ran) != 1 || !slices.Equal(ran[0].Env, want) {
		t.Errorf("Apply() ran %v, %v, want it run with %q", ran, err, want)
	}
	if want := []string{"AWS_ACCESS_KEY_ID", "TG_FILTER"}; !slices.Equal(got.Removed, want) {
		t.Errorf("Apply() says it removed %q, want %q for the run's record", got.Removed, want)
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

// A plan's saved plans are its own: one an earlier plan left for a unit
// is gone before Terragrunt runs, so a unit that saves none this time has
// none.
func TestPlanClearsTheUnitsEarlierPlansFirst(t *testing.T) {
	s := planOfProduction(t)
	cdn := mustPath(t, "acme-prod/production/web/eu-west-1/cdn")
	delete(s.saved, cdn)
	runDir := t.TempDir()
	earlier := terragrunt.SavedPlanOf(terragrunt.PlanDir(runDir), cdn)
	for _, f := range []string{earlier.File, earlier.JSON} {
		writeEmpty(t, f)
	}

	got, err := s.plan(t, terragrunt.RunInput{Dir: runDir})

	if _, kept := got.Plans[cdn]; err != nil || kept || regularFile(earlier.File) || regularFile(earlier.JSON) {
		t.Errorf("Plan() = %v, %s's plan %v, its earlier files there %v and %v, want them gone",
			err, cdn, kept, regularFile(earlier.File), regularFile(earlier.JSON))
	}
}

func regularFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// A unit's plan is for applying only where it succeeded: a failed unit's,
// and one whose error was ignored, which Terragrunt reports succeeded,
// saved nothing to apply, whatever files it left.
func TestPlanSavesPlansOnlyOfTheUnitsThatSucceeded(t *testing.T) {
	a, b, c := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b"), mustPath(t, "acme-prod/c")
	s := script{
		units: []terragrunt.Unit{{Path: a}, {Path: b}, {Path: c}},
		report: []byte(`[{"Name": "acme-prod/a", "Result": "succeeded"},
			{"Name": "acme-prod/b", "Result": "succeeded", "Reason": "error ignored", "Cause": "all"},
			{"Name": "acme-prod/c", "Result": "failed", "Reason": "run error", "Cause": "exit status 1"}]`),
		saved: map[unit.Path][]byte{a: []byte(`{}`), b: []byte(`{}`), c: []byte(`{}`)},
		err:   runnertest.Exit(1),
	}

	got, err := s.plan(t, terragrunt.RunInput{})

	if err != nil || len(got.Plans) != 1 || got.Plans[a].File == "" {
		t.Errorf("Plan() saved %v, %v, want %s's alone", got.Plans, err, a)
	}
	if r := resultsByUnit(got.Results)[b]; r.Status != terragrunt.StatusErrorIgnored || r.Cause != "all" {
		t.Errorf("Plan() result of %s = %s for %q, want its error ignored by the rule all", b, r.Status, r.Cause)
	}
}

// A destroy's plan is the summary a person approves, never applied
// (decision 49): its plan files go once Terragrunt has written their JSON,
// which is kept.
func TestPlanOfADestroyKeepsTheJSONAlone(t *testing.T) {
	s := planOfProduction(t)
	runDir := t.TempDir()
	in := s.prepared(t, terragrunt.RunInput{Dir: runDir})
	planDir := terragrunt.PlanDir(runDir)
	fake := runnertest.New()
	fake.SeedStream(sampleRoot, runArgv(runDir, unitPaths(s.units), "--out-dir", planDir, "--json-out-dir", planDir, "--", "plan", "-destroy"), s.streamed(runDir))

	got, err := terragrunt.Client{Runner: fake}.Plan(t.Context(), terragrunt.PlanInput{RunInput: in, Destroy: true})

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

func TestRunWritesTheLogAsTerragruntWroteIt(t *testing.T) {
	s := planOfProduction(t)
	var log bytes.Buffer

	_, err := s.plan(t, terragrunt.RunInput{Log: &log})

	if err != nil || !bytes.Equal(log.Bytes(), s.log) {
		t.Errorf("Plan() wrote a log of %d bytes, %v, want the %d Terragrunt wrote", log.Len(), err, len(s.log))
	}
}

// failingWriter refuses every write.
type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

func TestRunCarriesOnPastALogThatFails(t *testing.T) {
	full := errors.New("disk full")
	var events int

	got, err := planOfProduction(t).plan(t, terragrunt.RunInput{Log: failingWriter{full}, Events: func(terragrunt.Event) { events++ }})

	if !errors.Is(err, full) || len(got.Results) != len(production(t)) || events == 0 {
		t.Errorf("Plan() = %d results, %d events, %v, want every result and event, and the log's error", len(got.Results), events, err)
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

	got, err := s.apply(t, terragrunt.RunInput{}, "/plans")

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

	got, err := applyOfProduction(t).apply(t, terragrunt.RunInput{}, "/plans")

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

// The report names the failed unit an early exit needed by its folder
// name alone: the run's one failed unit of that name is it, and where two
// are, it names none, the cause keeping Terragrunt's own words.
func TestRunReadsWhichUnitAnEarlyExitNeeded(t *testing.T) {
	a, b, c := mustPath(t, "x/database"), mustPath(t, "y/database"), mustPath(t, "x/service")
	failed := func(name string) string {
		return `{"Name": "` + name + `", "Result": "failed", "Reason": "run error", "Cause": "error occurred"}`
	}
	exited := `{"Name": "x/service", "Result": "early exit", "Reason": "ancestor error", "Cause": "database"}`
	tests := []struct {
		name   string
		report string
		want   unit.Path
	}{
		{"names the one failed unit of that name", `[` + failed("x/database") + `, {"Name": "y/database", "Result": "succeeded"}, ` + exited + `]`, a},
		{"names none of two failed units of that name", `[` + failed("x/database") + `, ` + failed("y/database") + `, ` + exited + `]`, unit.Path{}},
		{"names no unit that didn't fail", `[{"Name": "x/database", "Result": "succeeded"}, {"Name": "y/database", "Result": "succeeded"}, ` + exited + `]`, unit.Path{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{units: []terragrunt.Unit{{Path: a}, {Path: b}, {Path: c}}, report: []byte(tt.report), err: runnertest.Exit(1)}

			got, err := s.plan(t, terragrunt.RunInput{})

			if err != nil {
				t.Fatalf("Plan() error = %v", err)
			}
			if r := resultsByUnit(got.Results)[c]; r.Ancestor != tt.want || r.Cause != "database" {
				t.Errorf("Plan() result of %s needed %q for %q, want %q for Terragrunt's %q", c, r.Ancestor, r.Cause, tt.want, "database")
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

// Each unit of the run has one result: a unit the report gives no row
// reads as not run, the report's own rows kept, and the run says so.
func TestRunReadsAUnitTheReportLeavesOutAsNotRun(t *testing.T) {
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	s := script{units: []terragrunt.Unit{{Path: a}, {Path: b}}, report: []byte(`[{"Name": "acme-prod/a", "Result": "succeeded"}]`)}

	got, err := s.plan(t, terragrunt.RunInput{})

	if !errors.Is(err, terragrunt.ErrUnreported) || len(got.Results) != 2 ||
		got.Results[0].Unit != a || got.Results[0].Status != terragrunt.StatusSucceeded ||
		got.Results[1].Unit != b || got.Results[1].Status != terragrunt.StatusNotRun {
		t.Errorf("Plan() = %v, %v, want %s succeeded, %s not run, and ErrUnreported", got.Results, err, a, b)
	}
	wantKind(t, err, errkind.KindVersion)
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

func TestRunRefusesAReportItCantRead(t *testing.T) {
	tests := []struct{ name, report string }{
		{"refuses one that isn't JSON", `[{"Name": `},
		{"refuses one naming a unit the run didn't run", `[{"Name": "acme-prod/b", "Result": "succeeded"}]`},
		{"refuses one naming a unit outside the root", `[{"Name": "/elsewhere/acme-prod/a", "Result": "succeeded"}]`},
		{"refuses one giving a unit twice", `[{"Name": "acme-prod/a", "Result": "failed"}, {"Name": "acme-prod/a", "Result": "succeeded"}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{units: []terragrunt.Unit{{Path: mustPath(t, "acme-prod/a")}}, report: []byte(tt.report)}

			_, err := s.plan(t, terragrunt.RunInput{})

			if !errors.Is(err, terragrunt.ErrUnreadableReport) {
				t.Errorf("Plan() error = %v, want ErrUnreadableReport", err)
			}
			wantKind(t, err, errkind.KindVersion)
		})
	}
}

// notRun reports whether results are a StatusNotRun for each of units, in
// their order, and nothing else.
func notRun(results []terragrunt.Result, units []terragrunt.Unit) bool {
	return slices.EqualFunc(results, units, func(r terragrunt.Result, u terragrunt.Unit) bool {
		return r.Unit == u.Path && r.Status == terragrunt.StatusNotRun
	})
}

// A run that ends without a report of its own can't say how its units
// ended, so each reads as not run: one an earlier run left in its folder
// is none of its own.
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

			if !errors.Is(err, terragrunt.ErrNoReport) || !notRun(got.Results, production(t)) || len(got.Plans) != 0 {
				t.Errorf("Plan() = %v, %d plans, %v, want each unit not run, no plan, and ErrNoReport", got.Results, len(got.Plans), err)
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
	if !ok || e.Said != want || !notRun(got.Results, broken) {
		t.Fatalf("Plan() = %v, %v, want the unit not run and an error saying %q", got.Results, err, want)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
		t.Errorf("Plan() error kind = %q, want %q", kind, errkind.KindConfig)
	}
	if exit, ok := errors.AsType[*runner.ExitError](err); !ok || exit.Code != 1 {
		t.Errorf("Plan() error = %v, want it to carry Terragrunt's exit status", err)
	}
}

func TestRunWithTerragruntMissingIsErrNotInstalled(t *testing.T) {
	s := script{units: production(t), err: fmt.Errorf("terragrunt: %w", runner.ErrNotFound)}

	_, err := s.plan(t, terragrunt.RunInput{})

	if !errors.Is(err, terragrunt.ErrNotInstalled) {
		t.Errorf("Plan() error = %v, want ErrNotInstalled", err)
	}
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

// The runner hands the log over as the pipe gives it, a line in pieces
// and the last line with no newline. Hand-made lines.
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
