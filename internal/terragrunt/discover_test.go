package terragrunt_test

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runner/runnertest"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

const (
	generateArgs = "terragrunt stack generate --no-filters-file --non-interactive --no-color"
	findArgs     = "terragrunt find --no-filters-file --non-interactive --no-color --json --dependencies --dag"
)

// gitRepo is what git says of a repo: its work trees and the other repos
// its index records, by their paths from the top of its main work tree,
// and its default branch.
type gitRepo struct {
	top          string
	trees, links []string
	err          error
	// branch is the default branch; empty, main, git's last answer.
	branch    string
	branchErr error
}

func (c gitRepo) WorkTrees(_ context.Context, dir string) ([]string, error) {
	if dir != c.top {
		return nil, fmt.Errorf("work trees asked of %s, not the top %s", dir, c.top)
	}
	return c.absolute(append([]string{"."}, c.trees...)), c.err
}

func (c gitRepo) Gitlinks(_ context.Context, dir string) ([]string, error) {
	if dir != c.top {
		return nil, fmt.Errorf("gitlinks asked of %s, not the top %s", dir, c.top)
	}
	return c.absolute(c.links), nil
}

func (c gitRepo) DefaultBranch(_ context.Context, dir string) (string, error) {
	if dir != c.top {
		return "", fmt.Errorf("default branch asked of %s, not the top %s", dir, c.top)
	}
	return cmp.Or(c.branch, "main"), c.branchErr
}

func (c gitRepo) absolute(rel []string) []string {
	var out []string
	for _, r := range rel {
		out = append(out, filepath.Join(c.top, filepath.FromSlash(r)))
	}
	return out
}

// discovery is a discovery of target, as flags narrow or widen it, in a
// repo at the top of a git work tree, or in its folder below where below
// names one, whose find answers as it says.
type discovery struct {
	target string
	below  string
	flags  terragrunt.Flags
	// generate is the folder, from the root, stacks generate in: the
	// target's where it's empty, the root's under --with-deps.
	generate string
	// filters are find's --filter arguments, as one string.
	filters string
	out     []byte
	stderr  []byte
	findErr error
	// there is what the find of out's units in the root lists, under
	// --affected; nil lists each, by its path from the root, with no
	// dependencies, but those removed.
	there []byte
	// removed are the units of out, from the root, the work tree no longer
	// holds.
	removed []string
	// trees and links are the repo's other work trees and the other repos
	// its index records, from the top.
	trees, links []string
	gitErr       error
	// branch is the repo's default branch as git names it; empty, main.
	branch    string
	branchErr error
	// configs are the folders below the root holding a ConfigFile.
	configs []string
	// absent leaves the target's folder unmade.
	absent bool
}

// discover runs Discover with Terragrunt answering as d says, in a repo of
// the test's own, and gives the fake that answered and the top of the
// repo's work tree.
func (d discovery) discover(t *testing.T) (terragrunt.Discovery, *runnertest.Fake, string, error) {
	t.Helper()
	top := t.TempDir()
	root := filepath.Join(top, d.below)
	for _, dir := range d.configs {
		writeEmpty(t, filepath.Join(root, filepath.FromSlash(dir), repo.ConfigFile))
	}
	if !d.absent {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(d.target)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	generate := cmp.Or(d.generate, d.target)
	if d.flags.WithDeps {
		generate = "."
	}
	fake := runnertest.New()
	fake.Seed(filepath.Join(root, filepath.FromSlash(generate)), generateArgs, runner.Result{}, nil)
	fake.Seed(top, strings.TrimSpace(findArgs+" "+d.filters), runner.Result{Stdout: d.out, Stderr: d.stderr}, d.findErr)
	if listed := listed(d.out, d.below); d.flags.Affected && len(listed) > 0 {
		there := d.there
		if there == nil {
			there = findOf(t, slices.DeleteFunc(slices.Clone(listed), func(u string) bool { return slices.Contains(d.removed, u) }))
		}
		fake.Seed(root, findArgs+filtersOf(listed), runner.Result{Stdout: there}, nil)
	}
	c := terragrunt.Client{Runner: fake, Git: gitRepo{top: top, trees: d.trees, links: d.links, err: d.gitErr, branch: d.branch, branchErr: d.branchErr}}
	got, err := c.Discover(t.Context(), terragrunt.DiscoverInput{
		Repo:   repo.Repo{Root: root, GitTop: top},
		Target: mustPath(t, d.target),
		Flags:  d.flags,
	})
	return got, fake, top, err
}

// listed are the units find's out lists inside the root, below the top
// where below names it, by their paths from the root, each once.
func listed(out []byte, below string) []string {
	var entries []struct {
		Type string `json:"type"`
		Path string `json:"path"`
	}
	if json.Unmarshal(out, &entries) != nil {
		return nil // a find Discover can't read, which it refuses
	}
	var units []string
	for _, e := range entries {
		rel, err := filepath.Rel(filepath.FromSlash(below), filepath.FromSlash(e.Path))
		if e.Type == "unit" && err == nil && filepath.IsLocal(rel) && !slices.Contains(units, filepath.ToSlash(rel)) {
			units = append(units, filepath.ToSlash(rel))
		}
	}
	return units
}

// filtersOf are the --filter arguments, each after a space, that name
// units, by their paths from the root.
func filtersOf(units []string) string {
	var args string
	for _, u := range units {
		f := "./" + u
		if u == "." {
			f = "."
		}
		args += " --filter " + f
	}
	return args
}

// findOf is find's JSON listing units, by their paths from the folder it
// ran in.
func findOf(t *testing.T, units []string) []byte {
	t.Helper()
	entries := []map[string]string{}
	for _, u := range units {
		entries = append(entries, map[string]string{"type": "unit", "path": u})
	}
	b, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// writeEmpty writes an empty file at path, and the folders it's in.
func writeEmpty(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func unitPaths(units []terragrunt.Unit) []unit.Path {
	out := make([]unit.Path, len(units))
	for i, u := range units {
		out[i] = u.Path
	}
	return out
}

// ran are the commands fake ran, each as its folder and command line.
func ran(fake *runnertest.Fake) []string {
	var out []string
	for _, cmd := range fake.Ran() {
		out = append(out, cmd.Dir+": "+cmd.String())
	}
	return out
}

func TestDiscoverRunsTheUnitsFindListsInItsOrder(t *testing.T) {
	d := discovery{
		target:  "acme-prod/production",
		filters: "--filter ./acme-prod/production --filter ./acme-prod/production/**",
		out: []byte(`[
			{"type": "unit", "path": "acme-prod/production/platform/eu-west-1/vpc"},
			{"type": "unit", "path": "acme-prod/production/api/eu-west-1/database", "dependencies": ["acme-prod/production/platform/eu-west-1/vpc"]},
			{"type": "unit", "path": "acme-prod/production/api/eu-west-1/service", "dependencies": ["acme-prod/production/api/eu-west-1/database"]}
		]`),
	}

	got, _, _, err := d.discover(t)

	if err != nil {
		t.Fatalf("Discover() error = %v", err)
	}
	vpc, database, service := mustPath(t, "acme-prod/production/platform/eu-west-1/vpc"),
		mustPath(t, "acme-prod/production/api/eu-west-1/database"), mustPath(t, "acme-prod/production/api/eu-west-1/service")
	want := []terragrunt.Unit{{Path: vpc}, {Path: database, Dependencies: []unit.Path{vpc}}, {Path: service, Dependencies: []unit.Path{database}}}
	if fmt.Sprint(got.Units) != fmt.Sprint(want) || got.Removed != nil {
		t.Errorf("Discover() = %v, want units %v and none removed", got, want)
	}
}

// find's sample is of the whole estate, a stack added: the stack is no
// unit, its generated units are, and a unit whose exclude block leaves it
// out of every command is one, since Terragrunt's report says it's left
// out (spec 2.6.4).
func TestDiscoverReadsTheEstatesFind(t *testing.T) {
	d := discovery{target: ".", out: readSample(t, "find/estate.json")}

	got, _, _, err := d.discover(t)

	if err != nil {
		t.Fatalf("Discover() error = %v", err)
	}
	units := unitPaths(got.Units)
	for _, want := range mustPaths(t,
		"acme-staging/staging/stack/first", "acme-staging/staging/stack/.terragrunt-stack/second",
		"acme-shared/shared/network/eu-west-1/transit",
	) {
		if !slices.Contains(units, want) {
			t.Errorf("Discover() units = %v, want %s among them", units, want)
		}
	}
	if stack := mustPath(t, "acme-staging/staging/stack"); slices.Contains(units, stack) {
		t.Errorf("Discover() units = %v, want the stack %s left out", units, stack)
	}
}

// One find, at the top of the root's git work tree, takes the target's
// units as the flags narrow or widen them (spec 3.2.1, 3.2.3); under
// --affected, a second, in the root, finds which of them the work tree
// holds. Discovery evaluates no config.
func TestDiscoverAsksTerragruntForTheFlagsUnits(t *testing.T) {
	const (
		target   = "--filter ./acme-prod/production --filter ./acme-prod/production/**"
		deps     = "--filter {./acme-prod/production}... --filter {./acme-prod/production/**}..."
		affected = "--filter ./acme-prod/production | [main...HEAD] --filter ./acme-prod/production/** | [main...HEAD]"
		both     = "--filter ./acme-prod/production | [main...HEAD]... --filter ./acme-prod/production/** | [main...HEAD]..."
		below    = "--filter ./live/acme-prod/production --filter ./live/acme-prod/production/**"
		listed   = " --filter ./acme-prod/production/a"
	)
	tests := []struct {
		name     string
		target   string
		below    string
		flags    terragrunt.Flags
		filters  string
		generate string
	}{
		{"takes the target's units", "acme-prod/production", "", terragrunt.Flags{}, target, "acme-prod/production"},
		{"takes every unit of the root", ".", "", terragrunt.Flags{}, "", "."},
		{"takes their dependencies too", "acme-prod/production", "", terragrunt.Flags{WithDeps: true}, deps, "."},
		{"takes the root's units with their dependencies", ".", "", terragrunt.Flags{WithDeps: true}, "--filter {.}... --filter {./**}...", "."},
		{"takes those changed from main", "acme-prod/production", "", terragrunt.Flags{Affected: true}, affected, "acme-prod/production"},
		{"takes those changed with their dependencies", "acme-prod/production", "", terragrunt.Flags{WithDeps: true, Affected: true}, both, "."},
		{"takes the root's changed units", ".", "", terragrunt.Flags{Affected: true}, "--filter [main...HEAD]", "."},
		{"takes a root's units below the top", "acme-prod/production", "live", terragrunt.Flags{}, below, "live/acme-prod/production"},
		{"takes a root below the top whole", ".", "live", terragrunt.Flags{}, "--filter ./live --filter ./live/**", "live"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := `[{"type": "unit", "path": "` + filepath.ToSlash(filepath.Join(tt.below, "acme-prod/production/a")) + `"}]`
			d := discovery{target: tt.target, below: tt.below, flags: tt.flags, filters: tt.filters, out: []byte(out)}

			_, fake, top, err := d.discover(t)

			want := []string{
				filepath.Join(top, tt.generate) + ": " + generateArgs,
				top + ": " + strings.TrimSpace(findArgs+" "+tt.filters),
			}
			if tt.flags.Affected {
				want = append(want, filepath.Join(top, tt.below)+": "+findArgs+listed)
			}
			if got := ran(fake); err != nil || !slices.Equal(got, want) {
				t.Errorf("Discover(%s, %+v) ran %q, %v, want %q", tt.target, tt.flags, got, err, want)
			}
		})
	}
}

// --affected compares the current branch with the repo's default, which git
// names, as Terragrunt's own --filter-affected does.
func TestDiscoverTakesTheUnitsChangedSinceTheReposDefaultBranch(t *testing.T) {
	tests := []struct {
		name, branch, filters string
	}{
		{"since master", "master", "--filter ./acme-prod | [master...HEAD] --filter ./acme-prod/** | [master...HEAD]"},
		{"since a branch with a slash", "release/v2", "--filter ./acme-prod | [release/v2...HEAD] --filter ./acme-prod/** | [release/v2...HEAD]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := discovery{target: "acme-prod", flags: terragrunt.Flags{Affected: true}, branch: tt.branch, filters: tt.filters,
				out: []byte(`[{"type": "unit", "path": "acme-prod/a"}]`)}

			got, _, _, err := d.discover(t)

			if err != nil || len(got.Units) != 1 {
				t.Errorf("Discover(acme-prod, --affected) since %s = %v, %v, want acme-prod/a", tt.branch, got, err)
			}
		})
	}
}

// A default branch no filter can hold, or git's failing to name one, is
// refused before find runs.
func TestDiscoverRefusesADefaultBranchItCantCompareWith(t *testing.T) {
	failed := errors.New("git failed")
	tests := []struct {
		name      string
		branch    string
		branchErr error
		want      error
		kind      errkind.Kind
	}{
		{"one no filter can hold", "a]b", nil, terragrunt.ErrUnfilterable, errkind.KindConfig},
		{"one git can't name", "", failed, failed, errkind.KindConfig},
		{"one with no git to name it", "", fmt.Errorf("git: %w", git.ErrNotInstalled), git.ErrNotInstalled, errkind.KindVersion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := discovery{target: "acme-prod", flags: terragrunt.Flags{Affected: true}, branch: tt.branch, branchErr: tt.branchErr}

			_, fake, _, err := d.discover(t)

			if !errors.Is(err, tt.want) || len(fake.Ran()) > 1 {
				t.Errorf("Discover(acme-prod, --affected) = %v, ran %d commands, want %v before find", err, len(fake.Ran()), tt.want)
			}
			wantKind(t, err, tt.kind)
		})
	}
}

// Outside a git work tree there's no repo to ask for its default branch:
// --affected compares with main, and Terragrunt says why it can't.
func TestDiscoverOutsideGitComparesWithMain(t *testing.T) {
	root := t.TempDir()
	fake := runnertest.New()
	fake.Seed(root, generateArgs, runner.Result{}, nil)
	fake.Seed(root, findArgs+" --filter [main...HEAD]", runner.Result{Stdout: []byte(`[{"type": "unit", "path": "acme-prod/a"}]`)}, nil)
	fake.Seed(root, findArgs+" --filter ./acme-prod/a", runner.Result{Stdout: []byte(`[{"type": "unit", "path": "acme-prod/a"}]`)}, nil)
	c := terragrunt.Client{Runner: fake, Git: gitRepo{top: root, branchErr: errors.New("git asked outside a work tree")}}

	got, err := c.Discover(t.Context(), terragrunt.DiscoverInput{
		Repo: repo.Repo{Root: root}, Target: unit.Root(), Flags: terragrunt.Flags{Affected: true}})

	if err != nil || len(got.Units) != 1 {
		t.Errorf("Discover(., --affected) outside git = %v, %v, want acme-prod/a", got, err)
	}
}

// A unit --affected finds removed on the branch has no config in the work
// tree to run: it's named apart from the units the run takes.
func TestDiscoverNamesTheUnitsRemovedOnTheBranchApart(t *testing.T) {
	d := discovery{
		target:  "acme-prod",
		flags:   terragrunt.Flags{Affected: true},
		filters: "--filter ./acme-prod | [main...HEAD] --filter ./acme-prod/** | [main...HEAD]",
		out:     []byte(`[{"type": "unit", "path": "acme-prod/a"}, {"type": "unit", "path": "acme-prod/gone"}]`),
		removed: []string{"acme-prod/gone"},
	}

	got, _, _, err := d.discover(t)

	if err != nil || !slices.Equal(unitPaths(got.Units), mustPaths(t, "acme-prod/a")) || !slices.Equal(got.Removed, mustPaths(t, "acme-prod/gone")) {
		t.Errorf("Discover(acme-prod, --affected) = %v, %v, want acme-prod/a to run and acme-prod/gone removed", got, err)
	}
}

// A target whose every changed unit was removed holds no unit to run: it's
// refused, with what was removed.
func TestDiscoverRefusesATargetWhoseChangedUnitsWereAllRemoved(t *testing.T) {
	d := discovery{
		target:  "acme-prod",
		flags:   terragrunt.Flags{Affected: true},
		filters: "--filter ./acme-prod | [main...HEAD] --filter ./acme-prod/** | [main...HEAD]",
		out:     []byte(`[{"type": "unit", "path": "acme-prod/gone"}]`),
		removed: []string{"acme-prod/gone"},
	}

	got, _, _, err := d.discover(t)

	if e, ok := errors.AsType[*terragrunt.NoUnitsError](err); !ok || !e.Affected || got.Units != nil || !slices.Equal(got.Removed, mustPaths(t, "acme-prod/gone")) {
		t.Errorf("Discover(acme-prod, --affected) = %v, %v, want a NoUnitsError, acme-prod/gone removed", got, err)
	}
	wantKind(t, err, errkind.KindNoUnits)
}

// Every other work tree, and other repo git's index records, within the
// target's reach is left out: their units are another checkout's. One
// outside its reach is no matter, though no filter could name it.
func TestDiscoverLeavesOutTheCheckoutsWithinReach(t *testing.T) {
	tests := []struct {
		name    string
		target  string
		trees   []string
		filters string
	}{
		{"of the root", ".", []string{".claude/worktrees/agent", "../elsewhere"},
			"--filter !./.claude/worktrees/agent --filter !./.claude/worktrees/agent/** --filter !./acme-prod/vendor --filter !./acme-prod/vendor/**"},
		{"of a target holding one", "acme-prod", []string{"wt/fix[1]"},
			"--filter ./acme-prod --filter ./acme-prod/** --filter !./acme-prod/vendor --filter !./acme-prod/vendor/**"},
		{"of a target that is one", "acme-prod/vendor", []string{"wt/fix[1]"},
			"--filter ./acme-prod/vendor --filter ./acme-prod/vendor/** --filter !./acme-prod/vendor --filter !./acme-prod/vendor/**"},
		{"of a target holding none", "acme-staging", []string{"wt/fix[1]", "acme-staging-old"}, "--filter ./acme-staging --filter ./acme-staging/**"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := discovery{
				target:  tt.target,
				trees:   tt.trees,
				links:   []string{"acme-prod/vendor"},
				filters: tt.filters,
				out:     []byte(`[{"type": "unit", "path": "acme-prod/a"}]`),
			}

			got, _, _, err := d.discover(t)

			if want := mustPaths(t, "acme-prod/a"); err != nil || !slices.Equal(unitPaths(got.Units), want) {
				t.Errorf("Discover(%s) = %v, %v, want %v, the checkouts within reach left out", tt.target, unitPaths(got.Units), err, want)
			}
		})
	}
}

// A checkout no filter can name, within the target's reach, is refused:
// --with-deps reaches the whole repo, wherever the target is.
func TestDiscoverRefusesACheckoutNoFilterNamesWithinReach(t *testing.T) {
	tests := []struct {
		name   string
		target string
		flags  terragrunt.Flags
	}{
		{"under the root", ".", terragrunt.Flags{}},
		{"under the target", "wt", terragrunt.Flags{}},
		{"with the dependencies", "acme-prod", terragrunt.Flags{WithDeps: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := discovery{target: tt.target, flags: tt.flags, trees: []string{"wt/fix[1]"}}

			_, fake, _, err := d.discover(t)

			if !errors.Is(err, terragrunt.ErrUnfilterable) || len(fake.Ran()) > 1 {
				t.Errorf("Discover(%s, %+v) beside wt/fix[1] = %v, ran %d commands, want ErrUnfilterable before find", tt.target, tt.flags, err, len(fake.Ran()))
			}
		})
	}
}

func TestDiscoverReturnsGitsFailureToListTheCheckouts(t *testing.T) {
	tests := []struct {
		name string
		err  error
		kind errkind.Kind
	}{
		{"of the repo", errors.New("git failed"), errkind.KindConfig},
		{"with no git", fmt.Errorf("git: %w", git.ErrNotInstalled), errkind.KindVersion},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := discovery{target: ".", gitErr: tt.err}

			_, _, _, err := d.discover(t)

			if !errors.Is(err, tt.err) {
				t.Errorf("Discover() error = %v, want git's", err)
			}
			wantKind(t, err, tt.kind)
		})
	}
}

// A root below the top of its git work tree names its units from itself,
// though find names them from the top. Under --affected, a unit's
// dependencies are those the find in the root names in the work tree:
// --affected's own find names them in Terragrunt's work tree of the
// default branch, no unit of the repo's.
func TestDiscoverNamesUnitsFromTheRootBelowTheTop(t *testing.T) {
	d := discovery{
		target:  "acme-prod/production",
		below:   "live",
		flags:   terragrunt.Flags{Affected: true},
		filters: "--filter ./live/acme-prod/production | [main...HEAD] --filter ./live/acme-prod/production/** | [main...HEAD]",
		out:     readSample(t, "find/changed-below-the-top.json"),
		there: []byte(`[{"type": "unit", "path": "acme-prod/production/api/eu-west-1/service",
			"dependencies": ["acme-prod/production/api/eu-west-1/database", "../shared/net"]}]`),
	}

	got, _, _, err := d.discover(t)

	service, database := mustPath(t, "acme-prod/production/api/eu-west-1/service"), mustPath(t, "acme-prod/production/api/eu-west-1/database")
	want := []terragrunt.Unit{{Path: service, Dependencies: []unit.Path{database}}}
	if err != nil || fmt.Sprint(got.Units) != fmt.Sprint(want) {
		t.Errorf("Discover() = %v, %v, want %v", got.Units, err, want)
	}
}

// --affected --with-deps takes a changed unit's dependency outside the
// target, and keeps it as the unit's dependency.
func TestDiscoverTakesAChangedUnitsDependencyOutsideTheTarget(t *testing.T) {
	d := discovery{
		target:  "acme-prod/production",
		flags:   terragrunt.Flags{Affected: true, WithDeps: true},
		filters: "--filter ./acme-prod/production | [main...HEAD]... --filter ./acme-prod/production/** | [main...HEAD]...",
		out: []byte(`[
			{"type": "unit", "path": "acme-shared/shared/network"},
			{"type": "unit", "path": "acme-prod/production/a", "dependencies": ["../../tmp/terragrunt-worktree-HEAD-1/acme-shared/shared/network"]}
		]`),
		there: []byte(`[
			{"type": "unit", "path": "acme-shared/shared/network"},
			{"type": "unit", "path": "acme-prod/production/a", "dependencies": ["acme-shared/shared/network"]}
		]`),
	}

	got, _, _, err := d.discover(t)

	network, a := mustPath(t, "acme-shared/shared/network"), mustPath(t, "acme-prod/production/a")
	want := []terragrunt.Unit{{Path: network}, {Path: a, Dependencies: []unit.Path{network}}}
	if err != nil || fmt.Sprint(got.Units) != fmt.Sprint(want) {
		t.Errorf("Discover(acme-prod/production, --affected --with-deps) = %v, %v, want %v", got.Units, err, want)
	}
}

// A dependency outside the root is no unit terrace can name, so a unit
// depending on one depends on the rest alone.
func TestDiscoverLeavesOutADependencyOutsideTheRoot(t *testing.T) {
	d := discovery{target: ".", below: "live", filters: "--filter ./live --filter ./live/**", out: []byte(`[
		{"type": "unit", "path": "live/acme-prod/a"},
		{"type": "unit", "path": "live/acme-prod/b", "dependencies": ["live/acme-prod/a", "shared/net", "../elsewhere", "/abs/elsewhere"]}
	]`)}

	got, _, _, err := d.discover(t)

	if want := mustPaths(t, "acme-prod/a"); err != nil || len(got.Units) != 2 || !slices.Equal(got.Units[1].Dependencies, want) {
		t.Errorf("Discover() = %v, %v, want acme-prod/b depending on %v alone", got, err, want)
	}
}

// A unit outside the root, as --with-deps can take, is refused.
func TestDiscoverRefusesAUnitOutsideTheRoot(t *testing.T) {
	d := discovery{
		target: "acme-prod", below: "live", flags: terragrunt.Flags{WithDeps: true},
		filters: "--filter {./live/acme-prod}... --filter {./live/acme-prod/**}...",
		out:     []byte(`[{"type": "unit", "path": "shared/net"}, {"type": "unit", "path": "live/acme-prod/a", "dependencies": ["shared/net"]}]`),
	}

	_, _, _, err := d.discover(t)

	if outside, ok := errors.AsType[*terragrunt.OutsideError](err); !ok || outside.Unit != "shared/net" {
		t.Errorf("Discover() error = %v, want an OutsideError of shared/net", err)
	}
	wantKind(t, err, errkind.KindConfig)
}

// A target inside a stack's generated folder is generated from the folder
// holding the outermost one, whose stack generates it.
func TestDiscoverGeneratesATargetInAStackFromItsStack(t *testing.T) {
	d := discovery{
		target:   "acme-staging/stack/.terragrunt-stack/inner/.terragrunt-stack/unit",
		generate: "acme-staging/stack",
		filters: "--filter ./acme-staging/stack/.terragrunt-stack/inner/.terragrunt-stack/unit " +
			"--filter ./acme-staging/stack/.terragrunt-stack/inner/.terragrunt-stack/unit/**",
		out: []byte(`[{"type": "unit", "path": "acme-staging/stack/.terragrunt-stack/inner/.terragrunt-stack/unit"}]`),
	}

	got, fake, top, err := d.discover(t)

	if generated := filepath.Join(top, "acme-staging", "stack"); err != nil || len(got.Units) != 1 || fake.Ran()[0].Dir != generated {
		t.Errorf("Discover() = %v, %v, generating in %s, want the unit, generated in %s", got, err, fake.Ran()[0].Dir, generated)
	}
}

func TestDiscoverRefusesATargetWithNoUnit(t *testing.T) {
	tests := []struct {
		name  string
		flags terragrunt.Flags
		out   string
	}{
		{"refuses one holding none", terragrunt.Flags{}, `[]`},
		{"refuses one holding only a stack", terragrunt.Flags{}, `[{"type": "stack", "path": "."}]`},
		{"refuses one with none changed, saying so", terragrunt.Flags{Affected: true}, `[]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filters := ""
			if tt.flags.Affected {
				filters = "--filter [main...HEAD]"
			}
			d := discovery{target: ".", flags: tt.flags, filters: filters, out: []byte(tt.out)}

			_, _, _, err := d.discover(t)

			got, ok := errors.AsType[*terragrunt.NoUnitsError](err)
			if !ok || !got.Target.IsRoot() || got.Affected != tt.flags.Affected {
				t.Fatalf("Discover() error = %v, want a NoUnitsError of the root, Affected %v", err, tt.flags.Affected)
			}
			wantKind(t, err, errkind.KindNoUnits)
		})
	}
}

// A unit under a terrace.hcl of its own sets another estate's rules.
func TestDiscoverRefusesAUnitUnderAnotherConfig(t *testing.T) {
	d := discovery{
		target:  "acme-prod",
		filters: "--filter ./acme-prod --filter ./acme-prod/**",
		out:     []byte(`[{"type": "unit", "path": "acme-prod/a"}, {"type": "unit", "path": "acme-prod/nested/b"}]`),
		configs: []string{"acme-prod/nested"},
	}

	_, _, top, err := d.discover(t)

	want := filepath.Join(top, "acme-prod", "nested", repo.ConfigFile)
	if b, ok := errors.AsType[*repo.BoundaryError](err); !ok || !errors.Is(err, repo.ErrOtherConfig) || b.Other != want {
		t.Errorf("Discover() error = %v, want a BoundaryError naming %s", err, want)
	}
}

func TestDiscoverRefusesATargetNoFilterNamesAlone(t *testing.T) {
	for _, target := range []string{"a/b*", "a/b(1)", `a/b\c`, "a/b ", "a/ b"} {
		t.Run(target, func(t *testing.T) {
			d := discovery{target: target}

			_, fake, _, err := d.discover(t)

			if !errors.Is(err, terragrunt.ErrUnfilterable) || len(fake.Ran()) > 1 {
				t.Errorf("Discover(%q) error = %v, ran %d commands, want ErrUnfilterable before find", target, err, len(fake.Ran()))
			}
			wantKind(t, err, errkind.KindConfig)
		})
	}
}

// A target that isn't there holds no unit, and nothing runs to say so.
func TestDiscoverRefusesATargetThatIsntThere(t *testing.T) {
	d := discovery{target: "acme-prod/gone", flags: terragrunt.Flags{Affected: true}, absent: true}

	_, fake, _, err := d.discover(t)

	if got, ok := errors.AsType[*terragrunt.NoUnitsError](err); !ok || got.Target.String() != "acme-prod/gone" || !got.Affected || len(fake.Ran()) != 0 {
		t.Errorf("Discover(acme-prod/gone, --affected) = %v, ran %v, want a NoUnitsError of it under --affected, nothing run", err, fake.Ran())
	}
	wantKind(t, err, errkind.KindNoUnits)
}

// Terragrunt's report names the root's own unit by the root's folder name,
// as it names a unit of that path: a run of both is refused, since no row
// could say which it's about.
func TestDiscoverRefusesTheRootsUnitBesideOneNamedAlike(t *testing.T) {
	d := discovery{target: ".", below: "infra", filters: "--filter ./infra --filter ./infra/**",
		out: []byte(`[{"type": "unit", "path": "infra"}, {"type": "unit", "path": "infra/infra"}, {"type": "unit", "path": "infra/other"}]`)}

	_, _, _, err := d.discover(t)

	if got, ok := errors.AsType[*terragrunt.NamedAlikeError](err); !ok || got.Unit.String() != "infra" {
		t.Errorf("Discover(.) of a root called infra and its unit infra = %v, want a NamedAlikeError of infra", err)
	}
	wantKind(t, err, errkind.KindConfig)
}

func TestDiscoverRefusesFindsOutputItCantRead(t *testing.T) {
	tests := []struct{ name, out string }{
		{"refuses text", "acme-prod/production/a\n"},
		{"refuses an object", `{"type": "unit", "path": "a"}`},
		{"refuses a unit with no path", `[{"type": "unit"}]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := discovery{target: ".", out: []byte(tt.out)}

			_, _, _, err := d.discover(t)

			if !errors.Is(err, terragrunt.ErrUnreadableFind) {
				t.Errorf("Discover() error = %v, want ErrUnreadableFind", err)
			}
			wantKind(t, err, errkind.KindVersion)
		})
	}
}

func TestDiscoverPassesOnWhatTerragruntSaidOfAFailure(t *testing.T) {
	stderr := "ERROR failed to find units\n"
	d := discovery{target: ".", stderr: []byte(stderr), findErr: runnertest.Exit(1)}

	_, _, top, err := d.discover(t)

	if got, ok := errors.AsType[*terragrunt.Error](err); !ok || got.Dir != top || got.Said != stderr {
		t.Errorf("Discover() error = %v, want a *terragrunt.Error in %s saying %q", err, top, stderr)
	}
	wantKind(t, err, errkind.KindConfig)
}

func TestDiscoverRefusesWithTerragruntMissing(t *testing.T) {
	root := t.TempDir()
	fake := runnertest.New()
	fake.Seed(root, generateArgs, runner.Result{}, fmt.Errorf("terragrunt: %w", runner.ErrNotFound))
	c := terragrunt.Client{Runner: fake, Git: gitRepo{top: root}}

	_, err := c.Discover(t.Context(), terragrunt.DiscoverInput{Repo: repo.Repo{Root: root, GitTop: root}, Target: unit.Root()})

	if !errors.Is(err, terragrunt.ErrNotInstalled) {
		t.Errorf("Discover() error = %v, want ErrNotInstalled", err)
	}
	wantKind(t, err, errkind.KindVersion)
}

// A discovery cut short as its context ends failed for no fault of the
// estate's: its error is the context's, never Terragrunt's.
func TestDiscoverCutShortReturnsTheContextsError(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c := terragrunt.Client{Runner: runnertest.New(), Git: gitRepo{top: root}}

	_, err := c.Discover(ctx, terragrunt.DiscoverInput{Repo: repo.Repo{Root: root, GitTop: root}, Target: unit.Root()})

	if _, isTerragrunts := errors.AsType[*terragrunt.Error](err); !errors.Is(err, context.Canceled) || isTerragrunts {
		t.Errorf("Discover() cut short = %v, want context.Canceled, no *terragrunt.Error", err)
	}
}
