//go:build integration

package terragrunt_test

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/git/gittest"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/terragrunt"
)

var update = flag.Bool("update", false, "rewrite testdata's samples from real Terragrunt runs in a demo world")

// demo is a demo world built for one test, as demo/README.md says a test
// builds one.
type demo struct {
	// world is the world's physical path, and root its estate's.
	world, root string
	// env is the world's environment, as world-exec gives it.
	env []string
}

// newDemo builds a world in mode in a folder of the test's own, with a
// home and a state folder of the test's own, and puts the world's tools
// first on the test's PATH, where terrace finds Terragrunt.
func newDemo(t *testing.T, mode string) demo {
	t.Helper()
	module := moduleRoot(t)
	data := miseData(t)
	world := gittest.TempDir(t)
	home := t.TempDir()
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
	return demo{world: world, root: filepath.Join(world, "home", "infra"), env: strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")}
}

// miseData is mise's own folder, which the terragrunt on the PATH is a
// shim in. A PATH whose terragrunt isn't mise's skips the test: the world
// takes its tools from mise.
func miseData(t *testing.T) string {
	t.Helper()
	shim, err := exec.LookPath("terragrunt")
	if err != nil || filepath.Base(filepath.Dir(shim)) != "shims" {
		t.Skipf("no mise shim for terragrunt on the PATH (%s, %v): the demo world takes its tools from mise", shim, err)
	}
	return filepath.Dir(filepath.Dir(shim))
}

// client is a Client running real Terragrunt in d, with switches set.
func (d demo) client(switches ...string) terragrunt.Client {
	env := append(append([]string{}, d.env...), switches...)
	return terragrunt.Client{
		Runner:  &recording{},
		Environ: env,
		Git:     git.Client{Runner: runner.Exec{}, Environ: env},
	}
}

// repo is the world's estate as terrace finds it.
func (d demo) repo(t *testing.T) repo.Repo {
	t.Helper()
	r, err := repo.Finder{Git: git.Client{Runner: runner.Exec{}, Environ: d.env}, Stop: d.world}.Find(t.Context(), d.root)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// discover is the units under in's target in d.
func (d demo) discover(t *testing.T, c terragrunt.Client, in terragrunt.DiscoverInput) []terragrunt.Unit {
	t.Helper()
	in.Repo = d.repo(t)
	got, err := c.Discover(t.Context(), in)
	if err != nil {
		t.Fatalf("Discover(%s) error = %v", in.Target, err)
	}
	return got.Units
}

// recording runs as runner.Exec does, keeping each whole run's output by
// its arguments, and the output of the last run it streamed through a
// pipe, for samples, and the error of the last run it streamed.
type recording struct {
	runner.Exec
	mu       sync.Mutex
	outs     map[string]runner.Result
	piped    []byte
	streamed error
}

// Stream streams as runner.Exec does, keeping what it hands out.Stdout,
// which takes both streams, as Terragrunt's runs give it.
func (r *recording) Stream(ctx context.Context, cmd runner.Command, out runner.Output) (runner.Ending, error) {
	var piped bytes.Buffer
	both := io.MultiWriter(out.Stdout, &piped)
	out.Stdout, out.Stderr = both, both
	ending, err := r.Exec.Stream(ctx, cmd, out)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.piped, r.streamed = piped.Bytes(), err
	return ending, err
}

func (r *recording) StreamFile(ctx context.Context, cmd runner.Command, out runner.FileOutput) (runner.Ending, error) {
	ending, err := r.Exec.StreamFile(ctx, cmd, out)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.streamed = err
	return ending, err
}

// streamedOutput is what the last run it streamed through a pipe wrote.
func (r *recording) streamedOutput() []byte {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.piped
}

// exited is the status the last run it streamed exited with: 0 for none,
// -1 where a signal ended it.
func (r *recording) exited(t *testing.T) int {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.streamed == nil {
		return 0
	}
	exit, ok := errors.AsType[*runner.ExitError](r.streamed)
	if !ok {
		t.Fatalf("the last run streamed = %v, no exit status", r.streamed)
	}
	return exit.Code
}

func (r *recording) Run(ctx context.Context, cmd runner.Command) (runner.Result, error) {
	res, err := r.Exec.Run(ctx, cmd)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.outs == nil {
		r.outs = map[string]runner.Result{}
	}
	r.outs[strings.Join(cmd.Args, " ")] = res
	return res, err
}

func (r *recording) output(t *testing.T, args ...string) runner.Result {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	res, ok := r.outs[strings.Join(args, " ")]
	if !ok {
		t.Fatalf("no run of terragrunt %s recorded", strings.Join(args, " "))
	}
	return res
}

// outputBefore is the output of the one run whose arguments are args, then
// --filter arguments alone, as a find that leaves the folders git ignores
// out has.
func (r *recording) outputBefore(t *testing.T, args ...string) runner.Result {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	prefix := strings.Join(args, " ")
	var found []runner.Result
	for line, res := range r.outs {
		rest, ok := strings.CutPrefix(line, prefix)
		if ok && (rest == "" || strings.HasPrefix(rest, " --filter ")) {
			found = append(found, res)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d runs of terragrunt %s, then filters alone, recorded, want one", len(found), prefix)
	}
	return found[0]
}

// sample writes data to testdata/name under -update, naming the world by
// sampleWorld and each of the test's folders in swaps, given as pairs of
// the folder and its sample's name, by the sample's.
func (d demo) sample(t *testing.T, name string, data []byte, swaps ...string) {
	t.Helper()
	if !*update {
		return
	}
	named := strings.NewReplacer(append([]string{d.world, sampleWorld}, swaps...)...).Replace(string(data))
	path := filepath.Join("testdata", filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(named), 0o644); err != nil {
		t.Fatal(err)
	}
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

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
