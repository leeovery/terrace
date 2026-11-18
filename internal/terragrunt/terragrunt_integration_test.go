//go:build integration

package terragrunt_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

func TestVersionsReadThePinnedTools(t *testing.T) {
	d := newDemo(t, "fresh")
	c := d.client()

	got, err := c.Versions(t.Context(), d.root)

	if err != nil {
		t.Fatalf("Versions() error = %v", err)
	}
	if got.Terragrunt.String() != "1.1.6" || got.Tool != terragrunt.ToolOpenTofu || got.ToolVersion.String() != "1.12.1" {
		t.Errorf("Versions() = Terragrunt %s, %s %s, want mise.toml's Terragrunt 1.1.6 and OpenTofu 1.12.1", got.Terragrunt, got.Tool, got.ToolVersion)
	}
	r := c.Runner.(*recording)
	d.sample(t, "version/terragrunt.stdout", r.output(t, "--version").Stdout)
	d.sample(t, "version/tool.stdout", r.output(t, "--no-color", "--log-level", "error", "run", "--no-filters-file", "--", "version").Stdout)
}

func TestVersionsRefuseAToolTerragruntCantFind(t *testing.T) {
	d := newDemo(t, "fresh")
	c := d.client("TG_TF_PATH=terrace-no-such-tofu")

	_, err := c.Versions(t.Context(), d.root)

	if kind, _ := errkind.Of(err); kind != errkind.KindVersion {
		t.Fatalf("Versions() with no tool = %v, want a refusal of kind version", err)
	}
	r := c.Runner.(*recording)
	d.sample(t, "version/tool-not-found.stderr", r.output(t, "--no-color", "--log-level", "error", "run", "--no-filters-file", "--", "version").Stderr)
}

// addStack copies the stacks probe's stack into the estate at folder, its
// catalog in a folder of the world's outside the estate, as an estate's
// catalog is a repo of its own: find takes a catalog's units for units.
func addStack(t *testing.T, d demo, folder string) {
	t.Helper()
	probe := filepath.Join(moduleRoot(t), "spikes", "stacks-probe")
	catalog := filepath.Join(d.world, "home", "catalog")
	copied := func(from, to string, swap ...string) {
		b, err := os.ReadFile(filepath.Join(probe, filepath.FromSlash(from)))
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, to, strings.NewReplacer(swap...).Replace(string(b)))
	}
	copied("catalog/modules/thing/main.tf", filepath.Join(catalog, "modules", "thing", "main.tf"))
	copied("catalog/units/thing/terragrunt.hcl", filepath.Join(catalog, "units", "thing", "terragrunt.hcl"),
		"${get_repo_root()}/catalog", catalog)
	copied("live/env-a/terragrunt.stack.hcl", filepath.Join(d.root, filepath.FromSlash(folder), "terragrunt.stack.hcl"),
		"../../catalog", catalog)
}

// Discovery takes a stack's generated units, never the stack, and every
// unit whatever its exclude block says (decision 50).
func TestDiscoverFindsAStacksUnitsAndEveryExcludedOne(t *testing.T) {
	d := newDemo(t, "applied")
	addStack(t, d, "acme-staging/staging/stack")
	c := d.client()

	got := d.discover(t, c, terragrunt.DiscoverInput{Target: unit.Root()})

	var units []unit.Path
	for _, u := range got {
		units = append(units, u.Path)
	}
	for _, want := range mustPaths(t,
		"acme-staging/staging/stack/first", "acme-staging/staging/stack/.terragrunt-stack/second",
		"acme-prod/production/data/eu-west-1/etl", "acme-shared/shared/network/eu-west-1/transit",
	) {
		if !slices.Contains(units, want) {
			t.Errorf("Discover(.) found %v, want %s among them", units, want)
		}
	}
	if stack := mustPath(t, "acme-staging/staging/stack"); slices.Contains(units, stack) {
		t.Errorf("Discover(.) found %v, want the stack %s left out", units, stack)
	}
	r := c.Runner.(*recording)
	d.sample(t, "find/estate.json", r.output(t, "find", "--no-filters-file", "--non-interactive", "--no-color",
		"--json", "--dependencies", "--dag").Stdout)
}

// A run's report says which units their exclude blocks leave out, as
// Terragrunt's own run of the command does: over a unit excluded from
// applies alongside its dependencies, and one excluded from plans.
func TestARunReportsTheUnitsExcludeBlocksLeaveOut(t *testing.T) {
	d := newDemo(t, "fresh")
	scratch := filepath.Join(d.root, "scratch")
	thing := "resource \"terraform_data\" \"x\" {\n  input = \"x\"\n}\n\noutput \"o\" {\n  value = \"v\"\n}\n"
	dep := func(on string) string {
		return "dependency \"" + on + "\" {\n  config_path  = \"../" + on + "\"\n  mock_outputs = { o = \"m\" }\n}\n"
	}
	for name, hcl := range map[string]string{
		"a": "",
		"b": dep("a") + "exclude {\n  if                   = true\n  actions              = [\"apply\"]\n  exclude_dependencies = true\n}\n",
		"c": "",
		"d": "exclude {\n  if      = true\n  actions = [\"plan\"]\n}\n",
	} {
		writeFile(t, filepath.Join(scratch, name, "main.tf"), thing)
		writeFile(t, filepath.Join(scratch, name, "terragrunt.hcl"), hcl)
	}
	c := d.client()
	found := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch")})
	if len(found) != 4 {
		t.Fatalf("Discover(scratch) = %v, want its four units", found)
	}
	for _, verb := range []config.Verb{config.VerbPlan, config.VerbApply} {
		t.Run(string(verb), func(t *testing.T) {
			in := terragrunt.RunInput{Root: d.root, Units: found, Dir: physicalTempDir(t)}
			run := c.Plan
			if verb == config.VerbApply {
				run = func(ctx context.Context, p terragrunt.PlanInput) (terragrunt.Outcome, error) {
					return c.Apply(ctx, terragrunt.ApplyInput{RunInput: p.RunInput, Verb: verb})
				}
			}

			got, err := run(t.Context(), terragrunt.PlanInput{RunInput: in})

			if err != nil {
				t.Fatalf("%s of scratch error = %v", verb, err)
			}
			var excluded []string
			for _, r := range got.Results {
				if r.Status == terragrunt.StatusExcluded && r.Reason == terragrunt.ReasonExcludeBlock {
					excluded = append(excluded, strings.TrimPrefix(r.Unit.String(), "scratch/"))
				}
			}
			slices.Sort(excluded)
			if want := terragruntsOwnExclusions(t, d, scratch, verb); !slices.Equal(excluded, want) {
				t.Errorf("%s of scratch excluded %q, Terragrunt's own run %q", verb, excluded, want)
			}
		})
	}
}

// --affected takes the target's units changed on the branch since main,
// and --with-deps beside it their dependencies too, the estate at its
// repo's top or in a folder below it.
func TestDiscoverTakesTheUnitsChangedFromMain(t *testing.T) {
	tests := []struct {
		name  string
		below string
		flags terragrunt.Flags
		want  []string
		// sample names the sample of find's changed units, where one's kept.
		sample string
	}{
		{"takes the changed unit", "", terragrunt.Flags{Affected: true}, []string{"api/eu-west-1/service"}, ""},
		{
			"takes it with its dependencies", "", terragrunt.Flags{Affected: true, WithDeps: true},
			[]string{"api/eu-west-1/database", "api/eu-west-1/service", "platform/eu-west-1/vpc"}, "",
		},
		{
			"takes the changed unit of an estate below its repo's top", "live", terragrunt.Flags{Affected: true},
			[]string{"api/eu-west-1/service"}, "find/changed-below-the-top.json",
		},
		{
			"takes it with its dependencies in an estate below its repo's top", "live", terragrunt.Flags{Affected: true, WithDeps: true},
			[]string{"api/eu-west-1/database", "api/eu-west-1/service", "platform/eu-west-1/vpc"}, "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newDemo(t, "fresh")
			if tt.below != "" {
				d = d.movedBelow(t, tt.below)
			}
			d.changeOnABranch(t, filepath.Join("acme-prod", "production", "api", "eu-west-1", "service", "terragrunt.hcl"))
			c := d.client()

			got := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "acme-prod/production"), Flags: tt.flags})

			if tt.sample != "" {
				target := "./" + tt.below + "/acme-prod/production"
				d.sample(t, tt.sample, c.Runner.(*recording).output(t, "find", "--no-filters-file", "--non-interactive", "--no-color",
					"--json", "--dependencies", "--dag", "--filter", target+" | [main...HEAD]", "--filter", target+"/** | [main...HEAD]").Stdout)
			}
			var units []string
			for _, u := range got {
				units = append(units, strings.TrimPrefix(u.Path.String(), "acme-prod/production/"))
			}
			slices.Sort(units)
			if !slices.Equal(units, tt.want) {
				t.Errorf("Discover(acme-prod/production, %+v) = %q, want %q", tt.flags, units, tt.want)
			}
		})
	}
}

// A git work tree checked out inside the estate, as an agent's is under
// .claude/worktrees, holds another checkout's units: discovery leaves them
// out, and a plan of the root's units runs the estate's alone.
func TestDiscoverLeavesOutAWorkTreeInsideTheEstate(t *testing.T) {
	d := newDemo(t, "fresh")
	c := d.client()
	before := d.discover(t, c, terragrunt.DiscoverInput{Target: unit.Root()})
	d.git(t, "worktree", "add", "-q", "-b", "agent", filepath.Join(d.root, ".claude", "worktrees", "agent"))

	got := d.discover(t, c, terragrunt.DiscoverInput{Target: unit.Root()})

	if !slices.Equal(unitPaths(got), unitPaths(before)) {
		t.Fatalf("Discover(.) with a work tree inside = %v, want the estate's own %v", unitPaths(got), unitPaths(before))
	}
	plan, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: got, Dir: physicalTempDir(t)})
	if err != nil || len(plan.Results) != len(got) {
		t.Errorf("Plan(.) with a work tree inside = %d results, %v, want the estate's %d", len(plan.Results), err, len(got))
	}
}

// movedBelow is d with its estate moved into folder, below its repo's
// top, on main.
func (d demo) movedBelow(t *testing.T, folder string) demo {
	t.Helper()
	entries, err := os.ReadDir(d.root)
	if err != nil {
		t.Fatal(err)
	}
	moved := []string{"mv"}
	for _, e := range entries {
		if e.Name() != ".git" && e.Name() != ".gitignore" {
			moved = append(moved, e.Name())
		}
	}
	if err := os.Mkdir(filepath.Join(d.root, folder), 0o755); err != nil {
		t.Fatal(err)
	}
	d.git(t, append(moved, folder)...)
	d.git(t, "commit", "-qm", "Move the estate below the repo's top")
	d.root = filepath.Join(d.root, folder)
	return d
}

// changeOnABranch commits a change to the file at path, from the estate's
// root, on a branch off main.
func (d demo) changeOnABranch(t *testing.T, path string) {
	t.Helper()
	file := filepath.Join(d.root, path)
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, file, string(b)+"\n# changed on a branch\n")
	d.git(t, "switch", "-q", "-c", "change")
	d.git(t, "commit", "-qam", "Change "+path)
}

// git runs git in d's estate, as the world runs it.
func (d demo) git(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir, cmd.Env = d.root, d.env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

// terragruntsOwnExclusions are the units Terragrunt's own run of verb in
// dir reports excluded, by name.
func terragruntsOwnExclusions(t *testing.T, d demo, dir string, verb config.Verb) []string {
	t.Helper()
	report := filepath.Join(t.TempDir(), "report.json")
	cmd := exec.CommandContext(t.Context(), "terragrunt", "run", "--all", "--no-filters-file", "--non-interactive", "--report-file", report, "--", string(verb))
	cmd.Dir, cmd.Env = dir, d.env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("terragrunt run --all %s: %v\n%s", verb, err, out)
	}
	b, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	var rows []struct {
		Name   string `json:"Name"`
		Result string `json:"Result"`
	}
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, r := range rows {
		if r.Result == "excluded" {
			names = append(names, r.Name)
		}
	}
	slices.Sort(names)
	return names
}

// eventLog keeps a run's events.
type eventLog struct{ events []terragrunt.Event }

func (l *eventLog) add(e terragrunt.Event) { l.events = append(l.events, e) }

func TestPlanSavesEachUnitsPlanInItsOwnFolder(t *testing.T) {
	d := newDemo(t, "applied")
	c := d.client()
	target := mustPath(t, "acme-prod/production")
	found := d.discover(t, c, terragrunt.DiscoverInput{Target: target})
	runDir := physicalTempDir(t)
	var log bytes.Buffer
	events := &eventLog{}

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{
		Root: d.root, Units: found, Dir: runDir, Events: events.add, Log: &log})

	if err != nil {
		t.Fatalf("Plan(%s) error = %v", target, err)
	}
	if len(got.Plans) != len(found) {
		t.Fatalf("Plan(%s) saved %d plans of %d units, want one each", target, len(got.Plans), len(found))
	}
	files := map[string]bool{}
	for u, p := range got.Plans {
		if want := terragrunt.SavedPlanOf(got.PlanDir, u); p != want {
			t.Errorf("Plan(%s) saved %s's plan at %v, want %v", target, u, p, want)
		}
		files[p.File] = true
	}
	if len(files) != len(found) {
		t.Errorf("Plan(%s) saved %d distinct plan files for %d units", target, len(files), len(found))
	}
	for _, r := range got.Results {
		if r.Status != terragrunt.StatusSucceeded {
			t.Errorf("Plan(%s): %s %s, want succeeded", target, r.Unit, r.Status)
		}
	}
	etl, stream := mustPath(t, "acme-prod/production/data/eu-west-1/etl"), mustPath(t, "acme-prod/production/data/eu-west-1/stream")
	if !slices.ContainsFunc(got.Results, func(r terragrunt.Result) bool { return r.Unit == etl && slices.Equal(r.MockFrom, []unit.Path{stream}) }) {
		t.Errorf("Plan(%s) results %v, want %s planned against %s's mock outputs", target, got.Results, etl, stream)
	}
	if !slices.ContainsFunc(events.events, func(e terragrunt.Event) bool { return e.Kind == terragrunt.EventOutput && !e.Unit.IsZero() }) {
		t.Errorf("Plan(%s) streamed no output naming its unit", target)
	}
	d.sample(t, "plan/production.log", log.Bytes(), runDir, sampleRun)
	report, err := os.ReadFile(filepath.Join(runDir, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	d.sample(t, "plan/production.report.json", report, runDir, sampleRun)
	for u, p := range got.Plans {
		b, err := os.ReadFile(p.JSON)
		if err != nil {
			t.Fatal(err)
		}
		d.sample(t, "plan/production/"+strings.TrimPrefix(u.String(), "acme-prod/production/")+".json", b, runDir, sampleRun)
	}
}

// Terragrunt lays a plan out by its unit's path from the folder it runs
// in, so a dependency outside the target would climb out of the plans'
// folder were the run started in the target's.
func TestPlanWithDepsKeepsEveryPlanInsideItsFolder(t *testing.T) {
	d := newDemo(t, "applied")
	c := d.client()
	found := d.discover(t, c, terragrunt.DiscoverInput{
		Target: mustPath(t, "acme-prod/production/api/eu-west-1/database"),
		Flags:  terragrunt.Flags{WithDeps: true},
	})
	runDir := physicalTempDir(t)

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: found, Dir: runDir})

	if err != nil {
		t.Fatalf("Plan(database with its dependencies) error = %v", err)
	}
	want := mustPaths(t, "acme-prod/production/platform/eu-west-1/vpc", "acme-prod/production/api/eu-west-1/database")
	for _, u := range want {
		p, ok := got.Plans[u]
		if !ok || !strings.HasPrefix(p.File, runDir+string(filepath.Separator)) {
			t.Errorf("Plan(database with its dependencies) saved %s's plan at %v, want it inside %s", u, p, runDir)
		}
	}
}

func TestApplyFromSavedPlansReportsAFailureAndWhatItStopped(t *testing.T) {
	d := newDemo(t, "applied")
	c := d.client("TERRACE_DEMO_FAIL=1")
	found := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "acme-prod/production")})
	planDir := physicalTempDir(t)
	plan, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: found, Dir: planDir})
	if err != nil {
		t.Fatal(err)
	}
	etl := mustPath(t, "acme-prod/production/data/eu-west-1/etl")
	round1 := slices.DeleteFunc(slices.Clone(found), func(u terragrunt.Unit) bool { return u.Path == etl })
	runDir := physicalTempDir(t)
	var log bytes.Buffer

	got, err := c.Apply(t.Context(), terragrunt.ApplyInput{
		Root: d.root, Units: round1, Dir: runDir, Log: &log,
		Verb:  config.VerbApply,
		Plans: plan.PlanDir,
	})

	if err != nil {
		t.Fatalf("Apply() error = %v, want the failure in its results", err)
	}
	database := mustPath(t, "acme-prod/production/api/eu-west-1/database")
	byUnit := map[unit.Path]terragrunt.Result{}
	for _, r := range got.Results {
		byUnit[r.Unit] = r
	}
	if r := byUnit[database]; r.Status != terragrunt.StatusFailed || !slices.Contains(r.Diagnostic, "Error: local-exec provisioner error") {
		t.Errorf("Apply() %s = %s with diagnostic %q, want failed with OpenTofu's", database, r.Status, r.Diagnostic)
	}
	for _, u := range mustPaths(t, "acme-prod/production/api/eu-west-1/service", "acme-prod/production/ops/eu-west-1/alarms") {
		if r := byUnit[u]; r.Status != terragrunt.StatusEarlyExit || r.Ancestor != database {
			t.Errorf("Apply() %s = %s needing %q, want an early exit needing %s", u, r.Status, r.Ancestor, database)
		}
	}
	if _, ok := byUnit[etl]; ok {
		t.Errorf("Apply() ran %s, which the apply left out", etl)
	}
	d.sample(t, "apply/production-fail.log", log.Bytes(), runDir, sampleRun, planDir, samplePlanRun)
	report, err := os.ReadFile(filepath.Join(runDir, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	d.sample(t, "apply/production-fail.report.json", report, runDir, sampleRun, planDir, samplePlanRun)
}

// Terragrunt fails a run whose config it can't read before any unit runs:
// no unit's result says so, only its own error lines.
func TestPlanOfABrokenConfigIsAnErrorSayingWhatTerragruntSaid(t *testing.T) {
	d := newDemo(t, "fresh")
	broken := filepath.Join(d.root, "scratch", "broken")
	writeFile(t, filepath.Join(broken, "main.tf"), "")
	writeFile(t, filepath.Join(broken, "terragrunt.hcl"), "locals {\n  x = local.y\n}\n")
	c := d.client()
	found := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch/broken")})
	runDir := physicalTempDir(t)
	var log bytes.Buffer

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: found, Dir: runDir, Log: &log})

	e, ok := errors.AsType[*terragrunt.Error](err)
	if !ok || e.Said == "" || len(got.Results) != 0 {
		t.Fatalf("Plan(a broken config) = %v, %v, want no results and an error saying what Terragrunt said", got.Results, err)
	}
	d.sample(t, "plan/broken.log", log.Bytes(), runDir, sampleRun)
	report, err := os.ReadFile(filepath.Join(runDir, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	d.sample(t, "plan/broken.report.json", report, runDir, sampleRun)
}

func TestApplyWithNoPlanPhaseApplies(t *testing.T) {
	d := newDemo(t, "applied")
	c := d.client()
	found := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "acme-staging/staging/api/eu-west-1/service")})

	got, err := c.Apply(t.Context(), terragrunt.ApplyInput{
		Root: d.root, Units: found, Dir: physicalTempDir(t),
		Verb: config.VerbApply,
	})

	if err != nil || len(got.Results) != 1 || got.Results[0].Status != terragrunt.StatusSucceeded {
		t.Errorf("Apply(staging's api/service) = %v, %v, want it applied", got.Results, err)
	}
}

// The hold switch keeps the unit planning until the test cancels: the
// cancel reaches the run's whole process group, and the run reads as
// signalled though Terragrunt exits 0.
func TestPlanCancelledThroughItsProcessGroupIsSignalled(t *testing.T) {
	d := newDemo(t, "applied")
	hold := filepath.Join(t.TempDir(), "hold")
	writeFile(t, hold, "")
	c := d.client("TERRACE_DEMO_HOLD=" + hold)
	found := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "acme-prod/production/platform/eu-west-1/vpc")})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cancelOnHold := func(e terragrunt.Event) {
		if strings.HasPrefix(e.Text, "holding while") {
			cancel()
		}
	}

	got, err := c.Plan(ctx, terragrunt.PlanInput{
		Root: d.root, Units: found, Dir: physicalTempDir(t), Events: cancelOnHold})

	if !got.Signalled || !errors.Is(err, context.Canceled) {
		t.Errorf("Plan(held, then cancelled) = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
	}
}
