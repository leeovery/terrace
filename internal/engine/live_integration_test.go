//go:build integration

package engine_test

import (
	"context"
	"flag"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/cloud/cloudtest"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/engine"
	"github.com/leeovery/terrace/internal/git/gittest"
	"github.com/leeovery/terrace/internal/misetest"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

var update = flag.Bool("update", false, "rewrite testdata's samples from real runs in a demo world")

// Run in a demo world by real Terragrunt and OpenTofu, an apply's units each
// settle as OpenTofu says it's done, and a plan's of no changes as it says
// so: each dependency of the round settles before its dependent's first
// line, which Terragrunt starts only once the dependency is done, so well
// before the round ends.
func TestARealRunSettlesUnitsBeforeTheRoundEnds(t *testing.T) {
	tests := []struct {
		name   string
		mode   string
		verb   config.Verb
		sample string
	}{
		{"an apply with no plan phase", "fresh", config.VerbApply, "apply/staging"},
		{"a plan of no changes", "applied", config.VerbPlan, "plan/staging"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			world, env := demoWorld(t, tt.mode)
			root := filepath.Join(world, "home", "infra")
			c := &capture{}

			run := realRun(t, engine.Engine{Terragrunt: terragrunt.Client{Runner: c, Environ: env}, Logins: cloudtest.New(), Environ: env}, root, tt.verb)

			entries, err := run.Entries()
			if err != nil {
				t.Fatal(err)
			}
			settledFirst(t, entries)
			c.sample(t, run, world, tt.sample)
		})
	}
}

// realRun runs verb over the demo world's staging units at root, in a tier
// that allows applies, to its close, with e, and is the run. A plan offers
// no apply, so asks nothing.
func realRun(t *testing.T, e engine.Engine, root string, verb config.Verb) *record.Run {
	t.Helper()
	store, err := record.Open(record.Config{
		Dir:               t.TempDir(),
		Identity:          repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()},
		Host:              seam.Host{Name: "build-01", Boot: "8b3c6a1e-2f4d-4e5a-9c7b-1d2e3f4a5b6c"},
		LongestPlanExpiry: config.DefaultPlanExpiry,
	})
	if err != nil {
		t.Fatal(err)
	}
	units := stagingUnits()
	ev := seam.RunStarted{
		Verb: verb, Target: path("acme-staging/staging"), By: seam.ByAgent, Tier: "staging",
		Levels: seam.TierLevels{Apply: config.LevelAllow, Destroy: config.LevelHuman}, Count: len(units),
	}
	for _, u := range units {
		ev.Units = append(ev.Units, seam.Unit{Path: u.Path, Name: u.Path.String()})
	}
	spec := engine.Spec{Root: root, Units: units, Policy: config.Policy{Level: config.LevelAllow, Tier: "staging", Expiry: time.Hour}}
	run, lease, err := store.Start(t.Context(), ev, record.Facts{Root: root}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lease.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	if err := e.Run(ctx, run, spec); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	return run
}

// demoWorld builds a world in mode in a folder of the test's own, with a
// home of its own, as demo/README.md says a test builds one, and puts the
// world's tools first on the test's PATH, where the runner finds
// Terragrunt. It's the world's physical path and its environment, as
// world-exec gives it.
func demoWorld(t *testing.T, mode string) (string, []string) {
	t.Helper()
	module := moduleRoot(t)
	data, err := misetest.Data(exec.LookPath("terragrunt"))
	if err != nil {
		t.Fatal(err)
	}
	world, home := gittest.TempDir(t), t.TempDir()
	build := exec.CommandContext(t.Context(), filepath.Join(module, "demo", "world.sh"), mode)
	build.Dir = module
	build.Env = append(build.Environ(),
		"DEMO_WORLD="+world, "DEMO_SKIP_BUILD=1",
		"HOME="+home, "XDG_STATE_HOME="+filepath.Join(home, "state"),
		// mise finds the tools mise.toml pins in its own folder, trusting
		// the module's config and reading none above it.
		"MISE_DATA_DIR="+data, "MISE_TRUSTED_CONFIG_PATHS="+module, "MISE_CEILING_PATHS="+filepath.Dir(module),
	)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("demo/world.sh %s: %v\n%s", mode, err, out)
	}
	out, err := exec.CommandContext(t.Context(), filepath.Join(world, "bin", "world-exec"), "env").Output()
	if err != nil {
		t.Fatalf("world-exec env: %v", err)
	}
	t.Setenv("PATH", filepath.Join(world, "bin")+":/usr/bin:/bin")
	return world, strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test's folder")
		}
		dir = parent
	}
}

// capture runs as runner.Exec does, keeping what a streamed run of
// Terragrunt leaves in its folder as it returns, before the engine reads
// and deletes it: its report, and the JSON of each plan it saved.
type capture struct {
	runner.Exec
	dir    string
	report []byte
	plans  map[string][]byte
	err    error
}

// StreamFile streams as runner.Exec does, then keeps the run's report and
// plans' JSON.
func (c *capture) StreamFile(ctx context.Context, cmd runner.Command, out runner.FileOutput) (runner.Ending, error) {
	ending, err := c.Exec.StreamFile(ctx, cmd, out)
	c.keep(cmd.Args)
	return ending, err
}

// keep keeps the report and plans' JSON of the run of args.
func (c *capture) keep(args []string) {
	report := valueOf(args, "--report-file")
	c.dir = filepath.Dir(report)
	if c.report, c.err = os.ReadFile(report); c.err != nil {
		return
	}
	plans := valueOf(args, "--json-out-dir")
	if plans == "" {
		return
	}
	c.plans = map[string][]byte{}
	c.err = filepath.WalkDir(plans, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.Name() != "tfplan.json" {
			return err
		}
		b, err := os.ReadFile(p)
		c.plans[filepath.Dir(p)] = b
		return err
	})
}

// valueOf is the value args give flag; "" where they give none.
func valueOf(args []string, flag string) string {
	if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

// sample writes, under -update, what the run, in world, kept as name's
// samples: its log, its report, and each unit's plan JSON, named by the
// unit's path from the estate, the world and the run's folder each named as
// the samples name them.
func (c *capture) sample(t *testing.T, run *record.Run, world, name string) {
	t.Helper()
	if !*update {
		return
	}
	if c.err != nil {
		t.Fatal(c.err)
	}
	log, err := os.ReadFile(filepath.Join(run.Dir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	named := strings.NewReplacer(world, sampleWorld, c.dir, sampleRun)
	write := func(file string, data []byte) {
		path := filepath.Join("testdata", filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(named.Replace(string(data))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(name+".log", log)
	write(name+".report.json", c.report)
	plans := terragrunt.PlanDir(c.dir)
	for folder, data := range c.plans {
		u, err := filepath.Rel(plans, folder)
		if err != nil {
			t.Fatal(err)
		}
		write(name+"/"+filepath.ToSlash(u)+".json", data)
	}
}
