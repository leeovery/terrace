package terragrunt_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runner/runnertest"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

const (
	generateArgs = "terragrunt stack generate --no-filters-file --non-interactive --no-color"
	findArgs     = "terragrunt find --no-filters-file --non-interactive --no-color --json --dependencies --dag --exclude"
)

// errAcross is placer's refusal of a unit across the repo's boundaries.
var errAcross = errors.New("across the repo's boundaries")

// placer places a unit's folder by its path from the root, as repo.Finder
// does one inside the repo, refusing those listed in refuse as they're
// listed from where find ran.
type placer struct {
	refuse []string
}

func (p placer) Target(_ context.Context, r repo.Repo, in repo.TargetInput) (unit.Path, error) {
	if slices.Contains(p.refuse, filepath.ToSlash(in.Target)) {
		return unit.Path{}, fmt.Errorf("%s: %w", in.Target, errAcross)
	}
	rel, err := filepath.Rel(r.Root, filepath.Join(in.Cwd, in.Target))
	if err != nil {
		return unit.Path{}, err
	}
	return unit.ParsePath(filepath.ToSlash(rel))
}

// discovery is a discovery of target whose find, run in target's folder
// with filters, answers out.
type discovery struct {
	target  string
	filters string
	out     []byte
	refuse  []string
	stderr  []byte
	findErr error
}

// discover runs Discover for in, with Terragrunt answering as d says, and
// gives the fake that answered.
func (d discovery) discover(t *testing.T, in terragrunt.DiscoverInput) (terragrunt.Discovery, *runnertest.Fake, error) {
	t.Helper()
	in.Repo = repo.Repo{Root: sampleRoot}
	in.Target = mustPath(t, d.target)
	dir := filepath.Join(sampleRoot, filepath.FromSlash(d.target))
	generateIn := dir
	if in.Flags.WithDeps {
		generateIn = sampleRoot
	}
	fake := runnertest.New()
	fake.Seed(generateIn, generateArgs, runner.Result{}, nil)
	find := findArgs
	if d.filters != "" {
		find += " --filter " + d.filters
	}
	fake.Seed(dir, find, runner.Result{Stdout: d.out, Stderr: d.stderr}, d.findErr)
	c := terragrunt.Client{Runner: fake, Boundaries: placer{refuse: d.refuse}}
	got, err := c.Discover(t.Context(), in)
	return got, fake, err
}

func unitPaths(units []terragrunt.Unit) []unit.Path {
	out := make([]unit.Path, len(units))
	for i, u := range units {
		out[i] = u.Path
	}
	return out
}

func TestDiscoverRunsTheUnitsFindListsInItsOrder(t *testing.T) {
	d := discovery{target: "acme-prod/production", out: []byte(`[
		{"type": "unit", "path": "platform/eu-west-1/vpc"},
		{"type": "unit", "path": "api/eu-west-1/database", "dependencies": ["platform/eu-west-1/vpc"]},
		{"type": "unit", "path": "api/eu-west-1/service", "dependencies": ["api/eu-west-1/database"]}
	]`)}

	got, _, err := d.discover(t, terragrunt.DiscoverInput{Verb: config.VerbPlan})

	if err != nil {
		t.Fatalf("Discover() error = %v", err)
	}
	vpc, database, service := mustPath(t, "acme-prod/production/platform/eu-west-1/vpc"),
		mustPath(t, "acme-prod/production/api/eu-west-1/database"), mustPath(t, "acme-prod/production/api/eu-west-1/service")
	want := []terragrunt.Unit{{Path: vpc}, {Path: database, Dependencies: []unit.Path{vpc}}, {Path: service, Dependencies: []unit.Path{database}}}
	if fmt.Sprint(got.Units) != fmt.Sprint(want) {
		t.Errorf("Discover() units = %v, want %v", got.Units, want)
	}
}

// find's sample is of the whole estate, a stack added: the stack is no
// unit, its generated units are, and the unit its exclude block leaves out
// of every command isn't run.
func TestDiscoverReadsTheEstatesFind(t *testing.T) {
	d := discovery{target: ".", out: readSample(t, "find/estate.json")}

	got, _, err := d.discover(t, terragrunt.DiscoverInput{Verb: config.VerbApply})

	if err != nil {
		t.Fatalf("Discover() error = %v", err)
	}
	units := unitPaths(got.Units)
	for _, want := range mustPaths(t, "acme-staging/staging/stack/first", "acme-staging/staging/stack/.terragrunt-stack/second") {
		if !slices.Contains(units, want) {
			t.Errorf("Discover() units = %v, want %s among them", units, want)
		}
	}
	if stack := mustPath(t, "acme-staging/staging/stack"); slices.Contains(units, stack) {
		t.Errorf("Discover() units = %v, want the stack %s left out", units, stack)
	}
	transit := mustPath(t, "acme-shared/shared/network/eu-west-1/transit")
	want := []terragrunt.Excluded{{Unit: transit, Reason: terragrunt.ReasonExcludeBlock, By: transit}}
	if !slices.Equal(got.Excluded, want) || slices.Contains(units, transit) {
		t.Errorf("Discover() excluded %v, running %v, want %v alone excluded", got.Excluded, units, want)
	}
}

func TestDiscoverAsksTerragruntForTheFlagsUnits(t *testing.T) {
	tests := []struct {
		name       string
		flags      terragrunt.Flags
		generateIn string
		filter     string
	}{
		{"takes the target's units", terragrunt.Flags{}, sampleRoot + "/acme-prod/production", ""},
		{"takes their dependencies too", terragrunt.Flags{WithDeps: true}, sampleRoot, "--filter {./**}..."},
		{"takes those changed from main", terragrunt.Flags{Affected: true}, sampleRoot + "/acme-prod/production", "--filter ./** | [main...HEAD]"},
		{"takes those changed with their dependencies", terragrunt.Flags{WithDeps: true, Affected: true}, sampleRoot, "--filter ./** | [main...HEAD]..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := discovery{target: "acme-prod/production", filters: strings.TrimPrefix(tt.filter, "--filter "), out: []byte(`[{"type": "unit", "path": "."}]`)}

			_, fake, err := d.discover(t, terragrunt.DiscoverInput{Verb: config.VerbPlan, Flags: tt.flags})

			if err != nil {
				t.Fatalf("Discover(%+v) error = %v", tt.flags, err)
			}
			want := []string{
				tt.generateIn + ": " + generateArgs,
				sampleRoot + "/acme-prod/production: " + strings.TrimSpace(findArgs+" "+tt.filter),
			}
			var ran []string
			for _, cmd := range fake.Ran() {
				ran = append(ran, cmd.Dir+": "+cmd.String())
			}
			if !slices.Equal(ran, want) {
				t.Errorf("Discover(%+v) ran %q, want %q", tt.flags, ran, want)
			}
		})
	}
}

// excludes is a hand-made find of units whose exclude blocks cover one
// command or another, as the demo world has none of.
const excludes = `[
	{"type": "unit", "path": "a"},
	{"type": "unit", "path": "b", "dependencies": ["a"],
	 "exclude": {"if": true, "actions": ["apply"], "exclude_dependencies": true}},
	{"type": "unit", "path": "c", "exclude": {"if": true, "actions": ["plan"]}},
	{"type": "unit", "path": "d", "exclude": {"if": true, "actions": ["all_except_output"]}},
	{"type": "unit", "path": "e", "exclude": {"if": false, "actions": ["all"]}},
	{"type": "unit", "path": "f", "exclude": {"if": true, "actions": ["destroy"]}},
	{"type": "unit", "path": "g", "dependencies": ["f"],
	 "exclude": {"if": true, "actions": ["all"], "exclude_dependencies": false}}
]`

func TestDiscoverExcludesWhatTheVerbsOwnCommandWould(t *testing.T) {
	tests := []struct {
		verb     config.Verb
		excluded string
	}{
		{config.VerbPlan, "c by c, d by d, g by g"},
		{config.VerbApply, "a by b, b by b, d by d, g by g"},
		{config.VerbDestroy, "d by d, f by f, g by g"},
		{config.VerbOutput, "g by g"},
	}
	for _, tt := range tests {
		t.Run(string(tt.verb), func(t *testing.T) {
			d := discovery{target: ".", out: []byte(excludes)}

			got, _, err := d.discover(t, terragrunt.DiscoverInput{Verb: tt.verb})

			if err != nil {
				t.Fatalf("Discover(%s) error = %v", tt.verb, err)
			}
			var excluded []string
			for _, e := range got.Excluded {
				if e.Reason != terragrunt.ReasonExcludeBlock {
					t.Errorf("Discover(%s) excluded %s for %q, want its exclude block", tt.verb, e.Unit, e.Reason)
				}
				excluded = append(excluded, e.Unit.String()+" by "+e.By.String())
			}
			if s := strings.Join(excluded, ", "); s != tt.excluded {
				t.Errorf("Discover(%s) excluded %s, want %s", tt.verb, s, tt.excluded)
			}
		})
	}
}

func TestDiscoverRefusesAnExcludeBlockThatDoesntSayWhetherItApplies(t *testing.T) {
	d := discovery{target: ".", out: []byte(`[{"type": "unit", "path": "a", "exclude": {"actions": ["all"]}}]`)}

	_, _, err := d.discover(t, terragrunt.DiscoverInput{Verb: config.VerbPlan})

	if !errors.Is(err, terragrunt.ErrUnreadableExclude) {
		t.Errorf("Discover() error = %v, want ErrUnreadableExclude", err)
	}
}

func TestDiscoverRefusesATargetWithNoUnitToRun(t *testing.T) {
	a := mustPath(t, "a")
	tests := []struct {
		name string
		out  string
		want []terragrunt.Excluded
	}{
		{"refuses one holding none", `[]`, nil},
		{"refuses one holding only a stack", `[{"type": "stack", "path": "."}]`, nil},
		{
			"refuses one whose units are all excluded, naming them",
			`[{"type": "unit", "path": "a", "exclude": {"if": true, "actions": ["all"]}}]`,
			[]terragrunt.Excluded{{Unit: a, Reason: terragrunt.ReasonExcludeBlock, By: a}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := discovery{target: ".", out: []byte(tt.out)}

			_, _, err := d.discover(t, terragrunt.DiscoverInput{Verb: config.VerbPlan})

			got, ok := errors.AsType[*terragrunt.NoUnitsError](err)
			if !ok || !got.Target.IsRoot() || !slices.Equal(got.Excluded, tt.want) {
				t.Fatalf("Discover() error = %v, want a NoUnitsError of the root excluding %v", err, tt.want)
			}
			if kind, _ := errkind.Of(err); kind != errkind.KindNoUnits {
				t.Errorf("Discover() error kind = %q, want %q", kind, errkind.KindNoUnits)
			}
		})
	}
}

func TestDiscoverRefusesAUnitAcrossTheReposBoundaries(t *testing.T) {
	d := discovery{
		target: "acme-prod",
		out:    []byte(`[{"type": "unit", "path": "a"}, {"type": "unit", "path": "nested/b"}]`),
		refuse: []string{"nested/b"},
	}

	_, _, err := d.discover(t, terragrunt.DiscoverInput{Verb: config.VerbPlan})

	if !errors.Is(err, errAcross) {
		t.Errorf("Discover() error = %v, want the boundary's refusal", err)
	}
}

// A dependency outside the repo is no unit terrace can name, so a unit
// depending on one depends on the rest alone.
func TestDiscoverLeavesOutADependencyOutsideTheRoot(t *testing.T) {
	d := discovery{target: "acme-prod", out: []byte(`[
		{"type": "unit", "path": "a"},
		{"type": "unit", "path": "b", "dependencies": ["a", "../../elsewhere", "/abs/elsewhere"]}
	]`)}

	got, _, err := d.discover(t, terragrunt.DiscoverInput{Verb: config.VerbPlan})

	if err != nil {
		t.Fatalf("Discover() error = %v", err)
	}
	if want := mustPaths(t, "acme-prod/a"); len(got.Units) != 2 || !slices.Equal(got.Units[1].Dependencies, want) {
		t.Errorf("Discover() units = %v, want acme-prod/b depending on %v alone", got.Units, want)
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

			_, _, err := d.discover(t, terragrunt.DiscoverInput{Verb: config.VerbPlan})

			if !errors.Is(err, terragrunt.ErrUnreadableFind) {
				t.Errorf("Discover() error = %v, want ErrUnreadableFind", err)
			}
		})
	}
}

func TestDiscoverPassesOnWhatTerragruntSaidOfAFailure(t *testing.T) {
	stderr := "ERROR failed to find units\n"
	d := discovery{target: ".", stderr: []byte(stderr), findErr: runnertest.Exit(1)}

	_, _, err := d.discover(t, terragrunt.DiscoverInput{Verb: config.VerbPlan})

	if got, ok := errors.AsType[*terragrunt.Error](err); !ok || got.Dir != sampleRoot || got.Said != stderr {
		t.Errorf("Discover() error = %v, want a *terragrunt.Error in %s saying %q", err, sampleRoot, stderr)
	}
}

func TestDiscoverRefusesWithTerragruntMissing(t *testing.T) {
	fake := runnertest.New()
	fake.Seed(sampleRoot, generateArgs, runner.Result{}, fmt.Errorf("terragrunt: %w", runner.ErrNotFound))
	c := terragrunt.Client{Runner: fake, Boundaries: placer{}}

	_, err := c.Discover(t.Context(), terragrunt.DiscoverInput{Repo: repo.Repo{Root: sampleRoot}, Target: unit.Root(), Verb: config.VerbPlan})

	if !errors.Is(err, terragrunt.ErrNotInstalled) {
		t.Errorf("Discover() error = %v, want ErrNotInstalled", err)
	}
}
