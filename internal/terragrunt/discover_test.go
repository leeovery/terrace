package terragrunt_test

import (
	"context"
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

// checkouts are the git work trees and submodules of a repo, by their
// paths from the top of its main work tree, as git lists them.
type checkouts struct {
	top            string
	trees, modules []string
	err            error
}

func (c checkouts) WorkTrees(_ context.Context, dir string) ([]string, error) {
	if dir != c.top {
		return nil, fmt.Errorf("work trees asked of %s, not the top %s", dir, c.top)
	}
	return c.absolute(append([]string{"."}, c.trees...)), c.err
}

func (c checkouts) Submodules(_ context.Context, dir string) ([]string, error) {
	if dir != c.top {
		return nil, fmt.Errorf("submodules asked of %s, not the top %s", dir, c.top)
	}
	return c.absolute(c.modules), nil
}

func (c checkouts) absolute(rel []string) []string {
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
	// configs are the folders below the root holding a ConfigFile.
	configs []string
}

// discover runs Discover with Terragrunt answering as d says, in a repo of
// the test's own, and gives the fake that answered and the top of the
// repo's work tree.
func (d discovery) discover(t *testing.T) ([]terragrunt.Unit, *runnertest.Fake, string, error) {
	t.Helper()
	top := t.TempDir()
	root := filepath.Join(top, d.below)
	for _, dir := range d.configs {
		config := filepath.Join(root, filepath.FromSlash(dir), repo.ConfigFile)
		if err := os.MkdirAll(filepath.Dir(config), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(config, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	generateIn := filepath.Join(root, filepath.FromSlash(d.target))
	if d.flags.WithDeps {
		generateIn = root
	}
	fake := runnertest.New()
	fake.Seed(generateIn, generateArgs, runner.Result{}, nil)
	fake.Seed(top, strings.TrimSpace(findArgs+" "+d.filters), runner.Result{Stdout: d.out, Stderr: d.stderr}, d.findErr)
	c := terragrunt.Client{Runner: fake, Git: checkouts{top: top, trees: d.trees, modules: d.modules, err: d.gitErr}}
	got, err := c.Discover(t.Context(), terragrunt.DiscoverInput{
		Repo:   repo.Repo{Root: root, GitTop: top},
		Target: mustPath(t, d.target),
		Flags:  d.flags,
	})
	return got, fake, top, err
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
		})
	}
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
}

func TestDiscoverRefusesWithTerragruntMissing(t *testing.T) {
	root := t.TempDir()
	fake := runnertest.New()
	fake.Seed(root, generateArgs, runner.Result{}, fmt.Errorf("terragrunt: %w", runner.ErrNotFound))
	c := terragrunt.Client{Runner: fake, Git: checkouts{top: root}}

	_, err := c.Discover(t.Context(), terragrunt.DiscoverInput{Repo: repo.Repo{Root: root, GitTop: root}, Target: unit.Root()})

	if !errors.Is(err, terragrunt.ErrNotInstalled) {
		t.Errorf("Discover() error = %v, want ErrNotInstalled", err)
	}
}
