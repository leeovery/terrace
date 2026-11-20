//go:build integration

package terragrunt_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/git/gittest"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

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
	got, err := c.ToolVersions(t.Context(), terragrunt.RunInput{Root: d.root, Units: units, Dir: gittest.TempDir(t)})

	if err != nil || len(got) != len(units) {
		t.Fatalf("ToolVersions() = %v, %v, want each of %d units'", got, err, len(units))
	}
	for u, v := range got {
		if v.Tool != terragrunt.ToolOpenTofu || v.Version.String() != "1.12.1" {
			t.Errorf("ToolVersions() of %s = %s %s, want mise.toml's OpenTofu 1.12.1", u, v.Tool, v.Version)
		}
	}
	d.sample(t, "version/terragrunt.stdout", c.Runner.(*recording).output(t, "--version").Stdout)
	d.sample(t, "version/tools.log", c.Runner.(*recording).streamedOutput())
}

func TestVersionsRefuseAToolTerragruntCantFind(t *testing.T) {
	d := newDemo(t, "fresh")
	c := d.client("TG_TF_PATH=terrace-no-such-tofu")
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "acme-prod/production/platform")})

	_, err := c.ToolVersions(t.Context(), terragrunt.RunInput{Root: d.root, Units: units, Dir: gittest.TempDir(t)})

	if kind, _ := errkind.Of(err); kind != errkind.KindVersion || !errors.Is(err, terragrunt.ErrToolNotFound) {
		t.Fatalf("ToolVersions() with no tool = %v, want ErrToolNotFound, a refusal of kind version", err)
	}
	d.sample(t, "version/tool-not-found.log", c.Runner.(*recording).streamedOutput())
}

// writeScratch writes units at scratch/<name> in d, each config as hcl
// says, and each module a resource and an output.
func writeScratch(t *testing.T, d demo, hcl map[string]string) {
	t.Helper()
	thing := "resource \"terraform_data\" \"x\" {\n  input = \"x\"\n}\n\noutput \"o\" {\n  value = \"v\"\n}\n"
	for name, config := range hcl {
		writeFile(t, filepath.Join(d.root, "scratch", name, "main.tf"), thing)
		writeFile(t, filepath.Join(d.root, "scratch", name, "terragrunt.hcl"), config)
	}
}

// A unit Terragrunt excludes from its version command, by its own exclude
// block or a dependent's exclude_dependencies, runs no tool: it has no
// version, and isn't refused for having none.
func TestVersionsLeaveOutTheUnitsTerragruntExcludes(t *testing.T) {
	d := newDemo(t, "fresh")
	writeScratch(t, d, map[string]string{
		"a": "",
		"b": "dependency \"a\" {\n  config_path  = \"../a\"\n  mock_outputs = { o = \"m\" }\n}\n" +
			"exclude {\n  if                   = true\n  actions              = [\"all\"]\n  exclude_dependencies = true\n}\n",
		"c": "exclude {\n  if      = true\n  actions = [\"version\"]\n}\n",
		"d": "exclude {\n  if      = true\n  actions = [\"plan\"]\n}\n",
	})
	c := d.client()
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch")})

	got, err := c.ToolVersions(t.Context(), terragrunt.RunInput{Root: d.root, Units: units, Dir: gittest.TempDir(t)})

	if _, ok := got[mustPath(t, "scratch/d")]; err != nil || len(got) != 1 || !ok {
		t.Errorf("ToolVersions(scratch) = %v, %v, want scratch/d's alone", got, err)
	}
}

// A unit whose version command doesn't succeed is refused in Terragrunt's
// own words: of kind version where a unit's version constraint refuses
// its tool or Terragrunt, which Terragrunt says of no unit's row, and of
// kind config where its config fails, as a module source it can't fetch.
func TestVersionsRefuseAUnitWhoseVersionCommandFails(t *testing.T) {
	tests := []struct {
		name, hcl string
		kind      errkind.Kind
		class     error
	}{
		{"of its tool's constraint", "terraform_version_constraint = \">= 99.0\"\n", errkind.KindVersion, terragrunt.ErrVersionConstraint},
		{"of Terragrunt's constraint", "terragrunt_version_constraint = \">= 99.0\"\n", errkind.KindVersion, terragrunt.ErrVersionConstraint},
		{"of a module source it can't fetch", "terraform {\n  source = \"file:///no/such/module\"\n}\n", errkind.KindConfig, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newDemo(t, "fresh")
			writeScratch(t, d, map[string]string{"u": tt.hcl})
			c := d.client()
			units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch/u")})

			_, err := c.ToolVersions(t.Context(), terragrunt.RunInput{Root: d.root, Units: units, Dir: gittest.TempDir(t)})

			if e, ok := errors.AsType[*terragrunt.Error](err); !ok || e.Said == "" || tt.class != nil && !errors.Is(err, tt.class) {
				t.Errorf("ToolVersions(%s) = %v, want a *terragrunt.Error in Terragrunt's words, and %v", tt.name, err, tt.class)
			}
			wantKind(t, err, tt.kind)
		})
	}
}

// A hook that runs beside the version command prints what it likes: the
// unit's version is what the version command printed.
func TestVersionsReadTheVersionCommandsOwnOutput(t *testing.T) {
	d := newDemo(t, "fresh")
	writeScratch(t, d, map[string]string{
		"u": "terraform {\n  before_hook \"say\" {\n    commands = [\"version\"]\n    execute  = [\"echo\", \"OpenTofu v9.9.9\"]\n  }\n}\n",
	})
	c := d.client()
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch/u")})

	got, err := c.ToolVersions(t.Context(), terragrunt.RunInput{Root: d.root, Units: units, Dir: gittest.TempDir(t)})

	if v := got[mustPath(t, "scratch/u")]; err != nil || v.Tool != terragrunt.ToolOpenTofu || v.Version.String() == "9.9.9" {
		t.Errorf("ToolVersions(scratch/u) = %+v, %v, want the OpenTofu the world pins", v, err)
	}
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
	d.sample(t, "find/estate.json", r.outputBefore(t, "find", "--no-filters-file", "--non-interactive", "--no-color",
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
			in := terragrunt.RunInput{Root: d.root, Units: found, Dir: gittest.TempDir(t), LogFile: logFile(t)}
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
// init.defaultBranch, which Terragrunt reads.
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
				d.sample(t, tt.sample, c.Runner.(*recording).outputBefore(t, "find", "--no-filters-file", "--non-interactive", "--no-color",
					"--json", "--dependencies", "--dag", "--filter-affected").Stdout)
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
// out, and a plan of the root's units runs the estate's alone. So does one
// added through the root spelled in another case, which git keeps as it
// was typed; a repo git's index records with no submodule of it named; and
// a clone of the estate git doesn't track.
func TestDiscoverLeavesOutTheCheckoutsInsideTheEstate(t *testing.T) {
	tests := []struct {
		name string
		// add are the git commands that add the checkout, each its
		// arguments, the estate's root as <root>, and in capitals as
		// <ROOT>.
		add [][]string
	}{
		{"a work tree", [][]string{{"worktree", "add", "-q", "-b", "agent", "<root>/.claude/worktrees/agent"}}},
		{"a work tree added in another case", [][]string{{"worktree", "add", "-q", "-b", "agent", "<ROOT>/.claude/worktrees/agent"}}},
		{"a repo the index records", [][]string{{"clone", "-q", "<root>", "<root>/scratch/embedded"}, {"add", "scratch/embedded"}}},
		{"a clone git doesn't track", [][]string{{"clone", "-q", "<root>", "<root>/acme-prod/clone"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newDemo(t, "fresh")
			if _, err := os.Stat(strings.ToUpper(d.root)); err != nil {
				t.Skipf("the disk under the temporary folder takes %s in capitals as another folder", d.root)
			}
			c := d.client()
			before := d.discover(t, c, terragrunt.DiscoverInput{Target: unit.Root()})
			for _, args := range tt.add {
				for i, a := range args {
					args[i] = strings.NewReplacer("<root>", d.root, "<ROOT>", strings.ToUpper(d.root)).Replace(a)
				}
				d.git(t, args...)
			}

			got := d.discover(t, c, terragrunt.DiscoverInput{Target: unit.Root()})

			if !slices.Equal(unitPaths(got), unitPaths(before)) {
				t.Fatalf("Discover(.) with %s inside = %v, want the estate's own %v", tt.name, unitPaths(got), unitPaths(before))
			}
			plan, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: got, Dir: gittest.TempDir(t), LogFile: logFile(t)})
			if err != nil || len(plan.Results) != len(got) {
				t.Errorf("Plan(.) with %s inside = %d results, %v, want the estate's %d", tt.name, len(plan.Results), err, len(got))
			}
		})
	}
}

// Terragrunt decides which units --affected takes, the default branch it
// compares with among it: whatever rule names that branch, a discovery
// takes the units Terragrunt's own --filter-affected lists under the
// target. Each branch a rule could name differs here: origin's HEAD names
// trunk, init.defaultBranch names master, and main is there too, master
// and main each with a change of its own, so a rule of terrace's own that
// drifted from Terragrunt's would take other units.
func TestDiscoverTakesTheUnitsTerragruntsOwnAffectedFindLists(t *testing.T) {
	d := newDemo(t, "fresh")
	d.git(t, "branch", "-m", "main", "trunk")
	d.git(t, "remote", "add", "origin", d.root)
	d.git(t, "fetch", "-q", "origin")
	d.git(t, "remote", "set-head", "origin", "trunk")
	d.git(t, "config", "--global", "init.defaultBranch", "master")
	for branch, u := range map[string]string{"master": "web/eu-west-1/cdn", "main": "ops/eu-west-1/alarms"} {
		d.git(t, "switch", "-q", "-c", branch, "trunk")
		file := filepath.Join(d.root, "acme-prod", "production", filepath.FromSlash(u), "terragrunt.hcl")
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, file, string(b)+"\n# changed on "+branch+"\n")
		d.git(t, "commit", "-qam", "Change "+u+" on "+branch)
	}
	d.git(t, "switch", "-q", "trunk")
	d.changeOnABranch(t, filepath.Join("acme-prod", "production", "api", "eu-west-1", "service", "terragrunt.hcl"))

	got := d.discover(t, d.client(), terragrunt.DiscoverInput{Target: mustPath(t, "acme-prod"), Flags: terragrunt.Flags{Affected: true}})

	if want := terragruntsOwnAffected(t, d, "acme-prod"); !slices.Equal(unitPaths(got), want) || len(want) == 0 {
		t.Errorf("Discover(acme-prod, --affected) = %v, want %v, the units Terragrunt's own --filter-affected lists there", unitPaths(got), want)
	}
}

// terragruntsOwnAffected are the units Terragrunt's own find of the units
// --filter-affected takes lists at or below target, in d's estate.
func terragruntsOwnAffected(t *testing.T, d demo, target string) []unit.Path {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "terragrunt", "find", "--no-filters-file", "--non-interactive", "--json", "--filter-affected")
	cmd.Dir, cmd.Env = d.root, d.env
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("terragrunt find --filter-affected: %v", err)
	}
	var entries []struct {
		Type string `json:"type"`
		Path string `json:"path"`
	}
	if err := json.Unmarshal(out, &entries); err != nil {
		t.Fatal(err)
	}
	var units []unit.Path
	for _, e := range entries {
		if p := mustPath(t, e.Path); e.Type == "unit" && p.Under(mustPath(t, target)) {
			units = append(units, p)
		}
	}
	return units
}

// ignoring adds pattern to d's .gitignore, committed.
func (d demo) ignoring(t *testing.T, pattern string) {
	t.Helper()
	gitignore := filepath.Join(d.root, ".gitignore")
	ignored, err := os.ReadFile(gitignore)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, gitignore, string(ignored)+pattern)
	d.git(t, "commit", "-qam", "Ignore "+pattern)
}

// 2.6.9: a unit inside a folder git ignores is left out where git places
// it in another work tree, as a clone's there, however the disk spells
// the folder, or in a checkout git can't read, as a pruned work tree or a
// .git pointing nowhere, and kept otherwise: a stack's generated units,
// however the ignore names them, a unit of the repo's own, and a new one
// not yet added. An ignored folder no filter can name refuses nothing. A
// plan of the units found runs them all.
func TestDiscoverPlacesTheUnitsInFoldersGitIgnores(t *testing.T) {
	stack := []string{"acme-staging/staging/stack/first", "acme-staging/staging/stack/.terragrunt-stack/second"}
	tests := []struct {
		name string
		// ignore is what the estate's .gitignore gains.
		ignore string
		// add makes what it ignores, in d.
		add func(t *testing.T, d demo)
		// found are the units found besides the estate's own.
		found []string
	}{
		{"a clone in an ignored folder", "tmp/\n", func(t *testing.T, d demo) {
			t.Helper()
			d.git(t, "clone", "-q", d.root, filepath.Join(d.root, "tmp", "clone"))
		}, nil},
		{"a stack's generated folder ignored whole", ".terragrunt-stack/\n", func(t *testing.T, d demo) {
			t.Helper()
			addStack(t, d, "acme-staging/staging/stack")
		}, stack},
		{"a stack's generated units ignored one by one", "**/.terragrunt-stack/*\n", func(t *testing.T, d demo) {
			t.Helper()
			addStack(t, d, "acme-staging/staging/stack")
		}, stack},
		{"a stack's unit generated without its folder, ignored", "acme-staging/staging/stack/first/\n", func(t *testing.T, d demo) {
			t.Helper()
			addStack(t, d, "acme-staging/staging/stack")
		}, stack},
		{"an ignored folder holding a unit's config", "scratch/\n", func(t *testing.T, d demo) {
			t.Helper()
			writeScratch(t, d, map[string]string{"local": ""})
		}, []string{"scratch/local"}},
		{"a new unit not yet added, its cache ignored", ".terragrunt-cache/\n", func(t *testing.T, d demo) {
			t.Helper()
			writeScratch(t, d, map[string]string{"new": ""})
			writeFile(t, filepath.Join(d.root, "scratch", "new", ".terragrunt-cache", "x", "terragrunt.hcl"), "")
		}, []string{"scratch/new"}},
		{"an ignored folder no filter can name", ".terragrunt-cache/\n", func(t *testing.T, d demo) {
			t.Helper()
			writeFile(t, filepath.Join(d.root, "notes (old)", ".terragrunt-cache", "f"), "")
		}, nil},
		{"a clone in an ignored folder the disk holds in NFD", "caf*/\n", func(t *testing.T, d demo) {
			t.Helper()
			d.git(t, "clone", "-q", d.root, filepath.Join(d.root, "café", "clone"))
		}, nil},
		{"a work tree git pruned, moved into an ignored folder", "archive/\n", func(t *testing.T, d demo) {
			t.Helper()
			wt := filepath.Join(d.world, "wt")
			d.git(t, "worktree", "add", "-q", wt)
			mkdir(t, filepath.Join(d.root, "archive"))
			if err := os.Rename(wt, filepath.Join(d.root, "archive", "wt")); err != nil {
				t.Fatal(err)
			}
			d.git(t, "worktree", "prune")
		}, nil},
		{"a .git in an ignored folder pointing nowhere", "scratch/\n", func(t *testing.T, d demo) {
			t.Helper()
			writeScratch(t, d, map[string]string{"old/u": ""})
			writeFile(t, filepath.Join(d.root, "scratch", "old", ".git"), "gitdir: "+filepath.Join(d.root, ".git", "worktrees", "gone")+"\n")
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newDemo(t, "fresh")
			c := d.client()
			before := d.discover(t, c, terragrunt.DiscoverInput{Target: unit.Root()})
			d.ignoring(t, tt.ignore)
			tt.add(t, d)

			for _, flags := range []terragrunt.Flags{{}, {WithDeps: true}} {
				got := d.discover(t, c, terragrunt.DiscoverInput{Target: unit.Root(), Flags: flags})

				want := append(unitPaths(before), mustPaths(t, tt.found...)...)
				if units := sortedPaths(unitPaths(got)); !slices.Equal(units, sortedPaths(want)) {
					t.Fatalf("Discover(., %+v) with %s = %v, want %v", flags, tt.name, units, sortedPaths(want))
				}
			}
			got := d.discover(t, c, terragrunt.DiscoverInput{Target: unit.Root()})
			plan, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: got, Dir: gittest.TempDir(t), LogFile: logFile(t)})
			if err != nil || len(plan.Results) != len(got) {
				t.Errorf("Plan(.) with %s = %d results, %v, want the %d found", tt.name, len(plan.Results), err, len(got))
			}
		})
	}
}

// sortedPaths are ps sorted.
func sortedPaths(ps []unit.Path) []unit.Path {
	ps = slices.Clone(ps)
	slices.SortFunc(ps, func(a, b unit.Path) int { return strings.Compare(a.String(), b.String()) })
	return ps
}

// A target inside a folder git ignores holds the repo's units, which a
// discovery of it finds, the target a unit or the folder above.
func TestDiscoverFindsATargetInsideAFolderGitIgnores(t *testing.T) {
	d := newDemo(t, "fresh")
	d.ignoring(t, "scratch/\n")
	writeScratch(t, d, map[string]string{"u": ""})
	for _, target := range []string{"scratch", "scratch/u"} {
		t.Run(target, func(t *testing.T) {
			got := d.discover(t, d.client(), terragrunt.DiscoverInput{Target: mustPath(t, target)})

			if want := mustPaths(t, "scratch/u"); !slices.Equal(unitPaths(got), want) {
				t.Errorf("Discover(%s) = %v, want %v", target, unitPaths(got), want)
			}
		})
	}
}

// 4.1.12: a unit removed on the branch whose ignored cache git rm left on
// disk is named removed, whether the target holds other changed units or
// only it.
func TestDiscoverNamesAUnitRemovedWithItsCacheLeftBehind(t *testing.T) {
	tests := []struct {
		target string
		units  []string
	}{
		{"acme-prod/production", []string{"acme-prod/production/api/eu-west-1/service"}},
		{"acme-prod/production/ops", nil},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			d := newDemo(t, "fresh")
			alarms := filepath.Join("acme-prod", "production", "ops", "eu-west-1", "alarms")
			writeFile(t, filepath.Join(d.root, alarms, ".terragrunt-cache", "x", "f"), "")
			d.changeOnABranch(t, filepath.Join("acme-prod", "production", "api", "eu-west-1", "service", "terragrunt.hcl"))
			d.git(t, "rm", "-rq", alarms)
			d.git(t, "commit", "-qm", "Remove alarms")
			in := terragrunt.DiscoverInput{Repo: d.repo(t), Target: mustPath(t, tt.target), Flags: terragrunt.Flags{Affected: true}}

			got, err := d.client().Discover(t.Context(), in)

			removed := mustPaths(t, "acme-prod/production/ops/eu-west-1/alarms")
			if !slices.Equal(got.Removed, removed) || !slices.Equal(unitPaths(got.Units), mustPaths(t, tt.units...)) {
				t.Errorf("Discover(%s, --affected) = %v removed %v, %v, want %v removed %v", tt.target, unitPaths(got.Units), got.Removed, err, tt.units, removed)
			}
		})
	}
}

// find evaluates a unit's config, its dependencies' config_path among it:
// found again under the run's profile, a unit's dependencies are those its
// config names under that profile.
func TestRediscoverFindsTheDependenciesTheRunsProfileNames(t *testing.T) {
	d := newDemo(t, "fresh")
	writeScratch(t, d, map[string]string{
		"a": "",
		"b": "",
		"c": "dependency \"x\" {\n  config_path  = get_env(\"AWS_PROFILE\", \"\") == \"acme-staging\" ? \"../a\" : \"../b\"\n  mock_outputs = { o = \"m\" }\n}\n",
	})
	c := d.client("AWS_PROFILE=acme-shared")
	in := terragrunt.DiscoverInput{Repo: d.repo(t), Target: mustPath(t, "scratch")}
	first, err := c.Discover(t.Context(), in)
	if err != nil {
		t.Fatalf("Discover(scratch) error = %v", err)
	}

	got, err := c.Rediscover(t.Context(), terragrunt.RediscoverInput{DiscoverInput: in, Profile: "acme-staging", Found: unitPaths(first.Units)})

	unitC := mustPath(t, "scratch/c")
	if want := mustPaths(t, "scratch/b"); !slices.Equal(dependenciesOf(first.Units, unitC), want) {
		t.Fatalf("Discover(scratch) gave scratch/c %v, want %v", dependenciesOf(first.Units, unitC), want)
	}
	if want := mustPaths(t, "scratch/a"); err != nil || !slices.Equal(dependenciesOf(got, unitC), want) {
		t.Errorf("Rediscover(scratch) under acme-staging = %v, gave scratch/c %v, want %v", err, dependenciesOf(got, unitC), want)
	}
}

// dependenciesOf are u's dependencies among units.
func dependenciesOf(units []terragrunt.Unit, u unit.Path) []unit.Path {
	for _, found := range units {
		if found.Path == u {
			return found.Dependencies
		}
	}
	return nil
}

// A unit removed on the branch has no config in the work tree: --affected
// names it removed, apart from the units the run takes, which name their
// dependencies in the repo.
func TestDiscoverNamesAUnitRemovedOnTheBranchApart(t *testing.T) {
	d := newDemo(t, "fresh")
	d.changeOnABranch(t, filepath.Join("acme-prod", "production", "api", "eu-west-1", "service", "terragrunt.hcl"))
	d.git(t, "rm", "-rq", filepath.Join("acme-prod", "production", "ops", "eu-west-1", "alarms"))
	d.git(t, "commit", "-qm", "Remove alarms")
	in := terragrunt.DiscoverInput{Repo: d.repo(t), Target: mustPath(t, "acme-prod/production"), Flags: terragrunt.Flags{Affected: true}}

	got, err := d.client().Discover(t.Context(), in)

	service, database := mustPath(t, "acme-prod/production/api/eu-west-1/service"), mustPath(t, "acme-prod/production/api/eu-west-1/database")
	want := []terragrunt.Unit{{Path: service, Dependencies: []unit.Path{database}}}
	if err != nil || fmt.Sprint(got.Units) != fmt.Sprint(want) || !slices.Equal(got.Removed, mustPaths(t, "acme-prod/production/ops/eu-west-1/alarms")) {
		t.Errorf("Discover(acme-prod/production, --affected) = %+v, %v, want %v to run and alarms removed", got, err, want)
	}
}

// A target inside a stack's generated folder is generated from the stack
// that makes it, so a unit its last generation left out is there again.
func TestDiscoverGeneratesAGeneratedTargetFromItsStack(t *testing.T) {
	d := newDemo(t, "applied")
	addStack(t, d, "acme-staging/staging/stack")
	c := d.client()
	d.discover(t, c, terragrunt.DiscoverInput{Target: unit.Root()})
	second := mustPath(t, "acme-staging/staging/stack/.terragrunt-stack/second")
	if err := os.Remove(filepath.Join(d.root, filepath.FromSlash(second.String()), "terragrunt.hcl")); err != nil {
		t.Fatal(err)
	}

	got := d.discover(t, c, terragrunt.DiscoverInput{Target: second})

	if !slices.Equal(unitPaths(got), []unit.Path{second}) {
		t.Errorf("Discover(%s) = %v, want it, generated again", second, unitPaths(got))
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
	runDir := gittest.TempDir(t)
	log := logFile(t)
	events := &eventLog{}

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{
		Root: d.root, Units: found, Dir: runDir, Events: events.add, LogFile: log})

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
	d.sample(t, "plan/production.log", logged(t, log), runDir, sampleRun)
	d.sample(t, "render/etl.json", c.Runner.(*recording).output(t, "render", "--json", "--non-interactive", "--no-color",
		"--experiment", "optional-dependency-outputs", "--no-dependency-outputs").Stdout)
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
	runDir := gittest.TempDir(t)

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: found, Dir: runDir, LogFile: logFile(t)})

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
	planDir := gittest.TempDir(t)
	plan, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: found, Dir: planDir, LogFile: logFile(t)})
	if err != nil {
		t.Fatal(err)
	}
	etl := mustPath(t, "acme-prod/production/data/eu-west-1/etl")
	round1 := slices.DeleteFunc(slices.Clone(found), func(u terragrunt.Unit) bool { return u.Path == etl })
	runDir := gittest.TempDir(t)
	log := logFile(t)

	got, err := c.Apply(t.Context(), terragrunt.ApplyInput{
		Root: d.root, Units: round1, Dir: runDir, LogFile: log,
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
	d.sample(t, "apply/production-fail.log", logged(t, log), runDir, sampleRun, planDir, samplePlanRun)
	report, err := os.ReadFile(filepath.Join(runDir, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	d.sample(t, "apply/production-fail.report.json", report, runDir, sampleRun, planDir, samplePlanRun)
}

// Interrupted as a unit applies, Terragrunt waits for OpenTofu, which
// finishes, then reports the unit failed for its own context alone: it
// reads unknown, as it may have applied, and the units that needed it
// cancelled. The run's error is its context's, of no kind.
func TestApplyInterruptedReadsTheUnitItStoppedWaitingForAsUnknown(t *testing.T) {
	d := newDemo(t, "fresh")
	writeScratch(t, d, map[string]string{"quick": "", "after": dependencyOn("quick"), "last": dependencyOn("after")})
	writeFile(t, filepath.Join(d.root, "scratch", "quick", "main.tf"),
		"resource \"terraform_data\" \"x\" {\n  input = \"x\"\n  provisioner \"local-exec\" {\n    command = \"sleep 4\"\n  }\n}\n\noutput \"o\" {\n  value = \"v\"\n}\n")
	c := d.client()
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch")})
	quick := mustPath(t, "scratch/quick")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	interrupt := func(e terragrunt.Event) {
		if e.Unit == quick && e.Command == "apply" && strings.Contains(e.Text, "Creating...") {
			cancel()
		}
	}
	runDir := gittest.TempDir(t)
	log := logFile(t)

	got, err := c.Apply(ctx, terragrunt.ApplyInput{
		Root: d.root, Units: units, Dir: runDir, Events: interrupt, LogFile: log, Verb: config.VerbApply})

	if !got.Signalled || !errors.Is(err, context.Canceled) {
		t.Fatalf("Apply(interrupted) = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
	}
	wantKind(t, err, "")
	want := map[unit.Path]terragrunt.Status{
		quick:                        terragrunt.StatusUnknown,
		mustPath(t, "scratch/after"): terragrunt.StatusCancelled,
		mustPath(t, "scratch/last"):  terragrunt.StatusCancelled,
	}
	for _, r := range got.Results {
		if r.Status != want[r.Unit] {
			t.Errorf("Apply(interrupted) read %s %s, cause %q, want %s", r.Unit, r.Status, r.Cause, want[r.Unit])
		}
	}
	d.sample(t, "apply/cancelled.log", logged(t, log), runDir, sampleRun)
	report, err := os.ReadFile(filepath.Join(runDir, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	d.sample(t, "apply/cancelled.report.json", report, runDir, sampleRun)
}

// dependencyOn is a dependency block on the scratch unit name, which reads
// mock outputs until it's applied.
func dependencyOn(name string) string {
	return "dependency \"" + name + "\" {\n  config_path  = \"../" + name + "\"\n  mock_outputs = { o = \"m\" }\n}\n"
}

// applyDownChain writes d's scratch units base, vpc and app, each
// depending on the one before, app's destroy running command, and applies
// them: their units.
func applyDownChain(t *testing.T, d demo, c terragrunt.Client, command string) []terragrunt.Unit {
	t.Helper()
	return applyScratch(t, d, c, map[string]string{"base": "", "vpc": dependencyOn("base"), "app": dependencyOn("vpc")},
		map[string]string{"app": destroyRunning(command)})
}

// applyScratch writes d's scratch units, each config as hcl says, and each
// module in modules over the one writeScratch writes, and applies them:
// their units.
func applyScratch(t *testing.T, d demo, c terragrunt.Client, hcl, modules map[string]string) []terragrunt.Unit {
	t.Helper()
	writeScratch(t, d, hcl)
	for name, module := range modules {
		writeFile(t, filepath.Join(d.root, "scratch", name, "main.tf"), module)
	}
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch")})
	if _, err := c.Apply(t.Context(), terragrunt.ApplyInput{Root: d.root, Units: units, Dir: gittest.TempDir(t), Verb: config.VerbApply, LogFile: logFile(t)}); err != nil {
		t.Fatal(err)
	}
	return units
}

// destroyRunning is a module whose resource runs command as it's
// destroyed.
func destroyRunning(command string) string {
	return "resource \"terraform_data\" \"x\" {\n  input = \"x\"\n  provisioner \"local-exec\" {\n    when    = destroy\n    command = \"" + command +
		"\"\n  }\n}\n\noutput \"o\" {\n  value = \"v\"\n}\n"
}

// heldInit is a unit's terraform_binary, written in d's world: OpenTofu,
// but for its init, which says it's held and waits until release is made
// before OpenTofu runs it. Terragrunt runs it only where TG_TF_PATH is
// unset, which outranks a unit's terraform_binary.
func heldInit(t *testing.T, d demo, release string) string {
	t.Helper()
	path := filepath.Join(d.world, "held-tofu")
	writeFile(t, path, "#!/bin/sh\nif [ \"$1\" = init ]; then\n  echo \"OpenTofu's init held\"\n  while [ ! -e \""+release+"\" ]; do sleep 0.01; done\nfi\nexec tofu \"$@\"\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return "terraform_binary = \"" + path + "\"\n"
}

// hookOn is a unit's terraform block running command before Terragrunt
// runs OpenTofu's verb.
func hookOn(verb, command string) string {
	return "terraform {\n  before_hook \"pre\" {\n    commands = [\"" + verb + "\"]\n    execute  = [\"sh\", \"-c\", \"" + command + "\"]\n  }\n}\n"
}

// sampleReport writes runDir's report as the sample name.
func (d demo) sampleReport(t *testing.T, name, runDir string, swaps ...string) {
	t.Helper()
	report, err := os.ReadFile(filepath.Join(runDir, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	d.sample(t, name, report, swaps...)
}

// applySampled runs in in d, in a folder of the test's own, and writes its
// log and report as the samples name.log and name.report.json: its
// results, by unit, and its outcome.
func (d demo) applySampled(ctx context.Context, t *testing.T, c terragrunt.Client, in terragrunt.ApplyInput, name string) (map[unit.Path]terragrunt.Result, terragrunt.Outcome, error) {
	t.Helper()
	runDir := gittest.TempDir(t)
	log := logFile(t)
	in.Root, in.Dir, in.LogFile = d.root, runDir, log

	got, err := c.Apply(ctx, in)

	d.sample(t, name+".log", logged(t, log), runDir, sampleRun)
	d.sampleReport(t, name+".report.json", runDir, runDir, sampleRun)
	return resultsByUnit(got.Results), got, err
}

// A destroy that fails mid-chain, a unit it ran once its dependent was
// destroyed, reads that unit failed, though Terragrunt reports it an early
// exit: the dependent destroyed, and the dependency an early exit needing
// it.
func TestDestroyReadsAFailureMidChain(t *testing.T) {
	d := newDemo(t, "fresh")
	c := d.client()
	units := applyScratch(t, d, c, map[string]string{"base": "", "vpc": dependencyOn("base"), "app": dependencyOn("vpc")},
		map[string]string{"vpc": destroyRunning("exit 1")})

	results, _, err := d.applySampled(t.Context(), t, c, terragrunt.ApplyInput{Units: units, Verb: config.VerbDestroy}, "destroy/mid-chain-failed")

	if err != nil || c.Runner.(*recording).exited(t) != 1 {
		t.Errorf("Apply(destroy) = %v, exiting %d, want no error, exiting 1", err, c.Runner.(*recording).exited(t))
	}
	wantRead(t, results, map[string]reading{"app": {"succeeded", ""}, "vpc": {"failed", ""}, "base": {"early exit", "vpc"}})
	if r := results[mustPath(t, "scratch/vpc")]; !slices.Contains(r.Diagnostic, "Error: local-exec provisioner error") {
		t.Errorf("Apply(destroy) read vpc's diagnostic %q, want OpenTofu's error", r.Diagnostic)
	}
}

// A destroy's units can fail before OpenTofu runs, in a hook or OpenTofu's
// init, beside one that fails in OpenTofu: each reads failed, in its own
// words, though Terragrunt reports each an early exit, and their shared
// dependency, which waited on all three, an early exit needing no one of
// them.
func TestDestroyReadsEachUnitThatFailedBeforeOpenTofuRan(t *testing.T) {
	d := newDemo(t, "fresh")
	c := d.client()
	units := applyScratch(t, d, c, map[string]string{
		"base": "", "vpc": dependencyOn("base"), "tofu": dependencyOn("vpc"), "hook": dependencyOn("vpc") + hookOn("destroy", "exit 1"), "init": dependencyOn("vpc"),
	}, map[string]string{"tofu": destroyRunning("exit 1")})
	writeFile(t, filepath.Join(d.root, "scratch", "init", "broken.tf"), "module \"m\" {\n  source = \"./no-such-module\"\n}\n")

	results, _, err := d.applySampled(t.Context(), t, c, terragrunt.ApplyInput{Units: units, Verb: config.VerbDestroy}, "destroy/before-opentofu")

	if err != nil || c.Runner.(*recording).exited(t) != 1 {
		t.Errorf("Apply(destroy) = %v, exiting %d, want no error, exiting 1", err, c.Runner.(*recording).exited(t))
	}
	wantRead(t, results, map[string]reading{
		"tofu": {"failed", ""}, "hook": {"failed", ""}, "init": {"failed", ""}, "vpc": {"early exit", ""}, "base": {"early exit", "vpc"},
	})
	for name, said := range map[string]string{"tofu": "Error: local-exec provisioner error", "hook": "Errors encountered running before_hooks.", "init": "Error: "} {
		if r := results[mustPath(t, "scratch/"+name)]; !slices.ContainsFunc(r.Diagnostic, func(l string) bool { return strings.HasPrefix(l, said) }) {
			t.Errorf("Apply(destroy) read %s's diagnostic %q, want a line of %q", name, r.Diagnostic, said)
		}
	}
}

// Terragrunt exits with the status of the child that failed: a destroy
// whose one failure is a hook's exit 3 exits 3, and the unit's failure,
// though Terragrunt reports it an early exit, accounts for it.
func TestDestroyWhoseHookFailsExitsWithItsStatus(t *testing.T) {
	d := newDemo(t, "fresh")
	c := d.client()
	units := applyScratch(t, d, c, map[string]string{
		"base": "", "vpc": dependencyOn("base"), "app": dependencyOn("vpc") + hookOn("destroy", "exit 3"),
	}, nil)

	results, _, err := d.applySampled(t.Context(), t, c, terragrunt.ApplyInput{Units: units, Verb: config.VerbDestroy}, "destroy/hook-failed")

	if err != nil || c.Runner.(*recording).exited(t) != 3 {
		t.Errorf("Apply(destroy) = %v, exiting %d, want no error, exiting 3", err, c.Runner.(*recording).exited(t))
	}
	wantRead(t, results, map[string]reading{"app": {"failed", ""}, "vpc": {"early exit", "app"}, "base": {"early exit", "vpc"}})
}

// Interrupted in a hook, before OpenTofu runs, a destroy's unit destroyed
// nothing: it reads cancelled, though Terragrunt reports it an early exit,
// and so do its dependencies, which waited on it.
func TestDestroyInterruptedInAHookCancelsTheUnit(t *testing.T) {
	d := newDemo(t, "fresh")
	c := d.client()
	units := applyScratch(t, d, c, map[string]string{
		"base": "", "vpc": dependencyOn("base"), "app": dependencyOn("vpc") + hookOn("destroy", "sleep 4"),
	}, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	app := mustPath(t, "scratch/app")
	interrupt := func(e terragrunt.Event) {
		if e.Unit == app && strings.Contains(e.Text, "Executing hook") {
			cancel()
		}
	}

	results, got, err := d.applySampled(ctx, t, c, terragrunt.ApplyInput{Units: units, Events: interrupt, Verb: config.VerbDestroy}, "destroy/hook-interrupted")

	if !got.Signalled || !errors.Is(err, context.Canceled) {
		t.Errorf("Apply(destroy, interrupted) = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
	}
	wantRead(t, results, map[string]reading{"app": {"cancelled", ""}, "vpc": {"cancelled", ""}, "base": {"cancelled", ""}})
}

// Interrupted as a unit mid-chain destroys, once its dependent was
// destroyed, Terragrunt reports it an early exit: it may have destroyed
// what it holds, so reads unknown, and its dependency, which waited on it,
// cancelled.
func TestDestroyInterruptedMidChainReadsTheUnitItRanUnknown(t *testing.T) {
	d := newDemo(t, "fresh")
	c := d.client()
	units := applyScratch(t, d, c, map[string]string{"base": "", "vpc": dependencyOn("base"), "app": dependencyOn("vpc")},
		map[string]string{"vpc": destroyRunning("sleep 4")})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	vpc := mustPath(t, "scratch/vpc")
	interrupt := func(e terragrunt.Event) {
		if e.Unit == vpc && e.Command == "destroy" && strings.Contains(e.Text, "Destroying...") {
			cancel()
		}
	}

	results, got, err := d.applySampled(ctx, t, c, terragrunt.ApplyInput{Units: units, Events: interrupt, Verb: config.VerbDestroy}, "destroy/mid-chain-interrupted")

	if !got.Signalled || !errors.Is(err, context.Canceled) {
		t.Errorf("Apply(destroy, interrupted) = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
	}
	wantRead(t, results, map[string]reading{"app": {"succeeded", ""}, "vpc": {"unknown", ""}, "base": {"cancelled", ""}})
}

// Interrupted with a unit queued behind the run's parallelism, Terragrunt
// reports it failed for its own context, its init stopped before OpenTofu
// ran the apply: it applied nothing, so reads cancelled, beside the unit
// it stopped waiting for, which reads unknown.
func TestApplyInterruptedCancelsAUnitQueuedBehindAnother(t *testing.T) {
	d := newDemo(t, "fresh")
	slow := "resource \"terraform_data\" \"x\" {\n  input = \"x\"\n  provisioner \"local-exec\" {\n    command = \"sleep 3\"\n  }\n}\n\noutput \"o\" {\n  value = \"v\"\n}\n"
	writeScratch(t, d, map[string]string{"a": "", "b": "", "x": dependencyOn("a") + dependencyOn("b")})
	writeFile(t, filepath.Join(d.root, "scratch", "a", "main.tf"), slow)
	writeFile(t, filepath.Join(d.root, "scratch", "b", "main.tf"), slow)
	c := d.client()
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch")})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a := mustPath(t, "scratch/a")
	interrupt := func(e terragrunt.Event) {
		if e.Unit == a && e.Command == "apply" && strings.Contains(e.Text, "Creating...") {
			cancel()
		}
	}
	in := terragrunt.ApplyInput{Units: units, Events: interrupt, Parallelism: 1, Verb: config.VerbApply}

	results, got, err := d.applySampled(ctx, t, c, in, "apply/queued-interrupted")

	if !got.Signalled || !errors.Is(err, context.Canceled) {
		t.Errorf("Apply(interrupted) = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
	}
	wantRead(t, results, map[string]reading{"a": {"unknown", ""}, "b": {"cancelled", ""}, "x": {"cancelled", ""}})
}

// Interrupted with a destroy's unit queued behind the run's parallelism,
// Terragrunt reports it an early exit, logging nothing of it: OpenTofu
// never ran its destroy, so it reads cancelled, beside the unit it stopped
// waiting for, which reads unknown, and their dependency, which waited on
// both, cancelled.
func TestDestroyInterruptedCancelsAUnitQueuedBehindAnother(t *testing.T) {
	d := newDemo(t, "fresh")
	c := d.client()
	units := applyScratch(t, d, c, map[string]string{"base": "", "p": dependencyOn("base"), "q": dependencyOn("base")},
		map[string]string{"p": destroyRunning("sleep 3"), "q": destroyRunning("sleep 3")})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	p := mustPath(t, "scratch/p")
	interrupt := func(e terragrunt.Event) {
		if e.Unit == p && e.Command == "destroy" && strings.Contains(e.Text, "Destroying...") {
			cancel()
		}
	}
	in := terragrunt.ApplyInput{Units: units, Events: interrupt, Parallelism: 1, Verb: config.VerbDestroy}

	results, got, err := d.applySampled(ctx, t, c, in, "destroy/queued-interrupted")

	if !got.Signalled || !errors.Is(err, context.Canceled) {
		t.Errorf("Apply(destroy, interrupted) = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
	}
	wantRead(t, results, map[string]reading{"p": {"unknown", ""}, "q": {"cancelled", ""}, "base": {"cancelled", ""}})
}

// Interrupted as a destroy's unit runs OpenTofu's init, Terragrunt lets the
// init finish but starts no destroy, and reports the unit an early exit,
// saying nothing of the cancel: OpenTofu never ran its destroy, so it reads
// cancelled, and so do its dependencies, which waited on it. The unit's
// init is held until Terragrunt has the interrupt, so it lands in the init
// however long terrace takes to see the init begin.
func TestDestroyInterruptedInInitCancelsTheUnit(t *testing.T) {
	d := newDemo(t, "fresh")
	d.env = slices.DeleteFunc(d.env, func(v string) bool { return strings.HasPrefix(v, "TG_TF_PATH=") })
	c := d.client()
	units := applyScratch(t, d, c, map[string]string{"base": "", "vpc": dependencyOn("base"), "app": dependencyOn("vpc")}, nil)
	release := filepath.Join(d.world, "release")
	writeFile(t, filepath.Join(d.root, "scratch", "app", "terragrunt.hcl"), dependencyOn("vpc")+heldInit(t, d, release))
	if err := os.RemoveAll(filepath.Join(d.root, "scratch", "app", ".terragrunt-cache")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	app := mustPath(t, "scratch/app")
	interrupt := func(e terragrunt.Event) {
		switch {
		case e.Unit == app && e.Command == "init":
			cancel()
		case strings.Contains(e.Text, "Interrupt signal received"):
			if err := os.WriteFile(release, nil, 0o600); err != nil {
				t.Error(err)
			}
		}
	}

	results, got, err := d.applySampled(ctx, t, c, terragrunt.ApplyInput{Units: units, Events: interrupt, Verb: config.VerbDestroy}, "destroy/init-interrupted")

	if !got.Signalled || !errors.Is(err, context.Canceled) {
		t.Errorf("Apply(destroy, interrupted) = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
	}
	wantRead(t, results, map[string]reading{"app": {"cancelled", ""}, "vpc": {"cancelled", ""}, "base": {"cancelled", ""}})
}

// A destroy's unit that fails reading a dependency's outputs, before
// OpenTofu runs, has no words of its own: Terragrunt says why only in its
// failure of the whole run. The unit reads failed, its diagnostic the
// entries of that failure naming its folder, and the outcome keeps
// Terragrunt's words of the run.
func TestDestroyReadsAFailureOnlyTheRunsWordsSay(t *testing.T) {
	d := newDemo(t, "fresh")
	c := d.client()
	units := applyScratch(t, d, c, map[string]string{"base": "", "vpc": dependencyOn("base"), "app": "dependency \"vpc\" {\n  config_path = \"../vpc\"\n}\n"}, nil)
	if err := os.RemoveAll(filepath.Join(d.root, "scratch", "vpc", ".terragrunt-cache")); err != nil {
		t.Fatal(err)
	}

	results, got, err := d.applySampled(t.Context(), t, c, terragrunt.ApplyInput{Units: units, Verb: config.VerbDestroy}, "destroy/config-failed")

	if err != nil || !strings.HasPrefix(got.Said, "Run failed: ") {
		t.Errorf("Apply(destroy) = %v, saying %q, want no error, and Terragrunt's failure of the run", err, got.Said)
	}
	wantRead(t, results, map[string]reading{"app": {"failed", ""}, "vpc": {"early exit", "app"}, "base": {"early exit", "vpc"}})
	if r := results[mustPath(t, "scratch/app")]; !slices.ContainsFunc(r.Diagnostic, func(l string) bool { return strings.Contains(l, "detected no outputs") }) {
		t.Errorf("Apply(destroy) read app's diagnostic %q, want Terragrunt's words of its dependency's outputs", r.Diagnostic)
	}
}

// An apply's unit that fails by itself before OpenTofu runs, reading a
// dependency's outputs, says why in its report's cause alone; the run then
// interrupted as another unit applies, the unit still reads failed, and
// the one applying unknown.
func TestApplyInterruptedReadsAFailureOnlyItsCauseSays(t *testing.T) {
	d := newDemo(t, "fresh")
	writeScratch(t, d, map[string]string{"vpc": "", "app": "dependency \"vpc\" {\n  config_path = \"../vpc\"\n}\n", "slow": ""})
	writeFile(t, filepath.Join(d.root, "scratch", "vpc", "main.tf"), "resource \"terraform_data\" \"x\" {\n  input = \"x\"\n}\n")
	writeFile(t, filepath.Join(d.root, "scratch", "slow", "main.tf"),
		"resource \"terraform_data\" \"x\" {\n  input = \"x\"\n  provisioner \"local-exec\" {\n    command = \"sleep 10\"\n  }\n}\n")
	c := d.client()
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch")})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	slow := mustPath(t, "scratch/slow")
	var once sync.Once
	interrupt := func(e terragrunt.Event) {
		if e.Unit == slow && e.Command == "apply" && strings.Contains(e.Text, "Creating...") {
			once.Do(func() { time.AfterFunc(6*time.Second, cancel) })
		}
	}

	results, got, err := d.applySampled(ctx, t, c, terragrunt.ApplyInput{Units: units, Events: interrupt, Verb: config.VerbApply}, "apply/config-failed-interrupted")

	if !got.Signalled || !errors.Is(err, context.Canceled) {
		t.Errorf("Apply(interrupted) = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
	}
	if r := results[mustPath(t, "scratch/app")]; r.Status != terragrunt.StatusFailed || !strings.Contains(r.Cause, "detected no outputs") {
		t.Errorf("Apply(interrupted) read app %s, its cause %q, want failed, its cause saying its dependency has no outputs", r.Status, r.Cause)
	}
	if r, s := results[mustPath(t, "scratch/vpc")], results[slow]; r.Status != terragrunt.StatusSucceeded || s.Status != terragrunt.StatusUnknown {
		t.Errorf("Apply(interrupted) read vpc %s and slow %s, want succeeded and unknown", r.Status, s.Status)
	}
}

// A hook that runs a Go tool which panics prints Go's words and trace
// through raw, and Terragrunt writes its report: the unit failed, an
// ordinary failure of the estate's, not a crash of Terragrunt's.
func TestApplyWhoseHookPanicsReadsTheUnitFailed(t *testing.T) {
	d := newDemo(t, "fresh")
	c := d.client()
	trace := `printf 'panic: runtime error: index out of range [1] with length 1\n\ngoroutine 1 [running]:\nmain.main()\n\t/x/main.go:5 +0x1d\nexit status 2\n' >&2; exit 2`
	writeScratch(t, d, map[string]string{"app": hookOn("apply", trace), "x": ""})
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch")})

	results, _, err := d.applySampled(t.Context(), t, c, terragrunt.ApplyInput{Units: units, Verb: config.VerbApply}, "apply/hook-go-trace")

	if err != nil || c.Runner.(*recording).exited(t) != 2 {
		t.Errorf("Apply() = %v, exiting %d, want no error, exiting the hook's 2", err, c.Runner.(*recording).exited(t))
	}
	wantRead(t, results, map[string]reading{"app": {"failed", ""}, "x": {"succeeded", ""}})
}

// A hook that fails by itself as the run is interrupted, its after hook
// run on the error stopped by the interrupt, failed: Terragrunt logs the
// failure first, and the cancel of the after hook follows from it. The
// hook says it's running before the interrupt, and fails only once
// Terragrunt has the interrupt, so the interrupt always lands while it
// runs.
func TestApplyInterruptedAsAHookFailsReadsTheUnitFailed(t *testing.T) {
	d := newDemo(t, "fresh")
	release := filepath.Join(d.world, "release")
	pre := "echo 'the pre hook is running'; while [ ! -e '" + release + "' ]; do sleep 0.01; done; echo 'policy check failed' >&2; exit 1"
	hooks := "terraform {\n  before_hook \"pre\" {\n    commands = [\"apply\"]\n    execute  = [\"sh\", \"-c\", \"" + pre + "\"]\n  }\n" +
		"  after_hook \"post\" {\n    commands     = [\"apply\"]\n    execute      = [\"sh\", \"-c\", \"true\"]\n    run_on_error = true\n  }\n}\n"
	writeScratch(t, d, map[string]string{"app": hooks, "after": dependencyOn("app")})
	c := d.client()
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch")})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	interrupt := func(e terragrunt.Event) {
		switch {
		case strings.Contains(e.Text, "the pre hook is running"):
			cancel()
		case strings.Contains(e.Text, "Interrupt signal received"):
			if err := os.WriteFile(release, nil, 0o600); err != nil {
				t.Error(err)
			}
		}
	}

	results, got, err := d.applySampled(ctx, t, c, terragrunt.ApplyInput{Units: units, Events: interrupt, Verb: config.VerbApply}, "apply/hook-failed-interrupted")

	if !got.Signalled || !errors.Is(err, context.Canceled) {
		t.Errorf("Apply(interrupted) = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
	}
	wantRead(t, results, map[string]reading{"app": {"failed", ""}, "after": {"early exit", "app"}})
}

// A hook still running 15 seconds after the interrupt gets it from
// Terragrunt, which says it exited with Go's status for a process a
// signal ended: the interrupt stopped the unit before OpenTofu ran, so it
// reads cancelled, as does the unit that needed it.
func TestApplyInterruptedCancelsAUnitWhoseHookGetsTheInterrupt(t *testing.T) {
	d := newDemo(t, "fresh")
	writeScratch(t, d, map[string]string{"app": hookOn("apply", "sleep 30"), "after": dependencyOn("app")})
	c := d.client()
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch")})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	app := mustPath(t, "scratch/app")
	interrupt := func(e terragrunt.Event) {
		if e.Unit == app && strings.Contains(e.Text, "Executing hook") {
			cancel()
		}
	}

	results, got, err := d.applySampled(ctx, t, c, terragrunt.ApplyInput{Units: units, Events: interrupt, Verb: config.VerbApply}, "apply/hook-forwarded")

	if !got.Signalled || !errors.Is(err, context.Canceled) {
		t.Errorf("Apply(interrupted) = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
	}
	wantRead(t, results, map[string]reading{"app": {"cancelled", ""}, "after": {"cancelled", ""}})
}

// OpenTofu still applying 15 seconds after the interrupt gets it from
// Terragrunt, says so, and writes the errors that follow from it to its
// stderr: the unit may have applied, so reads unknown.
func TestApplyInterruptedReadsAUnitWhoseOpenTofuGetsTheInterruptUnknown(t *testing.T) {
	d := newDemo(t, "fresh")
	writeScratch(t, d, map[string]string{"quick": ""})
	writeFile(t, filepath.Join(d.root, "scratch", "quick", "main.tf"),
		"resource \"terraform_data\" \"x\" {\n  input = \"x\"\n  provisioner \"local-exec\" {\n    command = \"sleep 30\"\n  }\n}\n")
	c := d.client()
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch")})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	interrupt := func(e terragrunt.Event) {
		if e.Command == "apply" && strings.Contains(e.Text, "Creating...") {
			cancel()
		}
	}

	results, got, err := d.applySampled(ctx, t, c, terragrunt.ApplyInput{Units: units, Events: interrupt, Verb: config.VerbApply}, "apply/tofu-forwarded")

	if !got.Signalled || !errors.Is(err, context.Canceled) {
		t.Errorf("Apply(interrupted) = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
	}
	wantRead(t, results, map[string]reading{"quick": {"unknown", ""}})
	if r := results[mustPath(t, "scratch/quick")]; !slices.ContainsFunc(r.Diagnostic, func(l string) bool { return strings.Contains(l, "execution halted") }) {
		t.Errorf("Apply(interrupted) read quick's diagnostic %q, want OpenTofu's errors after the interrupt", r.Diagnostic)
	}
}

// A destroy runs dependents first, and Terragrunt reports the unit it ran
// and failed as an early exit, naming one of its dependencies: it failed,
// in OpenTofu's words, and each of its dependencies, which waited on it,
// names the unit that stopped it.
func TestDestroyReadsTheUnitItRanThatFailed(t *testing.T) {
	d := newDemo(t, "fresh")
	c := d.client()
	units := applyDownChain(t, d, c, "exit 1")

	results, _, err := d.applySampled(t.Context(), t, c, terragrunt.ApplyInput{Units: units, Verb: config.VerbDestroy}, "destroy/failed")

	if err != nil || c.Runner.(*recording).exited(t) != 1 {
		t.Errorf("Apply(destroy) = %v, exiting %d, want no error, exiting 1", err, c.Runner.(*recording).exited(t))
	}
	wantRead(t, results, map[string]reading{
		"app": {terragrunt.StatusFailed, ""}, "vpc": {terragrunt.StatusEarlyExit, "app"}, "base": {terragrunt.StatusEarlyExit, "vpc"},
	})
	if r := results[mustPath(t, "scratch/app")]; !slices.Contains(r.Diagnostic, "Error: local-exec provisioner error") {
		t.Errorf("Apply(destroy) read app's diagnostic %q, want OpenTofu's error", r.Diagnostic)
	}
}

// Interrupted as the unit it ran destroys, Terragrunt waits for OpenTofu,
// which finishes, then reports every unit an early exit, exiting 0: the
// unit it ran reads unknown, as it may have destroyed what it holds, and
// its dependencies, which waited on it, cancelled.
func TestDestroyInterruptedAsAUnitDestroysReadsItUnknown(t *testing.T) {
	d := newDemo(t, "fresh")
	c := d.client()
	units := applyDownChain(t, d, c, "sleep 4")
	app := mustPath(t, "scratch/app")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	interrupt := func(e terragrunt.Event) {
		if e.Unit == app && e.Command == "destroy" && strings.Contains(e.Text, "Destroying...") {
			cancel()
		}
	}
	runDir := gittest.TempDir(t)
	log := logFile(t)

	got, err := c.Apply(ctx, terragrunt.ApplyInput{Root: d.root, Units: units, Dir: runDir, Events: interrupt, LogFile: log, Verb: config.VerbDestroy})

	if !got.Signalled || !errors.Is(err, context.Canceled) {
		t.Fatalf("Apply(destroy, interrupted) = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
	}
	want := map[unit.Path]terragrunt.Status{
		app:                         terragrunt.StatusUnknown,
		mustPath(t, "scratch/vpc"):  terragrunt.StatusCancelled,
		mustPath(t, "scratch/base"): terragrunt.StatusCancelled,
	}
	for _, r := range got.Results {
		if r.Status != want[r.Unit] {
			t.Errorf("Apply(destroy, interrupted) read %s %s, want %s", r.Unit, r.Status, want[r.Unit])
		}
	}
	d.sample(t, "destroy/interrupted.log", logged(t, log), runDir, sampleRun)
	d.sampleReport(t, "destroy/interrupted.report.json", runDir, runDir, sampleRun)
}

// A destroy's plan runs dependents first too, and Terragrunt reports the
// unit it planned and failed as an early exit: read from its log, it
// failed, in OpenTofu's words.
func TestPlanOfADestroyReadsTheUnitItRanThatFailed(t *testing.T) {
	d := newDemo(t, "fresh")
	c := d.client()
	units := applyDownChain(t, d, c, "true")
	writeFile(t, filepath.Join(d.root, "scratch", "app", "broken.tf"), "output \"z\" {\n  value = file(\"/no/such/file\")\n}\n")
	runDir := gittest.TempDir(t)
	log := logFile(t)

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: units, Dir: runDir, LogFile: log, Destroy: true})

	app := mustPath(t, "scratch/app")
	for _, r := range got.Results {
		want := terragrunt.StatusEarlyExit
		if r.Unit == app {
			want = terragrunt.StatusFailed
		}
		if r.Status != want {
			t.Errorf("Plan(destroy) read %s %s, want %s", r.Unit, r.Status, want)
		}
	}
	if err != nil || len(got.Plans) != 0 {
		t.Errorf("Plan(destroy) = %d plans, %v, want none, and no error", len(got.Plans), err)
	}
	d.sample(t, "plan/destroy-failed.log", logged(t, log), runDir, sampleRun)
	d.sampleReport(t, "plan/destroy-failed.report.json", runDir, runDir, sampleRun)
}

// Terragrunt logs a warning of its own as its errors block retries a
// unit's command: it's an event of the unit's, and the unit's result is
// its last attempt's.
func TestPlanReadsARetryOfAUnit(t *testing.T) {
	d := newDemo(t, "fresh")
	writeScratch(t, d, map[string]string{
		"u": "errors {\n  retry \"any\" {\n    retryable_errors   = [\".*\"]\n    max_attempts       = 2\n    sleep_interval_sec = 1\n  }\n}\n",
	})
	writeFile(t, filepath.Join(d.root, "scratch", "u", "broken.tf"), "output \"z\" {\n  value = file(\"/no/such/file\")\n}\n")
	c := d.client()
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch/u")})
	u := mustPath(t, "scratch/u")
	var retries []unit.Path
	events := func(e terragrunt.Event) {
		if e.Kind == terragrunt.EventRetry {
			retries = append(retries, e.Unit)
		}
	}

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: units, Dir: gittest.TempDir(t), Events: events, LogFile: logFile(t)})

	if err != nil || len(got.Results) != 1 || got.Results[0].Status != terragrunt.StatusFailed {
		t.Errorf("Plan(retried) = %+v, %v, want %s failed, and no error", got.Results, err, u)
	}
	if !slices.Equal(slices.Compact(retries), []unit.Path{u}) {
		t.Errorf("Plan(retried) streamed retries of %v, want %s's alone", retries, u)
	}
}

// A saved plan the state changed after is refused by OpenTofu as stale:
// the unit's result says so.
func TestApplyOfAStalePlanSaysSo(t *testing.T) {
	d := newDemo(t, "fresh")
	writeScratch(t, d, map[string]string{"u": ""})
	c := d.client()
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch/u")})
	plan, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: units, Dir: gittest.TempDir(t), LogFile: logFile(t)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Apply(t.Context(), terragrunt.ApplyInput{Root: d.root, Units: units, Dir: gittest.TempDir(t), Verb: config.VerbApply, LogFile: logFile(t)}); err != nil {
		t.Fatal(err)
	}

	got, err := c.Apply(t.Context(), terragrunt.ApplyInput{
		Root: d.root, Units: units, Dir: gittest.TempDir(t), Verb: config.VerbApply, Plans: plan.PlanDir, LogFile: logFile(t)})

	if err != nil || len(got.Results) != 1 || got.Results[0].Status != terragrunt.StatusFailed || !got.Results[0].Stale {
		t.Errorf("Apply(a stale plan) = %+v, %v, want the unit failed, its plan stale", got.Results, err)
	}
}

// Terragrunt never sets an input already set as a TF_VAR_ variable, so
// one left in terrace's environment would beat the estate's own, an
// account among them: the run never gets it, and its record names it.
func TestRunNeverGetsAnInputFromTheEnvironment(t *testing.T) {
	d := newDemo(t, "fresh")
	u := filepath.Join(d.root, "scratch", "u")
	writeFile(t, filepath.Join(u, "main.tf"), "variable \"account_id\" {}\n\noutput \"account_id\" {\n  value = var.account_id\n}\n")
	writeFile(t, filepath.Join(u, "terragrunt.hcl"), "inputs = {\n  account_id = \"111122223333\"\n}\n")
	c := d.client("TF_VAR_account_id=444455556666")
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch/u")})

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: units, Dir: gittest.TempDir(t), LogFile: logFile(t)})

	if err != nil || len(got.Plans) != 1 || !slices.Contains(got.Removed, "TF_VAR_account_id") {
		t.Fatalf("Plan() = %d plans, removing %q, %v, want its plan, TF_VAR_account_id removed", len(got.Plans), got.Removed, err)
	}
	b, err := os.ReadFile(got.Plans[mustPath(t, "scratch/u")].JSON)
	if err != nil {
		t.Fatal(err)
	}
	var planned struct {
		PlannedValues struct {
			Outputs map[string]struct {
				Value string `json:"value"`
			} `json:"outputs"`
		} `json:"planned_values"`
	}
	if err := json.Unmarshal(b, &planned); err != nil {
		t.Fatal(err)
	}
	if got := planned.PlannedValues.Outputs["account_id"].Value; got != "111122223333" {
		t.Errorf("Plan() planned the account %q, want the estate's 111122223333", got)
	}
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

// find lists a unit whose config Terragrunt can't read, so discovery
// takes it; hcl validate refuses it, before any unit runs, with HCL's own
// diagnostics.
func TestValidateRefusesAConfigTerragruntCantRead(t *testing.T) {
	d := newDemo(t, "fresh")
	broken := writeBroken(t, d)
	c := d.client()
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: broken})

	err := c.Validate(t.Context(), terragrunt.RunInput{Root: d.root, Units: units, Dir: gittest.TempDir(t)})

	e, ok := errors.AsType[*terragrunt.Error](err)
	if !ok || !strings.Contains(e.Said, "Error: ") {
		t.Fatalf("Validate(a broken config) = %v, want HCL's diagnostics", err)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
		t.Errorf("Validate(a broken config) error kind = %q, want %q", kind, errkind.KindConfig)
	}
	validated := c.Runner.(*recording).output(t, "hcl", "validate", "--no-filters-file", "--non-interactive", "--no-color", "--no-tips", "--filter", "./"+broken.String())
	d.sample(t, "validate/broken.stdout", validated.Stdout)
	d.sample(t, "validate/broken.stderr", validated.Stderr)
}

// Terragrunt fails a run whose config it can't read before any unit runs:
// each unit reads as not run, and the error says what Terragrunt said.
// Validation refuses such a config first, so the run is given its unit.
func TestPlanOfABrokenConfigIsAnErrorSayingWhatTerragruntSaid(t *testing.T) {
	d := newDemo(t, "fresh")
	broken := writeBroken(t, d)
	c := d.client()
	runDir := gittest.TempDir(t)
	log := logFile(t)

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{
		Root: d.root, Units: []terragrunt.Unit{{Path: broken}}, Dir: runDir, LogFile: log})

	e, ok := errors.AsType[*terragrunt.Error](err)
	if !ok || e.Said == "" || len(got.Results) != 1 || got.Results[0].Status != terragrunt.StatusNotRun || len(got.Plans) != 0 {
		t.Fatalf("Plan(a broken config) = %v, %v, want %s not run, no plan, and an error saying what Terragrunt said", got.Results, err, broken)
	}
	d.sample(t, "plan/broken.log", logged(t, log), runDir, sampleRun)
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
	runDir := gittest.TempDir(t)

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: found, Dir: runDir, LogFile: logFile(t)})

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

// A unit whose plan saved a plan, then failed in an after hook its errors
// block ignores, reads as its error ignored: the plan it saved goes, so
// no apply of the plans' folder applies it.
func TestPlanLeavesNoPlanOfAUnitWhoseHookFailedIgnored(t *testing.T) {
	d := newDemo(t, "fresh")
	writeScratch(t, d, map[string]string{
		"hooked": "terraform {\n  after_hook \"fails\" {\n    commands = [\"plan\"]\n    execute  = [\"false\"]\n  }\n}\n" +
			"errors {\n  ignore \"everything\" {\n    ignorable_errors = [\".*\"]\n    message = \"ignored\"\n  }\n}\n",
	})
	c := d.client()
	hooked := mustPath(t, "scratch/hooked")
	found := d.discover(t, c, terragrunt.DiscoverInput{Target: hooked})

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: found, Dir: gittest.TempDir(t), LogFile: logFile(t)})

	if err != nil || len(got.Results) != 1 || got.Results[0].Status != terragrunt.StatusErrorIgnored || len(got.Plans) != 0 {
		t.Fatalf("Plan(a failed hook ignored) = %+v, plans %v, %v, want its error ignored and no plan", got.Results, got.Plans, err)
	}
	saved := terragrunt.SavedPlanOf(got.PlanDir, hooked)
	for _, f := range []string{saved.File, saved.JSON} {
		if _, statErr := os.Stat(f); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("Plan(a failed hook ignored) left %s: %v, want it gone", f, statErr)
		}
	}
}

// Terragrunt applies and destroys a unit its exclude block leaves out of
// plans alone, which no reviewed plan holds: a destroy from the reviewed
// plan refuses it, and destroys the reviewed units alone.
func TestDestroyFromAReviewedPlanRunsTheUnitsItReviewed(t *testing.T) {
	d := newDemo(t, "fresh")
	writeScratch(t, d, map[string]string{"a": "", "unplanned": "exclude {\n  if      = true\n  actions = [\"plan\"]\n}\n"})
	c := d.client()
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch")})
	if _, err := c.Apply(t.Context(), terragrunt.ApplyInput{Root: d.root, Units: units, Dir: gittest.TempDir(t), Verb: config.VerbApply, LogFile: logFile(t)}); err != nil {
		t.Fatal(err)
	}
	plan, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: units, Dir: gittest.TempDir(t), Destroy: true, LogFile: logFile(t)})
	a, unplanned := mustPath(t, "scratch/a"), mustPath(t, "scratch/unplanned")
	if _, ok := plan.Plans[a]; err != nil || len(plan.Plans) != 1 || !ok {
		t.Fatalf("Plan(destroy of scratch) = %v, %v, want a's plan alone", plan.Plans, err)
	}

	_, refused := c.Apply(t.Context(), terragrunt.ApplyInput{
		Root: d.root, Units: units, Dir: gittest.TempDir(t), Verb: config.VerbDestroy, Plans: plan.PlanDir, LogFile: logFile(t)})
	got, err := c.Apply(t.Context(), terragrunt.ApplyInput{
		Root: d.root, Units: []terragrunt.Unit{{Path: a}}, Dir: gittest.TempDir(t), Verb: config.VerbDestroy, Plans: plan.PlanDir, LogFile: logFile(t)})

	if e, ok := errors.AsType[*terragrunt.UnreviewedError](refused); !ok || !slices.Equal(e.Units, []unit.Path{unplanned}) {
		t.Errorf("Apply(destroy of scratch) = %v, want an UnreviewedError of %s", refused, unplanned)
	}
	if err != nil || len(got.Results) != 1 || got.Results[0].Unit != a || got.Results[0].Status != terragrunt.StatusSucceeded {
		t.Errorf("Apply(destroy of %s) = %+v, %v, want it destroyed alone", a, got.Results, err)
	}
}

// Terragrunt warns of mock outputs read from a dependency whose outputs a
// unit skips, as it warns of those read: the warning's words are what
// terrace reads a mock read from, and the dependency's block, as
// Terragrunt renders it, tells the two apart.
func TestPlanReadsNoMocksFromADependencyWhoseOutputsAreSkipped(t *testing.T) {
	d := newDemo(t, "fresh")
	dep := func(skip bool) string {
		return fmt.Sprintf("dependency \"a\" {\n  config_path  = \"../a\"\n  skip_outputs = %v\n  mock_outputs = { o = \"m\" }\n}\n", skip)
	}
	writeScratch(t, d, map[string]string{"a": "", "reads": dep(false), "skips": dep(true)})
	c := d.client()
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch")})
	events := &eventLog{}

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: units, Dir: gittest.TempDir(t), Events: events.add, LogFile: logFile(t)})

	a, reads, skips := mustPath(t, "scratch/a"), mustPath(t, "scratch/reads"), mustPath(t, "scratch/skips")
	if err != nil {
		t.Fatalf("Plan(scratch) error = %v", err)
	}
	warned := map[unit.Path]bool{}
	for _, e := range events.events {
		warned[e.Unit] = warned[e.Unit] || e.Kind == terragrunt.EventMockOutputs && e.MockFrom == a
	}
	if !warned[reads] || !warned[skips] {
		t.Errorf("Plan(scratch) warned of mock reads by %v, want Terragrunt's warning for %s and %s", warned, reads, skips)
	}
	for _, r := range got.Results {
		var want []unit.Path
		if r.Unit == reads {
			want = []unit.Path{a}
		}
		if !slices.Equal(r.MockFrom, want) {
			t.Errorf("Plan(scratch) result of %s read mock outputs of %v, want %v", r.Unit, r.MockFrom, want)
		}
	}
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
	runDir := gittest.TempDir(t)
	log := logFile(t)

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: found, Dir: runDir, LogFile: log})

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
	d.sample(t, "plan/no-outputs.log", logged(t, log), runDir, sampleRun)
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

	plan, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: units, Dir: gittest.TempDir(t), Destroy: true, LogFile: logFile(t)})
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
		Root: d.root, Units: units, Dir: gittest.TempDir(t), Events: events.add,
		Verb: config.VerbDestroy, Plans: plan.PlanDir, LogFile: logFile(t),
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

	got, err := c.Plan(t.Context(), terragrunt.PlanInput{Root: d.root, Units: units, Dir: gittest.TempDir(t), LogFile: logFile(t)})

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
		Root: d.root, Units: found, Dir: gittest.TempDir(t),
		Verb: config.VerbApply, LogFile: logFile(t),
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
		Root: d.root, Units: found, Dir: gittest.TempDir(t), Events: cancelOnHold, LogFile: logFile(t)})

	if !got.Signalled || !errors.Is(err, context.Canceled) {
		t.Errorf("Plan(held, then cancelled) = signalled %v, %v, want signalled and context.Canceled", got.Signalled, err)
	}
	if errors.Is(err, terragrunt.ErrNoReport) || errors.Is(err, terragrunt.ErrUnreported) || len(got.Results) != 1 || got.Results[0].Status == terragrunt.StatusNotRun {
		t.Errorf("Plan(held, then cancelled) results %+v, %v, want the unit's from Terragrunt's report", got.Results, err)
	}
}
