package cli_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/claudecode"
	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/cloud/cloudtest"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/unit"
)

// zone is the tests' local zone, an hour east of UTC, so every time shows
// its offset.
var zone = time.FixedZone("CET", 60*60)

var (
	epoch    = time.Date(2026, 11, 17, 13, 0, 0, 0, time.UTC)
	here     = seam.Host{Name: "build-01", Boot: "8b3c6a1e-2f4d-4e5a-9c7b-1d2e3f4a5b6c"}
	vpc      = path("acme-prod/production/platform/vpc")
	database = path("acme-prod/production/api/database")
	q1       = seam.Question{Round: 1, Seq: 1}
)

// root is the world's repo's root.
const root = "/srv/infra"

// world is a repo's records in a state folder of the test's own, on a
// clock the test moves, giving codes in order, and a launcher that starts
// runs in them, as the commands see them from cwd, the repo's root unless
// a test moves it.
type world struct {
	t         *testing.T
	clock     *clock
	store     *record.Store
	launcher  *launcher
	process   *process
	lists     *fakeLists
	terminals cli.Terminals
	cwd       string
	// root is the repo's root as the commands find it, the world's own
	// root unless a test gives it a folder on disk.
	root string
	// claude are the person's and the machine's settings files, in a
	// folder of the test's own.
	claude claudecode.Machine
	// gitTop is the top of the git work tree the repo is in, empty for
	// none; and mainTop its main checkout, gitTop itself where empty.
	gitTop, mainTop string
	// unconfigured is whether the root holds no terrace.hcl.
	unconfigured bool
	// git answers which files differ between commits.
	git *fakeGit
	// stdin is what the commands read from stdin, and in, where set, what
	// they read in its place.
	stdin string
	in    io.Reader
	// cloud holds the AWS config's profiles.
	cloud *cloudtest.Fake
	// terminated is Deps.Terminated, and quit Deps.Quit; nil, none.
	terminated func(context.Context) (context.Context, context.CancelFunc)
	quit       func(context.Context) (context.Context, context.CancelFunc)
	// screen is Deps.Screen; nil, stdout is no terminal.
	screen cli.Screen
	// env is the environment Deps.Getenv reads.
	env map[string]string
	// now is Deps.Now, where it's set, as a bubble's clock moves; the
	// world's clock otherwise.
	now func() time.Time
	// prompts is Deps.Prompts; nil, none.
	prompts *prompter
}

func (w *world) getenv(name string) string { return w.env[name] }

// nowIn is the time now in the world's zone: as now gives it, where it's
// set, and else as the world's clock.
func (w *world) nowIn() time.Time {
	if w.now != nil {
		return w.now().In(zone)
	}
	return w.clock.Now().In(zone)
}

func newWorld(t *testing.T) *world {
	t.Helper()
	clk := &clock{now: epoch}
	codes := &codes{left: []seam.Code{"k7f2", "b6m3", "u3k9", "h3w8", "n5v9"}}
	s, err := record.Open(record.Config{
		Dir: t.TempDir(), Identity: repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()},
		Now: clk.Now, NewCode: codes.next, Host: here, LongestPlanExpiry: config.DefaultPlanExpiry,
	})
	if err != nil {
		t.Fatal(err)
	}
	machine := t.TempDir()
	w := &world{
		t: t, clock: clk, store: s, process: &process{}, lists: &fakeLists{}, cwd: root, root: root, cloud: cloudtest.New(), git: &fakeGit{},
		claude: claudecode.Machine{User: filepath.Join(machine, "settings.json"), Managed: filepath.Join(machine, "managed-settings.json")},
	}
	w.launcher = &launcher{w: w}
	return w
}

// Open opens the world's records, from cwd.
func (w *world) Open(ctx context.Context, cwd string) (runs.Repo, error) {
	r, err := w.Locate(ctx, cwd)
	r.Store = w.store
	return r, err
}

// Locate is the world's repo, from cwd.
func (w *world) Locate(_ context.Context, cwd string) (runs.Repo, error) {
	main := w.mainTop
	if main == "" {
		main = w.gitTop
	}
	return runs.Repo{Root: w.root, Cwd: cwd, GitTop: w.gitTop, MainWorktree: main, Configured: !w.unconfigured}, nil
}

// fakeGit answers the hook's questions from what it's given: the files
// each names, by its question, as "diff HEAD..main"; the names that are
// commits; the paths git tracks; and the branches a pull onto rebases. It
// fails every question where err is set, and keeps each it's asked, with
// the folder it's asked in.
type fakeGit struct {
	named   map[string][]string
	commits map[string]bool
	tracked map[string]bool
	rebases map[string]bool
	err     error
	asked   []string
}

func (g *fakeGit) answer(dir, question string) ([]string, error) {
	g.asked = append(g.asked, dir+": "+question)
	return g.named[question], g.err
}

func (g *fakeGit) Differs(_ context.Context, dir, rng string, _ []string) ([]string, error) {
	return g.answer(dir, "diff "+rng)
}

func (g *fakeGit) Changed(_ context.Context, dir, rev string, _ []string) ([]string, error) {
	return g.answer(dir, "changed "+rev)
}

func (g *fakeGit) Unstaged(_ context.Context, dir string, _ []string) ([]string, error) {
	return g.answer(dir, "unstaged")
}

func (g *fakeGit) Rebases(_ context.Context, dir, rev string) (bool, error) {
	_, err := g.answer(dir, "rebases "+rev)
	return g.rebases[rev], err
}

func (g *fakeGit) Untracked(_ context.Context, dir string, _ []string) ([]string, error) {
	return g.answer(dir, "untracked")
}

func (g *fakeGit) Others(_ context.Context, dir string, _ []string) ([]string, error) {
	return g.answer(dir, "others")
}

func (g *fakeGit) Tree(_ context.Context, dir, rev string, _ []string) ([]string, error) {
	return g.answer(dir, "tree "+rev)
}

func (g *fakeGit) IsCommit(_ context.Context, dir, rev string) (bool, error) {
	_, err := g.answer(dir, "commit "+rev)
	return g.commits[rev], err
}

func (g *fakeGit) Tracks(_ context.Context, dir, spec string) (bool, error) {
	_, err := g.answer(dir, "tracks "+spec)
	return g.tracked[spec], err
}

func (g *fakeGit) Applies(_ context.Context, dir, patch string) ([]string, error) {
	return g.answer(dir, "applies "+patch)
}

func (w *world) deps() cli.Deps {
	var prompts cloud.Prompter
	if w.prompts != nil {
		prompts = w.prompts
	}
	return cli.Deps{
		Version:    "1.2.3",
		Launcher:   w.launcher,
		Records:    w,
		Process:    w.process,
		Lists:      w.lists,
		Getwd:      func() (string, error) { return w.cwd, nil },
		Claude:     w.claude,
		Git:        w.git,
		Now:        w.nowIn,
		Terminals:  w.terminals,
		Profiles:   w.cloud,
		SignIns:    w.cloud,
		Prompts:    prompts,
		Terminated: w.terminated,
		Quit:       w.quit,
		Screen:     w.screen,
		Getenv:     w.getenv,
	}
}

// terrace runs terrace's command line args in the world.
func (w *world) terrace(args ...string) (code int, stdout, stderr string) {
	w.t.Helper()
	var out, errOut bytes.Buffer
	root := cli.NewRootCommand(w.deps())
	var in io.Reader = strings.NewReader(w.stdin)
	if w.in != nil {
		in = w.in
	}
	root.SetIn(in)
	root.SetOut(&out)
	root.SetErr(&errOut)
	code = cli.Execute(w.t.Context(), root, args, cli.Shower{Stderr: &errOut, Zone: zone, Profiles: w.cloud})
	return code, out.String(), errOut.String()
}

// start starts a run of ev in the world's records, its lease held until
// the test ends, as its process would hold it, then records events.
func (w *world) start(ev seam.RunStarted, events ...seam.Event) *record.Run {
	w.t.Helper()
	return w.startIn(w.t.Context(), ev, events...)
}

func (w *world) startIn(ctx context.Context, ev seam.RunStarted, events ...seam.Event) *record.Run {
	w.t.Helper()
	run, lease, err := w.store.Start(ctx, ev, record.Facts{Root: root}, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = lease.Close() })
	w.appendIn(ctx, run, events...)
	return run
}

func (w *world) append(run *record.Run, events ...seam.Event) {
	w.t.Helper()
	w.appendIn(w.t.Context(), run, events...)
}

func (w *world) appendIn(ctx context.Context, run *record.Run, events ...seam.Event) {
	w.t.Helper()
	for _, ev := range events {
		if _, _, err := run.Append(ctx, ev); err != nil {
			w.t.Fatalf("Append(%s) error = %v", ev.Type(), err)
		}
	}
}

// waiting is an apply of vpc and database waiting at its first question for
// need, as awaiting has it.
func (w *world) waiting(need seam.Need) *record.Run {
	w.t.Helper()
	run := w.start(started(config.VerbApply))
	w.awaiting(run, need)
	return run
}

// awaiting brings run, an apply of vpc and database, to wait at its first
// question for need, its summary read from the plan package's sensitive
// fixture for both units, their masked plan JSON kept.
func (w *world) awaiting(run *record.Run, need seam.Need) {
	w.t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "plan", "testdata", "tofu", "sensitive.json"))
	if err != nil {
		w.t.Fatal(err)
	}
	sum := seam.Summary{Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: epoch.Add(time.Hour), Needs: need}
	for _, u := range []unit.Path{vpc, database} {
		read, err := plan.Read(u, data, plan.DataHolding{Added: []string{"terraform_data"}})
		if err != nil {
			w.t.Fatal(err)
		}
		if err := run.SavePlanJSON(1, u, read.Masked); err != nil {
			w.t.Fatal(err)
		}
		sum.Units = append(sum.Units, seam.UnitChanges{Unit: u, Changes: read.Changes, Outputs: read.Outputs})
		sum.Applies = append(sum.Applies, u)
		sum.Flags = append(sum.Flags, read.Flags...)
	}
	seam.SortFlags(sum.Flags)
	w.append(run, sum, seam.ApprovalWaiting{Round: 1, Needs: need, ExpiresAt: epoch.Add(time.Hour)})
}

// alongside runs f beside the test, which waits for it at its cleanup: a
// bubble runs its cleanups before it waits for its goroutines, so a write
// of f's the command didn't wait for would race the removal of the world's
// folders.
func alongside(t *testing.T, f func()) {
	t.Helper()
	var wg sync.WaitGroup
	wg.Go(f)
	t.Cleanup(wg.Wait)
}

// started is a run of verb on acme-prod/production over vpc and database,
// in a tier where apply and destroy need a person.
func started(verb config.Verb) seam.RunStarted {
	return seam.RunStarted{
		Verb: verb, Target: path("acme-prod/production"), By: seam.ByAgent, Tier: "production",
		Levels: seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelNever},
		Units:  []seam.Unit{{Path: vpc, Name: "platform/vpc"}, {Path: database, Name: "api/database"}},
		Count:  2,
	}
}

// launcher starts each run it's asked for in its world's records, with
// the command's verb, target, flags and starter, then records then, as its
// process would; or refuses it with err; or, where failed is set, fails it
// with failed's error once recorded.
type launcher struct {
	w      *world
	err    error
	failed func(record.RunState) error
	then   []seam.Event
	asked  []start.Input
	// handedOn is, at each launch, whether the terminal's keys and Ctrl-Z
	// were each given back by what took them before, to the start's own
	// display, which holds them.
	handedOn []bool
	// launched is called at each launch, where it's set.
	launched func()
	// checks are the start's checks, before its run is made, where it's
	// set: what they tell as they go, the time they take, and their
	// refusal, if any.
	checks func(ctx context.Context, tell progress.Tell) error
}

func (l *launcher) Launch(ctx context.Context, in start.Input) (record.RunState, error) {
	l.asked = append(l.asked, in)
	if l.launched != nil {
		l.launched()
	}
	if s, ok := l.w.screen.(*screen); ok {
		l.handedOn = append(l.handedOn, s.handedOn())
	}
	if l.checks != nil {
		if err := l.checks(ctx, in.Tell); err != nil {
			return record.RunState{}, err
		}
	}
	if l.err != nil {
		return record.RunState{}, l.err
	}
	if l.failed != nil {
		st, err := l.w.startIn(ctx, started(in.Verb)).State(ctx)
		if err != nil {
			l.w.t.Fatal(err)
		}
		return st, l.failed(st)
	}
	target := in.Target
	if filepath.IsAbs(target) {
		rel, err := filepath.Rel(l.w.root, target)
		if err != nil {
			l.w.t.Fatal(err)
		}
		target = rel
	}
	ev := started(in.Verb)
	ev.Target, ev.Flags, ev.By = path(target), in.Flags, in.By
	run := l.w.startIn(ctx, ev)
	l.w.appendIn(ctx, run, l.then...)
	return run.State(ctx)
}

// process records the openings it's asked to run.
type process struct {
	asked []launch.Opening
}

func (p *process) Run(_ context.Context, o launch.Opening, _ uintptr) error {
	p.asked = append(p.asked, o)
	return nil
}

// clock is a clock the test moves on by hand.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

// codes gives the codes it holds, in order.
type codes struct {
	mu   sync.Mutex
	left []seam.Code
}

func (c *codes) next() (seam.Code, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	code := c.left[0]
	c.left = c.left[1:]
	return code, nil
}

// golden checks got against testdata/name, writing it there with -update
// (frametest.Updating).
func golden(t *testing.T, name, got string) {
	t.Helper()
	file := filepath.Join("testdata", name)
	if frametest.Updating() {
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s =\n%s\nwant\n%s", name, got, want)
	}
}

func path(s string) unit.Path {
	p, err := unit.ParsePath(s)
	if err != nil {
		panic(err)
	}
	return p
}
