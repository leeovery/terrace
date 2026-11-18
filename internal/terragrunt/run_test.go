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

// seedEmptyRun answers want, its folder <run> as runDir, with a run of no
// results.
func seedEmptyRun(runDir, want string) *runnertest.Fake {
	fake := runnertest.New()
	fake.SeedStream(sampleRoot, strings.ReplaceAll(want, "<run>", runDir), runnertest.Streamed{
		Files: map[string][]byte{filepath.Join(runDir, "report.json"): []byte("[]")},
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
			fake := seedEmptyRun(runDir, tt.want)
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
		{"applies a destroy's saved plans", config.VerbDestroy, "/plans", runFlags + filters + " --out-dir /plans -- apply"},
		{"applies with no plan phase", config.VerbApply, "", runFlags + filters + " -- apply"},
		{"destroys with no plan phase", config.VerbDestroy, "", runFlags + filters + " -- destroy"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runDir := t.TempDir()
			fake := seedEmptyRun(runDir, tt.want)
			in := terragrunt.ApplyInput{Root: sampleRoot, Units: ab, Dir: runDir, Verb: tt.verb, Plans: tt.plans}

			_, err := terragrunt.Client{Runner: fake}.Apply(t.Context(), in)

			ranAsWanted(t, fake, runDir, tt.want, err)
		})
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
	fake := seedEmptyRun(runDir, runFlags+" --filter ./acme-prod/a -- apply")
	c := terragrunt.Client{Runner: fake, Environ: []string{"PATH=/bin", "AWS_ACCESS_KEY_ID=AKIA", "TG_FILTER=./b"}}

	_, err := c.Apply(t.Context(), terragrunt.ApplyInput{
		Root: sampleRoot, Units: units, Dir: runDir, Profile: "acme-prod",
		Verb: config.VerbApply,
	})

	want := []string{"PATH=/bin", "AWS_PROFILE=acme-prod"}
	if ran := fake.Ran(); err != nil || len(ran) != 1 || !slices.Equal(ran[0].Env, want) {
		t.Errorf("Apply() ran %v, %v, want it run with %q", ran, err, want)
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
// name alone: the run's dependencies say which unit that is, where one
// does.
func TestRunReadsWhichUnitAnEarlyExitNeeded(t *testing.T) {
	a, b, c := mustPath(t, "x/database"), mustPath(t, "y/database"), mustPath(t, "x/service")
	vpc := mustPath(t, "x/vpc")
	tests := []struct {
		name  string
		units []terragrunt.Unit
		want  unit.Path
	}{
		{"names a dependency", []terragrunt.Unit{{Path: a}, {Path: b}, {Path: c, Dependencies: []unit.Path{a}}}, a},
		{
			"names a dependency's dependency",
			[]terragrunt.Unit{{Path: a}, {Path: b}, {Path: vpc, Dependencies: []unit.Path{a}}, {Path: c, Dependencies: []unit.Path{vpc}}},
			a,
		},
		{"names none of two failed dependencies of that name", []terragrunt.Unit{{Path: a}, {Path: b}, {Path: c, Dependencies: []unit.Path{a, b}}}, unit.Path{}},
		{"names no failed unit it doesn't need", []terragrunt.Unit{{Path: a}, {Path: b}, {Path: c}}, unit.Path{}},
	}
	// A hand-made report: both databases fail, and x/service exits early.
	report := []byte(`[
		{"Name": "x/database", "Result": "failed", "Reason": "run error", "Cause": "error occurred"},
		{"Name": "y/database", "Result": "failed", "Reason": "run error", "Cause": "error occurred"},
		{"Name": "x/service", "Result": "early exit", "Reason": "ancestor error", "Cause": "database"}
	]`)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{units: tt.units, report: report, err: runnertest.Exit(1)}

			got, err := s.plan(t, terragrunt.RunInput{})

			if err != nil {
				t.Fatalf("Plan() error = %v", err)
			}
			if r := resultsByUnit(got.Results)[c]; r.Ancestor != tt.want {
				t.Errorf("Plan() result of %s needed %q, want %q", c, r.Ancestor, tt.want)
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

func TestRunRefusesAReportItCantRead(t *testing.T) {
	tests := []struct{ name, report string }{
		{"refuses one that isn't JSON", `[{"Name": `},
		{"refuses one naming a unit the run didn't run", `[{"Name": "acme-prod/b", "Result": "succeeded"}]`},
		{"refuses one naming a unit outside the root", `[{"Name": "/elsewhere/acme-prod/a", "Result": "succeeded"}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := script{units: []terragrunt.Unit{{Path: mustPath(t, "acme-prod/a")}}, report: []byte(tt.report)}

			_, err := s.plan(t, terragrunt.RunInput{})

			if !errors.Is(err, terragrunt.ErrUnreadableReport) {
				t.Errorf("Plan() error = %v, want ErrUnreadableReport", err)
			}
		})
	}
}

// A run that ends without a report of its own can't say how its units
// ended: one an earlier run left in its folder is none of its own.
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

			if !errors.Is(err, terragrunt.ErrNoReport) || len(got.Results) != 0 {
				t.Errorf("Plan() = %v, %v, want no results and ErrNoReport", got.Results, err)
			}
		})
	}
}

func (s script) withoutReport() script {
	s.report = nil
	return s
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
	if !ok || e.Said != want || len(got.Results) != 0 {
		t.Fatalf("Plan() = %v, %v, want no results and an error saying %q", got.Results, err, want)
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
