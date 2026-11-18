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
	changedArgs  = findArgs + " --filter [main...HEAD]"
)

// errAcross is placer's refusal of a unit across the repo's boundaries.
var errAcross = errors.New("across the repo's boundaries")

// placer places a unit's folder by its path from the root, as repo.Finder
// does one inside the repo, refusing those listed in refuse as they're
// listed.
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

// discovery is a discovery of target in an estate at sampleRoot, or in
// its folder below where below names one, whose finds answer as it says.
type discovery struct {
	target string
	below  string
	// filters are the find's own --filter arguments, as one string.
	filters string
	out     []byte
	// changed is the git filter's find's, for --affected.
	changed []byte
	refuse  []string
	stderr  []byte
	findErr error
}

// discover runs Discover for in, with Terragrunt answering as d says, and
// gives the fake that answered.
func (d discovery) discover(t *testing.T, in terragrunt.DiscoverInput) (terragrunt.Discovery, *runnertest.Fake, error) {
	t.Helper()
	root := filepath.Join(sampleRoot, d.below)
	in.Repo = repo.Repo{Root: root, GitTop: sampleRoot}
	in.Target = mustPath(t, d.target)
	generateIn := filepath.Join(root, filepath.FromSlash(d.target))
	if in.Flags.WithDeps {
		generateIn = root
	}
	fake := runnertest.New()
	fake.Seed(generateIn, generateArgs, runner.Result{}, nil)
	fake.Seed(root, strings.TrimSpace(findArgs+" "+d.filters), runner.Result{Stdout: d.out, Stderr: d.stderr}, d.findErr)
	fake.Seed(root, changedArgs, runner.Result{Stdout: d.changed}, nil)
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
	d := discovery{
		target:  "acme-prod/production",
		filters: "--filter ./acme-prod/production --filter ./acme-prod/production/**",
		out: []byte(`[
			{"type": "unit", "path": "acme-prod/production/platform/eu-west-1/vpc"},
			{"type": "unit", "path": "acme-prod/production/api/eu-west-1/database", "dependencies": ["acme-prod/production/platform/eu-west-1/vpc"]},
			{"type": "unit", "path": "acme-prod/production/api/eu-west-1/service", "dependencies": ["acme-prod/production/api/eu-west-1/database"]}
		]`),
	}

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
	const (
		target = "--filter ./acme-prod/production --filter ./acme-prod/production/**"
		deps   = "--filter {./acme-prod/production}... --filter {./acme-prod/production/**}..."
	)
	tests := []struct {
		name   string
		target string
		flags  terragrunt.Flags
		want   []string
	}{
		{
			"takes the target's units", "acme-prod/production", terragrunt.Flags{},
			[]string{"/acme-prod/production: " + generateArgs, ": " + findArgs + " " + target},
		},
		{
			"takes every unit of the root", ".", terragrunt.Flags{},
			[]string{": " + generateArgs, ": " + findArgs},
		},
		{
			"takes their dependencies too", "acme-prod/production", terragrunt.Flags{WithDeps: true},
			[]string{": " + generateArgs, ": " + findArgs + " " + deps},
		},
		{
			"takes those changed from main", "acme-prod/production", terragrunt.Flags{Affected: true},
			[]string{"/acme-prod/production: " + generateArgs, ": " + findArgs + " " + target, ": " + changedArgs},
		},
		{
			"takes those changed with their dependencies", "acme-prod/production", terragrunt.Flags{WithDeps: true, Affected: true},
			[]string{": " + generateArgs, ": " + findArgs + " " + deps, ": " + changedArgs},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unitAt := `[{"type": "unit", "path": "acme-prod/production/a"}]`
			_, filters, _ := strings.Cut(tt.want[1], findArgs)
			d := discovery{target: tt.target, filters: strings.TrimSpace(filters), out: []byte(unitAt), changed: []byte(unitAt)}

			_, fake, err := d.discover(t, terragrunt.DiscoverInput{Verb: config.VerbPlan, Flags: tt.flags})

			var ran []string
			for _, cmd := range fake.Ran() {
				ran = append(ran, strings.TrimPrefix(cmd.Dir, sampleRoot)+": "+cmd.String())
			}
			if err != nil || !slices.Equal(ran, tt.want) {
				t.Errorf("Discover(%s, %+v) ran %q, %v, want %q from the root %s", tt.target, tt.flags, ran, err, tt.want, sampleRoot)
			}
		})
	}
}

// Terragrunt lists the units changed from main from the top of the git
// work tree, whatever folder find runs in; discovery keeps those under the
// target, with the units they depend on where --with-deps asks. Hand-made
// finds, but for the sample of the changed units below the top.
func TestDiscoverTakesTheTargetsChangedUnits(t *testing.T) {
	tests := []struct {
		name    string
		target  string
		below   string
		flags   terragrunt.Flags
		out     string
		changed string
		want    []string
	}{
		{
			name:   "takes the target's changed units",
			target: "acme-prod",
			flags:  terragrunt.Flags{Affected: true},
			out: `[{"type": "unit", "path": "acme-prod/a"},
				{"type": "unit", "path": "acme-prod/b", "dependencies": ["acme-prod/a"]}]`,
			changed: `[{"type": "unit", "path": "acme-prod/b", "dependencies": ["../../tmp/terragrunt-worktree-HEAD-1/acme-prod/a"]},
				{"type": "unit", "path": "acme-staging/x"}]`,
			want: []string{"acme-prod/b"},
		},
		{
			name:   "takes their dependencies, outside the target too",
			target: "acme-prod/app",
			flags:  terragrunt.Flags{Affected: true, WithDeps: true},
			out: `[{"type": "unit", "path": "acme-shared/net"},
				{"type": "unit", "path": "acme-shared/dns"},
				{"type": "unit", "path": "acme-prod/app/a", "dependencies": ["acme-shared/net"]},
				{"type": "unit", "path": "acme-prod/app/b", "dependencies": ["acme-shared/dns"]}]`,
			changed: `[{"type": "unit", "path": "acme-prod/app/a"}]`,
			want:    []string{"acme-shared/net", "acme-prod/app/a"},
		},
		{
			name:   "leaves out a changed dependency of an unchanged unit",
			target: "acme-prod/app",
			flags:  terragrunt.Flags{Affected: true, WithDeps: true},
			out: `[{"type": "unit", "path": "acme-shared/net"},
				{"type": "unit", "path": "acme-prod/app/a", "dependencies": ["acme-shared/net"]},
				{"type": "unit", "path": "acme-prod/app/b"}]`,
			changed: `[{"type": "unit", "path": "acme-shared/net"}, {"type": "unit", "path": "acme-prod/app/b"}]`,
			want:    []string{"acme-prod/app/b"},
		},
		{
			name:    "reads them from the top of the git work tree, the estate below it",
			target:  "acme-prod/production",
			below:   "live",
			flags:   terragrunt.Flags{Affected: true},
			out:     `[{"type": "unit", "path": "acme-prod/production/api/eu-west-1/database"}, {"type": "unit", "path": "acme-prod/production/api/eu-west-1/service"}]`,
			changed: string(readSample(t, "find/changed-below-the-top.json")),
			want:    []string{"acme-prod/production/api/eu-west-1/service"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paths := []string{"./" + tt.target, "./" + tt.target + "/**"}
			if tt.flags.WithDeps {
				paths = []string{"{./" + tt.target + "}...", "{./" + tt.target + "/**}..."}
			}
			d := discovery{
				target: tt.target, below: tt.below, filters: "--filter " + strings.Join(paths, " --filter "),
				out: []byte(tt.out), changed: []byte(tt.changed),
			}

			got, _, err := d.discover(t, terragrunt.DiscoverInput{Verb: config.VerbPlan, Flags: tt.flags})

			if want := mustPaths(t, tt.want...); err != nil || !slices.Equal(unitPaths(got.Units), want) {
				t.Errorf("Discover(%s, %+v) = %v, %v, want %v", tt.target, tt.flags, unitPaths(got.Units), err, want)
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
		target:  "acme-prod",
		filters: "--filter ./acme-prod --filter ./acme-prod/**",
		out:     []byte(`[{"type": "unit", "path": "acme-prod/a"}, {"type": "unit", "path": "acme-prod/nested/b"}]`),
		refuse:  []string{"acme-prod/nested/b"},
	}

	_, _, err := d.discover(t, terragrunt.DiscoverInput{Verb: config.VerbPlan})

	if !errors.Is(err, errAcross) {
		t.Errorf("Discover() error = %v, want the boundary's refusal", err)
	}
}

// A dependency outside the repo is no unit terrace can name, so a unit
// depending on one depends on the rest alone.
func TestDiscoverLeavesOutADependencyOutsideTheRoot(t *testing.T) {
	d := discovery{target: ".", out: []byte(`[
		{"type": "unit", "path": "acme-prod/a"},
		{"type": "unit", "path": "acme-prod/b", "dependencies": ["acme-prod/a", "../elsewhere", "/abs/elsewhere"]}
	]`)}

	got, _, err := d.discover(t, terragrunt.DiscoverInput{Verb: config.VerbPlan})

	if err != nil {
		t.Fatalf("Discover() error = %v", err)
	}
	if want := mustPaths(t, "acme-prod/a"); len(got.Units) != 2 || !slices.Equal(got.Units[1].Dependencies, want) {
		t.Errorf("Discover() units = %v, want acme-prod/b depending on %v alone", got.Units, want)
	}
}

func TestDiscoverRefusesATargetNoFilterNamesAlone(t *testing.T) {
	fake := runnertest.New()
	fake.Seed(sampleRoot+"/a/b*", generateArgs, runner.Result{}, nil)
	c := terragrunt.Client{Runner: fake, Boundaries: placer{}}

	_, err := c.Discover(t.Context(), terragrunt.DiscoverInput{Repo: repo.Repo{Root: sampleRoot}, Target: mustPath(t, "a/b*"), Verb: config.VerbPlan})

	if !errors.Is(err, terragrunt.ErrUnfilterable) {
		t.Errorf("Discover(a/b*) error = %v, want ErrUnfilterable", err)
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
