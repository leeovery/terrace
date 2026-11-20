package terragrunt_test

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/git/gittest"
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

// gitRepo is what git says of a repo: its work trees, the other repos its
// index records, and the folders it doesn't track or ignores, by their
// paths from the top of its main work tree, and the work tree a folder is
// in.
type gitRepo struct {
	top string
	// typed is the top as git spells the checkouts it gives, as they were
	// typed; empty, top.
	typed                            string
	trees, links, untracked, ignored []string
	err                              error
	// placed are the folders, from the top, in another work tree, by that
	// work tree's top from the top: TopLevel of a folder at or below one
	// is that top, of any other the repo's own. refused are the folders
	// whose checkout git exits refusing to read.
	placed  map[string]string
	refused []string
	topErr  error
	// asked are the folders TopLevel is asked of, from the top.
	asked *[]string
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

func (c gitRepo) UntrackedFolders(_ context.Context, dir string) ([]string, error) {
	if dir != c.top {
		return nil, fmt.Errorf("untracked folders asked of %s, not the top %s", dir, c.top)
	}
	return c.absolute(c.untracked), nil
}

func (c gitRepo) IgnoredFolders(_ context.Context, dir string) ([]string, error) {
	if dir != c.top {
		return nil, fmt.Errorf("ignored folders asked of %s, not the top %s", dir, c.top)
	}
	var out []string
	for _, f := range c.ignored {
		out = append(out, filepath.Join(c.top, filepath.FromSlash(f)))
	}
	return out, nil
}

func (c gitRepo) TopLevel(_ context.Context, dir string) (string, error) {
	rel, err := filepath.Rel(c.top, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("top level asked of %s, outside the top %s", dir, c.top)
	}
	r := filepath.ToSlash(rel)
	*c.asked = append(*c.asked, r)
	if slices.ContainsFunc(c.refused, func(folder string) bool { return within(folder, r) }) {
		return "", &git.Error{Dir: dir, Args: []string{"rev-parse", "--show-toplevel"}, Stderr: "fatal: not a git repository: .git", Err: &runner.ExitError{Code: 128}}
	}
	for folder, top := range c.placed {
		if within(folder, r) {
			return filepath.Join(c.top, filepath.FromSlash(top)), c.topErr
		}
	}
	return c.top, c.topErr
}

// within reports whether the slash path p is folder or below it.
func within(folder, p string) bool { return p == folder || strings.HasPrefix(p, folder+"/") }

func (c gitRepo) absolute(rel []string) []string {
	var out []string
	for _, r := range rel {
		out = append(out, filepath.Join(cmp.Or(c.typed, c.top), filepath.FromSlash(r)))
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
	// filters are find's arguments after its own, as one string: under
	// --affected, --filter-affected and the filters that leave folders
	// out, which the find of its units under the target takes too.
	filters string
	out     []byte
	stderr  []byte
	findErr error
	// there is what the find of the units of out under the target lists,
	// under --affected; nil lists each, by its path from the top, with no
	// dependencies, but those removed.
	there []byte
	// removed are the units of out, from the root, the work tree no longer
	// holds.
	removed []string
	// trees and links are the repo's other work trees and the other repos
	// its index records, from the top; untracked the folders git lists
	// untracked, and repos those of them holding a .git; ignored those git
	// lists ignored, placed those of their folders git places in another
	// work tree, by its top, and refused those whose checkout git refuses
	// to read; each of placed and refused holds a .git. Each is made, but
	// where gone names it.
	trees, links, untracked, repos, ignored, gone []string
	placed                                        map[string]string
	refused                                       []string
	topErr                                        error
	// asked gathers the folders git is asked to place, where it's set.
	asked *[]string
	// typed spells the top as git spells the checkouts it gives; nil, as
	// the disk holds it.
	typed  func(top string) string
	gitErr error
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
	c, fake, in := d.client(t)
	got, err := c.Discover(t.Context(), in)
	return got, fake, in.Repo.GitTop, err
}

// client is a client whose Terragrunt answers as d says, in a repo of the
// test's own, the fake that answers, and the input of a discovery of d's
// target.
func (d discovery) client(t *testing.T) (terragrunt.Client, *runnertest.Fake, terragrunt.DiscoverInput) {
	t.Helper()
	top := gittest.TempDir(t)
	root := filepath.Join(top, d.below)
	for _, dir := range d.configs {
		writeEmpty(t, filepath.Join(root, filepath.FromSlash(dir), repo.ConfigFile))
	}
	untracked := slices.Concat(d.untracked, d.repos)
	for _, dir := range slices.Concat(d.trees, d.links, untracked, d.ignored) {
		if !slices.Contains(d.gone, dir) {
			mkdir(t, filepath.Join(top, filepath.FromSlash(dir)))
		}
	}
	for _, dir := range slices.Concat(d.repos, slices.Collect(maps.Keys(d.placed)), d.refused) {
		mkdir(t, filepath.Join(top, filepath.FromSlash(dir), ".git"))
	}
	typed := top
	if d.typed != nil {
		typed = d.typed(top)
		if _, err := os.Stat(typed); err != nil {
			t.Skipf("the disk under the temporary folder takes %s and %s apart", top, typed)
		}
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
	if changed := listedUnder(d.out, d.below, d.target); d.flags.Affected && len(changed) > 0 {
		there := d.there
		if there == nil {
			there = findOf(t, d.below, slices.DeleteFunc(slices.Clone(changed), func(u string) bool { return slices.Contains(d.removed, u) }))
		}
		exclusions := strings.TrimPrefix(d.filters, "--filter-affected")
		fake.Seed(top, findArgs+filtersOf(changed, d.below, d.flags)+exclusions, runner.Result{Stdout: there}, nil)
	}
	g := gitRepo{
		top: top, typed: typed, trees: d.trees, links: d.links, untracked: untracked, ignored: d.ignored, err: d.gitErr,
		placed: d.placed, refused: d.refused, topErr: d.topErr, asked: cmp.Or(d.asked, new([]string)),
	}
	in := terragrunt.DiscoverInput{Repo: repo.Repo{Root: root, GitTop: top}, Target: mustPath(t, d.target), Flags: d.flags}
	return terragrunt.Client{Runner: fake, Git: g, Environ: []string{"PATH=/bin", "AWS_PROFILE=acme-shared"}}, fake, in
}

// listedUnder are the units find's out lists at or below target, in the
// root below the top where below names it, by their paths from the root,
// each once.
func listedUnder(out []byte, below, target string) []string {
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
		u := filepath.ToSlash(rel)
		under := target == "." || u == target || strings.HasPrefix(u, target+"/")
		if e.Type == "unit" && err == nil && filepath.IsLocal(rel) && under && !slices.Contains(units, u) {
			units = append(units, u)
		}
	}
	return units
}

// filtersOf are the --filter arguments, each after a space, that name
// units, by their paths from the root, from the top, the root below it
// where below names it, each with its dependencies where flags take them.
func filtersOf(units []string, below string, flags terragrunt.Flags) string {
	var args string
	for _, u := range units {
		f := "./" + path.Join(below, u)
		if f == "./." {
			f = "."
		}
		if flags.WithDeps {
			f = "{" + f + "}..."
		}
		args += " --filter " + f
	}
	return args
}

// findOf is find's JSON listing units, by their paths from the root, as a
// find at the top lists them, the root below it where below names it.
func findOf(t *testing.T, below string, units []string) []byte {
	t.Helper()
	entries := []map[string]string{}
	for _, u := range units {
		entries = append(entries, map[string]string{"type": "unit", "path": path.Join(below, u)})
	}
	b, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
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
// units as the flags narrow or widen them (spec 3.2.1, 3.2.3), once the
// stacks it can reach are generated; under --affected, Terragrunt's own
// find of the changed units, then a second of those under the target,
// with their dependencies under --with-deps, finds which of them the work
// tree holds.
func TestDiscoverAsksTerragruntForTheFlagsUnits(t *testing.T) {
	const (
		target = "--filter ./acme-prod/production --filter ./acme-prod/production/**"
		deps   = "--filter {./acme-prod/production}... --filter {./acme-prod/production/**}..."
		below  = "--filter ./live/acme-prod/production --filter ./live/acme-prod/production/**"
	)
	tests := []struct {
		name     string
		target   string
		below    string
		flags    terragrunt.Flags
		filters  string
		generate string
		// there are the --filter arguments of the second find, under
		// --affected.
		there string
	}{
		{"takes the target's units", "acme-prod/production", "", terragrunt.Flags{}, target, "acme-prod/production", ""},
		{"takes every unit of the root", ".", "", terragrunt.Flags{}, "", ".", ""},
		{"takes their dependencies too", "acme-prod/production", "", terragrunt.Flags{WithDeps: true}, deps, ".", ""},
		{"takes the root's units with their dependencies", ".", "", terragrunt.Flags{WithDeps: true}, "--filter {.}... --filter {./**}...", ".", ""},
		{"takes those changed", "acme-prod/production", "", terragrunt.Flags{Affected: true}, "--filter-affected", "acme-prod/production",
			"--filter ./acme-prod/production/a"},
		{"takes those changed with their dependencies", "acme-prod/production", "", terragrunt.Flags{WithDeps: true, Affected: true}, "--filter-affected", ".",
			"--filter {./acme-prod/production/a}..."},
		{"takes the root's changed units", ".", "", terragrunt.Flags{Affected: true}, "--filter-affected", ".", "--filter ./acme-prod/production/a"},
		{"takes a root's changed units below the top", "acme-prod/production", "live", terragrunt.Flags{Affected: true}, "--filter-affected",
			"live/acme-prod/production", "--filter ./live/acme-prod/production/a"},
		{"takes a root's units below the top", "acme-prod/production", "live", terragrunt.Flags{}, below, "live/acme-prod/production", ""},
		{"takes a root below the top whole", ".", "live", terragrunt.Flags{}, "--filter ./live --filter ./live/**", "live", ""},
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
				want = append(want, top+": "+findArgs+" "+tt.there)
			}
			if got := ran(fake); err != nil || !slices.Equal(got, want) {
				t.Errorf("Discover(%s, %+v) ran %q, %v, want %q", tt.target, tt.flags, got, err, want)
			}
		})
	}
}

// --affected is Terragrunt's own: its --filter-affected finds the units
// changed since the default branch it names, beside no path filter, which
// it would take the union of, and terrace keeps those at or below the
// target by their paths, never one whose folder only begins alike.
func TestDiscoverTakesTerragruntsAffectedUnitsUnderTheTarget(t *testing.T) {
	d := discovery{
		target: "acme-prod", flags: terragrunt.Flags{Affected: true}, filters: "--filter-affected",
		out: []byte(`[{"type": "unit", "path": "acme-prod/a"}, {"type": "unit", "path": "acme-prod-old/b"},
			{"type": "unit", "path": "acme-staging/c"}, {"type": "unit", "path": "acme-prod/d/e"}]`),
	}

	got, fake, top, err := d.discover(t)

	if want := mustPaths(t, "acme-prod/a", "acme-prod/d/e"); err != nil || !slices.Equal(unitPaths(got.Units), want) {
		t.Errorf("Discover(acme-prod, --affected) = %v, %v, want %v", unitPaths(got.Units), err, want)
	}
	want := []string{
		filepath.Join(top, "acme-prod") + ": " + generateArgs,
		top + ": " + findArgs + " --filter-affected",
		top + ": " + findArgs + " --filter ./acme-prod/a --filter ./acme-prod/d/e",
	}
	if got := ran(fake); !slices.Equal(got, want) {
		t.Errorf("Discover(acme-prod, --affected) ran %q, want %q", got, want)
	}
}

// The folders discovery leaves out, within the target's reach, are left
// out of both of --affected's finds.
func TestDiscoverLeavesOutTheFoldersApartFromTheAffectedUnits(t *testing.T) {
	d := discovery{
		target: ".", flags: terragrunt.Flags{Affected: true}, trees: []string{".claude/worktrees/agent"},
		filters: "--filter-affected --filter !./.claude/worktrees/agent --filter !./.claude/worktrees/agent/**",
		out:     []byte(`[{"type": "unit", "path": "acme-prod/a"}]`),
	}

	got, fake, _, err := d.discover(t)

	if want := mustPaths(t, "acme-prod/a"); err != nil || !slices.Equal(unitPaths(got.Units), want) {
		t.Errorf("Discover(., --affected) = %v, %v, want %v", unitPaths(got.Units), err, want)
	}
	if n := len(fake.Ran()); n != 3 {
		t.Errorf("Discover(., --affected) ran %q, want generate and two finds, each leaving the work tree out", ran(fake))
	}
}

// 2.1.3: a folder no filter can hold is named by its path from the root,
// as the person gives paths, though find runs from the top of the root's
// work tree: the target, and a checkout within reach, outside the root
// too. A root whose own path from that top no filter holds is named by
// that path, whatever the target, under --affected too.
func TestAnUnfilterableNameIsGivenFromTheRoot(t *testing.T) {
	tests := []struct {
		name string
		d    discovery
		want string
		root bool
	}{
		{"the target", discovery{below: "infra", target: "a/b*"}, "a/b*", false},
		{"a checkout under the root", discovery{below: "infra", target: ".", trees: []string{"infra/wt/fix[1]"}}, "wt/fix[1]", false},
		{"a checkout outside the root, within reach", discovery{below: "infra", target: "acme-prod", flags: terragrunt.Flags{WithDeps: true},
			trees: []string{"wt/fix[1]"}}, "../wt/fix[1]", false},
		{"the root, its path holding filter syntax", discovery{below: "infra(1)", target: "."}, "infra(1)", true},
		{"a target below a root whose path holds filter syntax", discovery{below: "infra (v2)", target: "acme-prod"}, "infra (v2)", true},
		{"a target below a root whose name ends in a blank", discovery{below: "deploy/infra ", target: "acme-prod"}, "deploy/infra ", true},
		{"an affected target below a root whose path holds filter syntax", discovery{below: "infra(1)", target: "acme-prod",
			flags: terragrunt.Flags{Affected: true}}, "infra(1)", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, _, err := tt.d.discover(t)

			if e, ok := errors.AsType[*terragrunt.UnfilterableError](err); !ok || e.Name != tt.want || e.Root != tt.root {
				t.Errorf("Discover() error = %#v, want an *UnfilterableError naming %q, the root %t", err, tt.want, tt.root)
			}
		})
	}
}

// Outside a git work tree there's no repo to ask: --affected is
// Terragrunt's alone, which says why it can't read changes there.
func TestDiscoverOutsideGitLeavesAffectedToTerragrunt(t *testing.T) {
	root := t.TempDir()
	fake := runnertest.New()
	fake.Seed(root, generateArgs, runner.Result{}, nil)
	fake.Seed(root, findArgs+" --filter-affected", runner.Result{Stdout: []byte(`[{"type": "unit", "path": "acme-prod/a"}]`)}, nil)
	fake.Seed(root, findArgs+" --filter ./acme-prod/a", runner.Result{Stdout: []byte(`[{"type": "unit", "path": "acme-prod/a"}]`)}, nil)
	c := terragrunt.Client{Runner: fake, Git: gitRepo{top: root}}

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
		filters: "--filter-affected",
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
		filters: "--filter-affected",
		out:     []byte(`[{"type": "unit", "path": "acme-prod/gone"}]`),
		removed: []string{"acme-prod/gone"},
	}

	got, _, _, err := d.discover(t)

	removed := mustPaths(t, "acme-prod/gone")
	e, ok := errors.AsType[*terragrunt.NoUnitsError](err)
	if !ok || !e.Affected || !slices.Equal(e.Removed, removed) || got.Units != nil || !slices.Equal(got.Removed, removed) {
		t.Errorf("Discover(acme-prod, --affected) = %v, %v, want a NoUnitsError naming acme-prod/gone removed, as the discovery does", got, err)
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

// git's own answer names the other checkouts: a folder it lists untracked
// is one where it holds a .git, as a clone of the estate inside itself
// does, and a new unit not yet added otherwise, which is found; one
// spelled as git keeps it typed is the folder the disk holds; and one
// that's gone holds nothing to leave out, though no filter could name it.
func TestDiscoverLeavesOutTheCheckoutsGitNames(t *testing.T) {
	tests := []struct {
		name    string
		d       discovery
		filters string
	}{
		{
			name:    "a repo git doesn't track",
			d:       discovery{untracked: []string{"tmp", "acme-prod/new"}, repos: []string{"acme-prod/clone", "acme-staging/old"}},
			filters: "--filter !./acme-prod/clone --filter !./acme-prod/clone/** --filter !./acme-staging/old --filter !./acme-staging/old/**",
		},
		{
			name:    "a work tree spelled in another case",
			d:       discovery{trees: []string{".claude/worktrees/agent"}, typed: strings.ToUpper},
			filters: "--filter !./.claude/worktrees/agent --filter !./.claude/worktrees/agent/**",
		},
		{
			name:    "a checkout that's gone",
			d:       discovery{trees: []string{"wt/fix[1]"}, links: []string{"acme-prod/vendor"}, gone: []string{"wt/fix[1]"}},
			filters: "--filter !./acme-prod/vendor --filter !./acme-prod/vendor/**",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := tt.d
			d.target, d.filters = ".", tt.filters
			d.out = []byte(`[{"type": "unit", "path": "acme-prod/a"}]`)

			got, _, _, err := d.discover(t)

			if want := mustPaths(t, "acme-prod/a"); err != nil || !slices.Equal(unitPaths(got.Units), want) {
				t.Errorf("Discover(.) = %v, %v, want %v, found with %s", unitPaths(got.Units), err, want, tt.filters)
			}
		})
	}
}

// 2.6.9: a unit inside a folder git ignores is left out where git places
// it in another work tree, as a clone's there, or in a checkout git exits
// refusing to read, as a work tree whose repo is gone; every other unit
// there is the repo's, as a stack's generated units are. git is asked
// only of a unit with a .git between it and its ignored folder, and once
// of each other work tree. No filter names an ignored folder, so none
// whose name no filter holds refuses the run.
func TestDiscoverLeavesOutTheUnitsGitPlacesInAnotherWorkTree(t *testing.T) {
	tests := []struct {
		name  string
		flags terragrunt.Flags
		// filters are the first find's arguments after its own.
		filters string
	}{
		{"of the target", terragrunt.Flags{}, ""},
		{"of the changed units, with their dependencies", terragrunt.Flags{Affected: true, WithDeps: true}, "--filter-affected"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := findOf(t, "", []string{
				"acme-prod/a", "tmp/clone/acme-prod/a", "tmp/clone/acme-prod/b", "tmp/local/c", "tmp/gone/d",
				"acme-staging/stack/.terragrunt-stack/b",
			})
			var asked []string
			d := discovery{
				target: ".", flags: tt.flags, filters: tt.filters, out: out, there: out,
				ignored: []string{"tmp", "acme-staging/stack/.terragrunt-stack", "notes (old)"},
				placed:  map[string]string{"tmp/clone": "tmp/clone"},
				refused: []string{"tmp/gone"},
				asked:   &asked,
			}

			got, _, _, err := d.discover(t)

			want := mustPaths(t, "acme-prod/a", "tmp/local/c", "acme-staging/stack/.terragrunt-stack/b")
			if err != nil || !slices.Equal(unitPaths(got.Units), want) {
				t.Errorf("Discover(., %+v) = %v, %v, want %v, the clone's and the unreadable checkout's units left out", tt.flags, unitPaths(got.Units), err, want)
			}
			if wantAsked := []string{"tmp/clone/acme-prod/a", "tmp/gone/d"}; !slices.Equal(asked, wantAsked) {
				t.Errorf("git asked to place %v, want %v alone", asked, wantAsked)
			}
		})
	}
}

// git failing to run as it places a unit inside a folder it ignores fails
// the discovery, as its other answers do.
func TestDiscoverReturnsGitsFailureToPlaceAUnit(t *testing.T) {
	failed := &git.Error{Dir: "tmp/clone", Args: []string{"rev-parse", "--show-toplevel"}, Err: runner.ErrNotFound}
	d := discovery{
		target: ".", out: []byte(`[{"type": "unit", "path": "tmp/clone/a"}]`), ignored: []string{"tmp"},
		placed: map[string]string{"tmp/clone": "tmp/clone"}, topErr: failed,
	}

	_, _, _, err := d.discover(t)

	if _, ok := errors.AsType[*terragrunt.GitError](err); !ok || !errors.Is(err, runner.ErrNotFound) {
		t.Errorf("Discover() error = %v, want git's, as a *GitError", err)
	}
	wantKind(t, err, errkind.KindConfig)
}

// find evaluates the units' config, so a run finds them again under its
// own profile, without generating its stacks again: their dependencies
// are the run's.
func TestRediscoverFindsTheUnitsAgainUnderTheRunsProfile(t *testing.T) {
	d := discovery{
		target:  "acme-prod",
		filters: "--filter ./acme-prod --filter ./acme-prod/**",
		out:     []byte(`[{"type": "unit", "path": "acme-prod/a", "dependencies": ["acme-prod/b"]}, {"type": "unit", "path": "acme-prod/b"}]`),
	}
	c, fake, in := d.client(t)

	got, err := c.Rediscover(t.Context(), terragrunt.RediscoverInput{DiscoverInput: in, Profile: "acme-prod", Found: mustPaths(t, "acme-prod/b", "acme-prod/a")})

	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	if want := []terragrunt.Unit{{Path: a, Dependencies: []unit.Path{b}}, {Path: b}}; err != nil || fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("Rediscover() = %+v, %v, want %+v", got, err, want)
	}
	ran := fake.Ran()
	if want := []string{"PATH=/bin", "AWS_PROFILE=acme-prod"}; len(ran) != 1 || ran[0].String() != findArgs+" "+d.filters || !slices.Equal(ran[0].Env, want) {
		t.Errorf("Rediscover() ran %v, want find alone, with %q", ran, want)
	}
}

// The run's tiers were settled on the units Discover found: units its own
// profile finds otherwise are refused, named.
func TestRediscoverRefusesUnitsOtherThanThoseFound(t *testing.T) {
	d := discovery{
		target:  "acme-prod",
		filters: "--filter ./acme-prod --filter ./acme-prod/**",
		out:     []byte(`[{"type": "unit", "path": "acme-prod/a"}, {"type": "unit", "path": "acme-prod/new"}]`),
	}
	c, _, in := d.client(t)

	_, err := c.Rediscover(t.Context(), terragrunt.RediscoverInput{DiscoverInput: in, Profile: "acme-prod", Found: mustPaths(t, "acme-prod/a", "acme-prod/old")})

	e, ok := errors.AsType[*terragrunt.ChangedUnitsError](err)
	if !ok || !slices.Equal(e.Added, mustPaths(t, "acme-prod/new")) || !slices.Equal(e.Gone, mustPaths(t, "acme-prod/old")) {
		t.Errorf("Rediscover() = %v, want a ChangedUnitsError adding acme-prod/new and losing acme-prod/old", err)
	}
	wantKind(t, err, errkind.KindConfig)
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
		filters: "--filter-affected",
		out:     readSample(t, "find/changed-below-the-top.json"),
		there: []byte(`[{"type": "unit", "path": "live/acme-prod/production/api/eu-west-1/service",
			"dependencies": ["live/acme-prod/production/api/eu-west-1/database", "shared/net"]}]`),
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
		filters: "--filter-affected",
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
				filters = "--filter-affected"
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
	fake.Seed(root, generateArgs, runner.Result{}, runnertest.NotFound("terragrunt"))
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
