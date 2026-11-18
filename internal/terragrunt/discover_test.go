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

// gitRepo is what git says of a repo: its work trees and submodules, by
// their paths from the top of its main work tree, and its default branch.
type gitRepo struct {
	top            string
	trees, modules []string
	err            error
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

func (c gitRepo) Submodules(_ context.Context, dir string) ([]string, error) {
	if dir != c.top {
		return nil, fmt.Errorf("submodules asked of %s, not the top %s", dir, c.top)
	}
	return c.absolute(c.modules), nil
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
	// filters are find's --filter arguments, as one string.
	filters string
	out     []byte
	stderr  []byte
	findErr error
	// trees and modules are the repo's other work trees and its
	// submodules, from the top.
	trees, modules []string
	gitErr         error
	// branch is the repo's default branch as git names it; empty, main.
	branch    string
	branchErr error
	// configs are the folders below the root holding a ConfigFile.
	configs []string
	// absent leaves the target's folder unmade.
	absent bool
	// invalid is what hcl validate says of the units' config, which it
	// refuses where it's set.
	invalid runner.Result
}

// discover runs Discover with Terragrunt answering as d says, in a repo of
// the test's own, and gives the fake that answered and the top of the
// repo's work tree.
func (d discovery) discover(t *testing.T) ([]terragrunt.Unit, *runnertest.Fake, string, error) {
	t.Helper()
	top := t.TempDir()
	root := filepath.Join(top, d.below)
	for _, dir := range d.configs {
		writeEmpty(t, filepath.Join(root, filepath.FromSlash(dir), repo.ConfigFile))
	}
	generateIn := filepath.Join(root, filepath.FromSlash(d.target))
	if !d.absent {
		if err := os.MkdirAll(generateIn, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if d.flags.WithDeps {
		generateIn = root
	}
	fake := runnertest.New()
	fake.Seed(generateIn, generateArgs, runner.Result{}, nil)
	fake.Seed(top, strings.TrimSpace(findArgs+" "+d.filters), runner.Result{Stdout: d.out, Stderr: d.stderr}, d.findErr)
	var invalid error
	if d.invalid.Stdout != nil {
		invalid = runnertest.Exit(1)
	}
	fake.Seed(root, validateArgs+listedFilters(t, d.out, d.below), d.invalid, invalid)
	c := terragrunt.Client{Runner: fake, Git: gitRepo{top: top, trees: d.trees, modules: d.modules, err: d.gitErr, branch: d.branch, branchErr: d.branchErr}}
	got, err := c.Discover(t.Context(), terragrunt.DiscoverInput{
		Repo:   repo.Repo{Root: root, GitTop: top},
		Target: mustPath(t, d.target),
		Flags:  d.flags,
	})
	return got, fake, top, err
}

const validateArgs = "terragrunt hcl validate --no-filters-file --non-interactive --no-color --no-tips"

// listedFilters are the --filter arguments, each after a space, that name
// the units find's out lists from the root, a folder below the top where
// below names one, each once.
func listedFilters(t *testing.T, out []byte, below string) string {
	t.Helper()
	var entries []struct {
		Type string `json:"type"`
		Path string `json:"path"`
	}
	if json.Unmarshal(out, &entries) != nil {
		return "" // a find Discover can't read, which it refuses before validating
	}
	var filters []string
	for _, e := range entries {
		rel, err := filepath.Rel(filepath.FromSlash(below), filepath.FromSlash(e.Path))
		if e.Type != "unit" || err != nil || !filepath.IsLocal(rel) {
			continue
		}
		f := "./" + filepath.ToSlash(rel)
		if rel == "." {
			f = "."
		}
		if !slices.Contains(filters, f) {
			filters = append(filters, f)
		}
	}
	if len(filters) == 0 {
		return ""
	}
	return " --filter " + strings.Join(filters, " --filter ")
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
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("Discover() units = %v, want %v", got, want)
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
	units := unitPaths(got)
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
// units as the flags narrow or widen them (spec 3.2.1, 3.2.3).
func TestDiscoverAsksTerragruntForTheFlagsUnits(t *testing.T) {
	const (
		target   = "--filter ./acme-prod/production --filter ./acme-prod/production/**"
		deps     = "--filter {./acme-prod/production}... --filter {./acme-prod/production/**}..."
		affected = "--filter ./acme-prod/production | [main...HEAD] --filter ./acme-prod/production/** | [main...HEAD]"
		both     = "--filter ./acme-prod/production | [main...HEAD]... --filter ./acme-prod/production/** | [main...HEAD]..."
		below    = "--filter ./live/acme-prod/production --filter ./live/acme-prod/production/**"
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
		{"takes those changed from main", "acme-prod/production", "", terragrunt.Flags{Affected: true}, affected, "acme-prod/production"},
		{"takes those changed with their dependencies", "acme-prod/production", "", terragrunt.Flags{WithDeps: true, Affected: true}, both, "."},
		{"takes the root's changed units", ".", "", terragrunt.Flags{Affected: true}, "--filter [main...HEAD]", "."},
		{"takes a root's units below the top", "acme-prod/production", "live", terragrunt.Flags{}, below, "live/acme-prod/production"},
		{"takes a root below the top whole", ".", "live", terragrunt.Flags{}, "--filter ./live --filter ./live/**", "live"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			listed := `[{"type": "unit", "path": "` + filepath.ToSlash(filepath.Join(tt.below, "acme-prod/production/a")) + `"}]`
			d := discovery{target: tt.target, below: tt.below, flags: tt.flags, filters: tt.filters, out: []byte(listed)}

			_, fake, top, err := d.discover(t)

			want := []string{
				filepath.Join(top, tt.generate) + ": " + generateArgs,
				top + ": " + strings.TrimSpace(findArgs+" "+tt.filters),
				filepath.Join(top, tt.below) + ": " + validateArgs + " --filter ./acme-prod/production/a",
			}
			var ran []string
			for _, cmd := range fake.Ran() {
				ran = append(ran, cmd.Dir+": "+cmd.String())
			}
			if err != nil || !slices.Equal(ran, want) {
				t.Errorf("Discover(%s, %+v) ran %q, %v, want %q", tt.target, tt.flags, ran, err, want)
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

			if err != nil || len(got) != 1 {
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
	}{
		{"one no filter can hold", "a]b", nil, terragrunt.ErrUnfilterable},
		{"one git can't name", "", failed, failed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := discovery{target: "acme-prod", flags: terragrunt.Flags{Affected: true}, branch: tt.branch, branchErr: tt.branchErr}

			_, fake, _, err := d.discover(t)

			if !errors.Is(err, tt.want) || len(fake.Ran()) > 1 {
				t.Errorf("Discover(acme-prod, --affected) = %v, ran %d commands, want %v before find", err, len(fake.Ran()), tt.want)
			}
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
	fake.Seed(root, validateArgs+" --filter ./acme-prod/a", runner.Result{}, nil)
	c := terragrunt.Client{Runner: fake, Git: gitRepo{top: root, branchErr: errors.New("git asked outside a work tree")}}

	got, err := c.Discover(t.Context(), terragrunt.DiscoverInput{
		Repo: repo.Repo{Root: root}, Target: unit.Root(), Flags: terragrunt.Flags{Affected: true}})

	if err != nil || len(got) != 1 {
		t.Errorf("Discover(., --affected) outside git = %v, %v, want acme-prod/a", got, err)
	}
}

// Every other work tree and submodule below the root's folder is left out:
// their units are another checkout's.
func TestDiscoverLeavesOutTheCheckoutsBelowTheRoot(t *testing.T) {
	d := discovery{
		target:  ".",
		trees:   []string{".claude/worktrees/agent", "../elsewhere"},
		modules: []string{"vendor/modules"},
		filters: "--filter !./.claude/worktrees/agent --filter !./.claude/worktrees/agent/** " +
			"--filter !./vendor/modules --filter !./vendor/modules/**",
		out: []byte(`[{"type": "unit", "path": "acme-prod/a"}]`),
	}

	got, _, _, err := d.discover(t)

	if want := mustPaths(t, "acme-prod/a"); err != nil || !slices.Equal(unitPaths(got), want) {
		t.Errorf("Discover() = %v, %v, want %v, the checkouts left out", unitPaths(got), err, want)
	}
}

func TestDiscoverReturnsGitsFailureToListTheCheckouts(t *testing.T) {
	errGit := errors.New("git failed")
	d := discovery{target: ".", gitErr: errGit}

	_, _, _, err := d.discover(t)

	if !errors.Is(err, errGit) {
		t.Errorf("Discover() error = %v, want git's", err)
	}
}

// A root below the top of its git work tree names its units from itself,
// though find names them from the top.
func TestDiscoverNamesUnitsFromTheRootBelowTheTop(t *testing.T) {
	d := discovery{
		target:  "acme-prod/production",
		below:   "live",
		flags:   terragrunt.Flags{Affected: true},
		filters: "--filter ./live/acme-prod/production | [main...HEAD] --filter ./live/acme-prod/production/** | [main...HEAD]",
		out:     readSample(t, "find/changed-below-the-top.json"),
	}

	got, _, _, err := d.discover(t)

	if want := mustPaths(t, "acme-prod/production/api/eu-west-1/service"); err != nil || !slices.Equal(unitPaths(got), want) {
		t.Errorf("Discover() = %v, %v, want %v", unitPaths(got), err, want)
	}
}

// A dependency outside the root is no unit terrace can name, so a unit
// depending on one depends on the rest alone; a unit outside it, as
// --with-deps can take, is refused.
func TestDiscoverKeepsToTheRoot(t *testing.T) {
	t.Run("leaves out a dependency outside it", func(t *testing.T) {
		d := discovery{target: ".", below: "live", filters: "--filter ./live --filter ./live/**", out: []byte(`[
			{"type": "unit", "path": "live/acme-prod/a"},
			{"type": "unit", "path": "live/acme-prod/b", "dependencies": ["live/acme-prod/a", "shared/net", "../elsewhere", "/abs/elsewhere"]}
		]`)}

		got, _, _, err := d.discover(t)

		if want := mustPaths(t, "acme-prod/a"); err != nil || len(got) != 2 || !slices.Equal(got[1].Dependencies, want) {
			t.Errorf("Discover() = %v, %v, want acme-prod/b depending on %v alone", got, err, want)
		}
	})
	t.Run("refuses a unit outside it", func(t *testing.T) {
		d := discovery{
			target: "acme-prod", below: "live", flags: terragrunt.Flags{WithDeps: true},
			filters: "--filter {./live/acme-prod}... --filter {./live/acme-prod/**}...",
			out:     []byte(`[{"type": "unit", "path": "shared/net"}, {"type": "unit", "path": "live/acme-prod/a", "dependencies": ["shared/net"]}]`),
		}

		_, _, _, err := d.discover(t)

		outside, ok := errors.AsType[*terragrunt.OutsideError](err)
		if kind, _ := errkind.Of(err); !ok || outside.Unit != "shared/net" || kind != errkind.KindConfig {
			t.Errorf("Discover() error = %v, kind %q, want an OutsideError of shared/net, kind %q", err, kind, errkind.KindConfig)
		}
	})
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
			if kind, _ := errkind.Of(err); kind != errkind.KindNoUnits {
				t.Errorf("Discover() error kind = %q, want %q", kind, errkind.KindNoUnits)
			}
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

	if got, ok := errors.AsType[*terragrunt.NoUnitsError](err); !ok || got.Target.String() != "acme-prod/gone" || got.Affected || len(fake.Ran()) != 0 {
		t.Errorf("Discover(acme-prod/gone) = %v, ran %v, want a NoUnitsError of it, for no change found, nothing run", err, fake.Ran())
	}
	wantKind(t, err, errkind.KindNoUnits)
}

// A unit whose config Terragrunt can't read is refused before any unit
// runs, with HCL's own diagnostics and Terragrunt's count of them.
func TestDiscoverRefusesUnitsWhoseConfigTerragruntCantRead(t *testing.T) {
	diagnostics, count := readSample(t, "validate/broken.stdout"), readSample(t, "validate/broken.stderr")
	d := discovery{
		target:  "scratch",
		filters: "--filter ./scratch --filter ./scratch/**",
		out:     []byte(`[{"type": "unit", "path": "scratch/ok"}, {"type": "unit", "path": "scratch/broken"}]`),
		invalid: runner.Result{Stdout: diagnostics, Stderr: count},
	}

	got, _, top, err := d.discover(t)

	want := string(diagnostics) + string(count)
	e, ok := errors.AsType[*terragrunt.Error](err)
	if !ok || got != nil || e.Dir != top || e.Said != want {
		t.Errorf("Discover(scratch) = %v, %v, want no units and an error in %s saying %q", got, err, top, want)
	}
	wantKind(t, err, errkind.KindConfig)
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
