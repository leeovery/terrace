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

// toolVersionArgs are the arguments of a check of the tools of units.
func toolVersionArgs(units []unit.Path) []string {
	args := []string{
		"run", "--all", "--no-filters-file", "--non-interactive", "--no-color",
		"--log-format", "json", "--log-show-abs-paths", "--no-stack-generate",
		"--experiment", "optional-dependency-outputs", "--no-dependency-outputs",
	}
	for _, u := range units {
		args = append(args, "--filter", "./"+u.String())
	}
	return append(args, "--", "version")
}

// The applied world's units read outputs from their dependencies, which
// the check of their tools reads none of.
func TestVersionsReadThePinnedTools(t *testing.T) {
	d := newDemo(t, "applied")
	c := d.client()
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "acme-prod/production")})

	tg, err := c.TerragruntVersion(t.Context(), d.root)
	if err != nil || tg.String() != "1.1.6" {
		t.Fatalf("TerragruntVersion() = %s, %v, want mise.toml's 1.1.6", tg, err)
	}
	got, err := c.ToolVersions(t.Context(), d.root, units)

	if err != nil || len(got) != len(units) {
		t.Fatalf("ToolVersions() = %v, %v, want each of %d units'", got, err, len(units))
	}
	for u, v := range got {
		if v.Tool != terragrunt.ToolOpenTofu || v.Version.String() != "1.12.1" {
			t.Errorf("ToolVersions() of %s = %s %s, want mise.toml's OpenTofu 1.12.1", u, v.Tool, v.Version)
		}
	}
	r := c.Runner.(*recording)
	d.sample(t, "version/terragrunt.stdout", r.output(t, "--version").Stdout)
	d.sample(t, "version/tools.stdout", r.output(t, toolVersionArgs(unitPaths(units))...).Stdout)
}

func TestVersionsRefuseAToolTerragruntCantFind(t *testing.T) {
	d := newDemo(t, "fresh")
	c := d.client("TG_TF_PATH=terrace-no-such-tofu")
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "acme-prod/production/platform")})

	_, err := c.ToolVersions(t.Context(), d.root, units)

	if kind, _ := errkind.Of(err); kind != errkind.KindVersion || !errors.Is(err, terragrunt.ErrToolNotFound) {
		t.Fatalf("ToolVersions() with no tool = %v, want ErrToolNotFound, a refusal of kind version", err)
	}
	r := c.Runner.(*recording)
	d.sample(t, "version/tool-not-found.stderr", r.output(t, toolVersionArgs(unitPaths(units))...).Stderr)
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

// --affected takes the target's units changed on the branch since the
// repo's default branch, and --with-deps beside it their dependencies too,
// the estate at its repo's top or in a folder below it. The world's repo
// is on main; one on master names it as origin's HEAD or by
// init.defaultBranch, as Terragrunt reads it.
func TestDiscoverTakesTheUnitsChangedFromTheDefaultBranch(t *testing.T) {
	tests := []struct {
		name  string
		below string
		// master names how the repo, renamed to master, names it its
		// default branch: origin, or config; empty, it stays on main.
		master string
		flags  terragrunt.Flags
		want   []string
		// sample names the sample of find's changed units, where one's kept.
		sample string
	}{
		{"takes the changed unit", "", "", terragrunt.Flags{Affected: true}, []string{"api/eu-west-1/service"}, ""},
		{
			"takes it with its dependencies", "", "", terragrunt.Flags{Affected: true, WithDeps: true},
			[]string{"api/eu-west-1/database", "api/eu-west-1/service", "platform/eu-west-1/vpc"}, "",
		},
		{
			"takes the changed unit of an estate below its repo's top", "live", "", terragrunt.Flags{Affected: true},
			[]string{"api/eu-west-1/service"}, "find/changed-below-the-top.json",
		},
		{
			"takes it with its dependencies in an estate below its repo's top", "live", "", terragrunt.Flags{Affected: true, WithDeps: true},
			[]string{"api/eu-west-1/database", "api/eu-west-1/service", "platform/eu-west-1/vpc"}, "",
		},
		{"takes the changed unit since master, origin's HEAD", "", "origin", terragrunt.Flags{Affected: true}, []string{"api/eu-west-1/service"}, ""},
		{"takes the changed unit since master, init.defaultBranch", "", "config", terragrunt.Flags{Affected: true}, []string{"api/eu-west-1/service"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newDemo(t, "fresh")
			if tt.below != "" {
				d = d.movedBelow(t, tt.below)
			}
			if tt.master != "" {
				d.onMaster(t, tt.master)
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

// onMaster renames d's repo's main branch master, and names master its
// default as how says: origin, as a clone of a master repo's origin's HEAD
// does, or config, as the world's init.defaultBranch. d's estate is at its
// repo's top.
func (d demo) onMaster(t *testing.T, how string) {
	t.Helper()
	d.git(t, "branch", "-m", "main", "master")
	switch how {
	case "origin":
		d.git(t, "remote", "add", "origin", d.root)
		d.git(t, "fetch", "-q", "origin")
		d.git(t, "remote", "set-head", "origin", "master")
	case "config":
		d.git(t, "config", "--global", "init.defaultBranch", "master")
	default:
		t.Fatalf("onMaster(%q): no such way to name the default branch", how)
	}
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

// writeBroken writes a unit whose config Terragrunt can't read at
// scratch/broken in d, and is its path.
func writeBroken(t *testing.T, d demo) unit.Path {
	t.Helper()
	broken := filepath.Join(d.root, "scratch", "broken")
	writeFile(t, filepath.Join(broken, "main.tf"), "")
	writeFile(t, filepath.Join(broken, "terragrunt.hcl"), "locals {\n  x = local.y\n}\n")
	return mustPath(t, "scratch/broken")
}

// Terragrunt's hcl validate refuses a config it can't read at discovery,
// before any unit runs, with HCL's own diagnostics.
func TestDiscoverRefusesAConfigTerragruntCantRead(t *testing.T) {
	d := newDemo(t, "fresh")
	broken := writeBroken(t, d)
	c := d.client()

	got, err := c.Discover(t.Context(), terragrunt.DiscoverInput{Repo: d.repo(t), Target: broken})

	e, ok := errors.AsType[*terragrunt.Error](err)
	if !ok || got != nil || !strings.Contains(e.Said, "Error: ") {
		t.Fatalf("Discover(a broken config) = %v, %v, want no units and HCL's diagnostics", got, err)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
		t.Errorf("Discover(a broken config) error kind = %q, want %q", kind, errkind.KindConfig)
	}
	validated := c.Runner.(*recording).output(t, "hcl", "validate", "--no-filters-file", "--non-interactive", "--no-color", "--no-tips", "--filter", "./"+broken.String())
	d.sample(t, "validate/broken.stdout", validated.Stdout)
	d.sample(t, "validate/broken.stderr", validated.Stderr)
}

// Terragrunt fails a run whose config it can't read before any unit runs:
// each unit reads as not run, and the error says what Terragrunt said.
// Discovery refuses such a config first, so the run is given its unit.
func TestPlanOfABrokenConfigIsAnErrorSayingWhatTerragruntSaid(t *testing.T) {
	d := newDemo(t, "fresh")
	broken := writeBroken(t, d)
	c := d.client()
	runDir := physicalTempDir(t)
	var log bytes.Buffer

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{
		Root: d.root, Units: []terragrunt.Unit{{Path: broken}}, Dir: runDir, Log: &log})

	e, ok := errors.AsType[*terragrunt.Error](err)
	if !ok || e.Said == "" || len(got.Results) != 1 || got.Results[0].Status != terragrunt.StatusNotRun || len(got.Plans) != 0 {
		t.Fatalf("Plan(a broken config) = %v, %v, want %s not run, no plan, and an error saying what Terragrunt said", got.Results, err, broken)
	}
	d.sample(t, "plan/broken.log", log.Bytes(), runDir, sampleRun)
	report, err := os.ReadFile(filepath.Join(runDir, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	d.sample(t, "plan/broken.report.json", report, runDir, sampleRun)
}

// A unit whose error a config's errors block ignores is reported
// succeeded; it reads as its own result, with no plan to apply.
func TestPlanReadsAnIgnoredErrorAsItsOwnResult(t *testing.T) {
	d := newDemo(t, "fresh")
	ignored := filepath.Join(d.root, "scratch", "ignored")
	writeFile(t, filepath.Join(ignored, "main.tf"), "output \"o\" {\n  value = file(\"terrace-no-such-file\")\n}\n")
	writeFile(t, filepath.Join(ignored, "terragrunt.hcl"),
		"errors {\n  ignore \"everything\" {\n    ignorable_errors = [\".*\"]\n    message = \"ignored\"\n  }\n}\n")
	c := d.client()
	found := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch/ignored")})
	runDir := physicalTempDir(t)

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: found, Dir: runDir})

	if err != nil || len(got.Results) != 1 || got.Results[0].Status != terragrunt.StatusErrorIgnored || got.Results[0].Cause != "everything" {
		t.Fatalf("Plan(an ignored error) = %+v, %v, want its error ignored by the rule everything", got.Results, err)
	}
	if len(got.Plans) != 0 {
		t.Errorf("Plan(an ignored error) saved %v, want no plan", got.Plans)
	}
	report, err := os.ReadFile(filepath.Join(runDir, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	d.sample(t, "plan/ignored.report.json", report, runDir, sampleRun)
}

// A dependency with no outputs and no mocks fails its dependent in
// Terragrunt, not OpenTofu: the dependent's diagnostic is Terragrunt's
// error, in its own lines.
func TestPlanKeepsTerragruntsErrorAboutAUnitAsItsDiagnostic(t *testing.T) {
	d := newDemo(t, "fresh")
	scratch := filepath.Join(d.root, "scratch")
	writeFile(t, filepath.Join(scratch, "a", "main.tf"), "output \"o\" {\n  value = \"v\"\n}\n")
	writeFile(t, filepath.Join(scratch, "a", "terragrunt.hcl"), "")
	writeFile(t, filepath.Join(scratch, "b", "main.tf"), "variable \"o\" {}\n")
	writeFile(t, filepath.Join(scratch, "b", "terragrunt.hcl"),
		"dependency \"a\" {\n  config_path = \"../a\"\n}\ninputs = { o = dependency.a.outputs.o }\n")
	c := d.client()
	b := mustPath(t, "scratch/b")
	found := d.discover(t, c, terragrunt.DiscoverInput{Target: b})
	runDir := physicalTempDir(t)
	var log bytes.Buffer

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: found, Dir: runDir, Log: &log})

	if len(got.Results) != 1 || got.Results[0].Status != terragrunt.StatusFailed || len(got.Results[0].Diagnostic) == 0 {
		t.Fatalf("Plan(%s with a dependency of no outputs) = %+v, %v, want it failed with Terragrunt's error", b, got.Results, err)
	}
	r := got.Results[0]
	if first, last := r.Diagnostic[0], r.Diagnostic[len(r.Diagnostic)-1]; first != "Error: Unknown variable" || last != `There is no variable named "dependency".` {
		t.Errorf("Plan(%s) diagnostic = %q, want Terragrunt's error about the input it couldn't read, verbatim", b, r.Diagnostic)
	}
	if !strings.Contains(r.Cause, "detected no outputs") {
		t.Errorf("Plan(%s) cause = %q, want Terragrunt's saying its dependency has no outputs", b, r.Cause)
	}
	d.sample(t, "plan/no-outputs.log", log.Bytes(), runDir, sampleRun)
	report, err := os.ReadFile(filepath.Join(runDir, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	d.sample(t, "plan/no-outputs.report.json", report, runDir, sampleRun)
}

// A destroy is planned with -destroy for its summary, keeping only the
// JSON, then run with no plan phase (decision 49): Terragrunt destroys
// the dependent before what it depends on.
func TestDestroyPlansItsSummaryThenDestroysDependentsFirst(t *testing.T) {
	d := newDemo(t, "applied")
	c := d.client()
	database, service := mustPath(t, "acme-staging/staging/api/eu-west-1/database"), mustPath(t, "acme-staging/staging/api/eu-west-1/service")
	units := []terragrunt.Unit{{Path: database}, {Path: service}}

	plan, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: units, Dir: physicalTempDir(t), Destroy: true})
	if err != nil || len(plan.Plans) != len(units) {
		t.Fatalf("Plan(destroy) = %v, %v, want a plan of each unit", plan.Plans, err)
	}
	for u, p := range plan.Plans {
		saved := terragrunt.SavedPlanOf(plan.PlanDir, u)
		if _, statErr := os.Stat(saved.File); p.File != "" || p.JSON != saved.JSON || !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("Plan(destroy) saved %s's as %+v, its plan file %v, want its JSON alone", u, p, statErr)
		}
		if _, err := os.Stat(p.JSON); err != nil {
			t.Errorf("Plan(destroy) kept no JSON of %s: %v", u, err)
		}
	}
	events := &eventLog{}

	got, err := c.Apply(t.Context(), terragrunt.ApplyInput{
		Root: d.root, Units: units, Dir: physicalTempDir(t), Events: events.add,
		Verb: config.VerbDestroy,
	})

	if err != nil || len(got.Results) != len(units) {
		t.Fatalf("Apply(destroy) = %v, %v, want each unit's result", got.Results, err)
	}
	for _, r := range got.Results {
		if r.Status != terragrunt.StatusSucceeded {
			t.Errorf("Apply(destroy) %s = %s, want succeeded", r.Unit, r.Status)
		}
	}
	if last, first := lastDestroying(events.events, service), firstDestroying(events.events, database); last < 0 || first < 0 || last > first {
		t.Errorf("Apply(destroy) destroyed %s at events %d and %s from %d, want the dependent first", service, last, database, first)
	}
}

// firstDestroying and lastDestroying are the indexes of the first and last
// of events of u's destroy, or -1 where there's none.
func firstDestroying(events []terragrunt.Event, u unit.Path) int {
	return slices.IndexFunc(events, destroying(u))
}

func lastDestroying(events []terragrunt.Event, u unit.Path) int {
	for i, event := range slices.Backward(events) {
		if destroying(u)(event) {
			return i
		}
	}
	return -1
}

func destroying(u unit.Path) func(terragrunt.Event) bool {
	return func(e terragrunt.Event) bool { return e.Unit == u && e.Command == "destroy" }
}

// The report names the root's own unit by the root's folder name: a run of
// it beside another unit reads each its own result, and lays its plan out
// where SavedPlanOf says.
func TestPlanReadsTheRootsOwnUnit(t *testing.T) {
	d := newDemo(t, "fresh")
	writeFile(t, filepath.Join(d.root, "main.tf"), "")
	writeFile(t, filepath.Join(d.root, "terragrunt.hcl"), "")
	other := mustPath(t, "scratch/other")
	writeFile(t, filepath.Join(d.root, "scratch", "other", "main.tf"), "")
	writeFile(t, filepath.Join(d.root, "scratch", "other", "terragrunt.hcl"), "")
	c := d.client()
	units := []terragrunt.Unit{{Path: unit.Root()}, {Path: other}}

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: units, Dir: physicalTempDir(t)})

	if err != nil || len(got.Results) != 2 {
		t.Fatalf("Plan(the root's unit and %s) = %v, %v, want each one's result", other, got.Results, err)
	}
	for _, r := range got.Results {
		if r.Status != terragrunt.StatusSucceeded {
			t.Errorf("Plan() %q = %s, want succeeded", r.Unit, r.Status)
		}
		if _, err := os.Stat(got.Plans[r.Unit].File); err != nil {
			t.Errorf("Plan() saved %q's plan at %v: %v", r.Unit, got.Plans[r.Unit], err)
		}
	}
}

// The root's own unit and a unit at the root's folder name read alike in
// the report, so discovery refuses the two together.
func TestDiscoverRefusesTwoUnitsTheReportNamesAlike(t *testing.T) {
	d := newDemo(t, "fresh")
	writeFile(t, filepath.Join(d.root, "main.tf"), "")
	writeFile(t, filepath.Join(d.root, "terragrunt.hcl"), "")
	alike := filepath.Base(d.root)
	writeFile(t, filepath.Join(d.root, alike, "main.tf"), "")
	writeFile(t, filepath.Join(d.root, alike, "terragrunt.hcl"), "")

	_, err := d.client().Discover(t.Context(), terragrunt.DiscoverInput{Repo: d.repo(t), Target: unit.Root()})

	if got, ok := errors.AsType[*terragrunt.NamedAlikeError](err); !ok || got.Unit.String() != alike {
		t.Errorf("Discover(.) = %v, want a NamedAlikeError of %s", err, alike)
	}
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
// cancel interrupts Terragrunt, which ends its unit and writes its report,
// and the run reads as signalled though Terragrunt exits 0.
func TestPlanCancelledKeepsTerragruntsReportAndIsSignalled(t *testing.T) {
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
	if errors.Is(err, terragrunt.ErrNoReport) || errors.Is(err, terragrunt.ErrUnreported) || len(got.Results) != 1 || got.Results[0].Status == terragrunt.StatusNotRun {
		t.Errorf("Plan(held, then cancelled) results %+v, %v, want the unit's from Terragrunt's report", got.Results, err)
	}
}
