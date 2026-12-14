//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"flag"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/git/gittest"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/machine"
	"github.com/leeovery/terrace/internal/misetest"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
)

// The end-to-end tests run terrace built with the demo tags, as the agent
// runs it, with no terminal, in copies of demo worlds (demo/README.md):
// real Terragrunt and OpenTofu from mise, the demo cloud, and a home, a
// state folder and git's config of each world's own. Answers a person
// gives are written to the record directly (13.2.4).

const (
	stagingVPC   = "acme-staging/staging/platform/eu-west-1/vpc"
	prodVPC      = "acme-prod/production/platform/eu-west-1/vpc"
	prodAPI      = "acme-prod/production/api"
	prodDatabase = "acme-prod/production/api/eu-west-1/database"
)

var update = flag.Bool("update", false, "write testdata/e2e's goldens from what terrace prints")

// built holds what the tests build once, by name: terrace, and a world per
// mode, each built by the first test that needs it.
var built sync.Map

// once is what build gives, built by the first test to ask for name.
func once(t *testing.T, name string, build func(ctx context.Context) (string, error)) string {
	t.Helper()
	f, _ := built.LoadOrStore(name, sync.OnceValues(func() (string, error) { return build(t.Context()) }))
	v, err := f.(func() (string, error))()
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// buildTerrace builds terrace with the demo tags, under the tests' home,
// which goes once they end.
func buildTerrace(ctx context.Context) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	bin := filepath.Join(home, "e2e-bin", "terrace")
	if out, err := exec.CommandContext(ctx, "go", "build", "-tags", "demo", "-o", bin, ".").CombinedOutput(); err != nil {
		return "", errors.New("go build -tags demo: " + err.Error() + "\n" + string(out))
	}
	return bin, nil
}

// world is a copy of a demo world, of the test's own.
type world struct {
	t *testing.T
	// dir is the world's physical path, and root its estate's.
	dir, root string
	// env is the world's environment, as world-exec gives it.
	env []string
	// switches are the TERRACE_DEMO_* switches terrace runs with.
	switches []string
	// cwd is the folder terrace runs in, from the estate's root: the root
	// itself where it's empty.
	cwd string
}

// newWorld copies a demo world built in mode, fresh or applied, with
// terrace in its bin.
func newWorld(t *testing.T, mode string) *world {
	t.Helper()
	data := miseData(t)
	bin := once(t, "terrace", buildTerrace)
	master := once(t, "world "+mode, func(ctx context.Context) (string, error) { return buildWorld(ctx, data, mode, bin) })
	dir := filepath.Join(gittest.TempDir(t), "world")
	if out, err := exec.CommandContext(t.Context(), "cp", "-R", master, dir).CombinedOutput(); err != nil {
		t.Fatalf("copy the %s world: %v\n%s", mode, err, out)
	}
	t.Cleanup(func() { stopRuns(t, dir) })
	out, err := exec.CommandContext(t.Context(), filepath.Join(dir, "bin", "world-exec"), "env").Output()
	if err != nil {
		t.Fatalf("world-exec env: %v", err)
	}
	return &world{
		t: t, dir: dir, root: filepath.Join(dir, "home", "infra"),
		env: strings.Split(strings.TrimSuffix(string(out), "\n"), "\n"),
	}
}

// buildWorld builds a world in mode, with terrace's bin in its own, in a
// folder under the tests' home.
func buildWorld(ctx context.Context, miseData, mode, bin string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	module, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		return "", err
	}
	base, err := os.MkdirTemp(home, "world-")
	if err != nil {
		return "", err
	}
	if base, err = repo.Physical(base); err != nil {
		return "", err
	}
	dir, builder := filepath.Join(base, mode), filepath.Join(base, "builder")
	if err := os.Mkdir(builder, 0o700); err != nil {
		return "", err
	}
	build := exec.CommandContext(ctx, filepath.Join(module, "demo", "world.sh"), mode)
	build.Dir = module
	build.Env = append(os.Environ(),
		"DEMO_WORLD="+dir, "DEMO_SKIP_BUILD=1",
		"HOME="+builder, "XDG_STATE_HOME="+filepath.Join(builder, "state"),
		"MISE_DATA_DIR="+miseData, "MISE_TRUSTED_CONFIG_PATHS="+module, "MISE_CEILING_PATHS="+filepath.Dir(module),
	)
	if out, err := build.CombinedOutput(); err != nil {
		return "", errors.New("demo/world.sh " + mode + ": " + err.Error() + "\n" + string(out))
	}
	if out, err := exec.CommandContext(ctx, "cp", bin, filepath.Join(dir, "bin", "terrace")).CombinedOutput(); err != nil {
		return "", errors.New("copy terrace into the world: " + err.Error() + "\n" + string(out))
	}
	return dir, nil
}

// stopRuns kills every process still going that names the world at dir,
// and the process group of each that leads one, and waits for them to go,
// so none writes to the world as it's deleted: a run's process, and
// Terragrunt, which runs in a process group of its own, its tools with it.
func stopRuns(t *testing.T, dir string) {
	t.Helper()
	for range 50 {
		out, _ := exec.Command("pgrep", "-f", regexp.QuoteMeta(dir)).Output() //nolint:noctx // the test's context has ended
		pids := strings.Fields(string(out))
		if len(pids) == 0 {
			return
		}
		for _, p := range pids {
			if pid, err := strconv.Atoi(p); err == nil && syscall.Kill(-pid, syscall.SIGKILL) != nil {
				_ = syscall.Kill(pid, syscall.SIGKILL) // one gone already is what's wanted
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Errorf("processes in %s outlived the test", dir)
}

// miseData is mise's own folder, which the terragrunt on the PATH is a
// shim in, failing the test where it isn't: the world takes its tools from
// mise.
func miseData(t *testing.T) string {
	t.Helper()
	data, err := misetest.Data(exec.LookPath("terragrunt"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// terrace runs terrace's command line args in the world's estate, in cwd,
// as the agent, and is its exit status and stdout, its stderr in the log.
func (w *world) terrace(args ...string) (int, string) {
	w.t.Helper()
	return w.ran(w.invoke(args...))
}

// invoked is what a run of terrace's command line gave: its arguments,
// exit status, stdout and stderr, and the error of one that couldn't be
// run.
type invoked struct {
	args           []string
	code           int
	stdout, stderr string
	err            error
}

// invoke runs terrace's command line args as terrace does, but for a run
// that can't be run, which is its error. It touches nothing of the test's
// but its context, so it runs off the test's goroutine.
func (w *world) invoke(args ...string) invoked { return w.invokeOn("", args...) }

// invokeOn runs terrace's command line args as invoke does, stdin on its
// stdin, where it isn't empty.
func (w *world) invokeOn(stdin string, args ...string) invoked {
	command := append([]string{"terrace"}, args...)
	if w.cwd != "" {
		command = append([]string{"/bin/sh", "-c", `cd "$1" && shift && exec "$@"`, "sh", w.cwd}, command...)
	}
	cmd := exec.CommandContext(w.t.Context(), filepath.Join(w.dir, "bin", "world-exec"), command...)
	cmd.Env = append([]string{"PATH=/usr/bin:/bin"}, w.switches...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	got := invoked{args: args}
	err := cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		got.code = exit.ExitCode()
	} else {
		got.err = err
	}
	got.stdout, got.stderr = stdout.String(), stderr.String()
	return got
}

// background runs terrace's command line args off the test's goroutine,
// and gives what the run gave once it's done.
func (w *world) background(args ...string) <-chan invoked {
	done := make(chan invoked, 1)
	go func() { done <- w.invoke(args...) }()
	return done
}

// ran is got's exit status and stdout, its stderr in the log, failing the
// test where terrace couldn't be run.
func (w *world) ran(got invoked) (int, string) {
	w.t.Helper()
	if got.err != nil {
		w.t.Fatalf("terrace %q: %v", got.args, got.err)
	}
	if got.stderr != "" {
		w.t.Logf("terrace %q stderr:\n%s", got.args, got.stderr)
	}
	return got.code, got.stdout
}

// runJSON is a run as --json gives it, as far as the tests read it, and
// the document it was read from.
type runJSON struct {
	Code         seam.Code  `json:"code"`
	Verb         string     `json:"verb"`
	Target       string     `json:"target"`
	State        seam.State `json:"state"`
	Needs        seam.Need  `json:"needs"`
	By           seam.By    `json:"by"`
	Round        int        `json:"round"`
	Watch        string     `json:"watch"`
	StoppedWhile seam.State `json:"stopped_while"`
	Next         []struct {
		Lead    string `json:"lead"`
		Command string `json:"command"`
	} `json:"next"`
	Notes []struct {
		Text string `json:"text"`
	} `json:"notes"`
	Summary *struct {
		Round  int         `json:"round"`
		Totals seam.Totals `json:"totals"`
		Flags  []flagJSON  `json:"flags"`
		Units  []struct {
			Unit string `json:"unit"`
		} `json:"units"`
		NotPlanned []notPlannedJSON `json:"not_planned"`
		Notes      []struct {
			Text string `json:"text"`
		} `json:"notes"`
	} `json:"summary"`
	Results []result  `json:"results"`
	Held    *heldJSON `json:"held"`
	doc     string
}

// notPlannedJSON is a unit a summary has no plan of.
type notPlannedJSON struct {
	Unit  string `json:"unit"`
	Needs string `json:"needs"`
}

// heldJSON is a run's click held for its login.
type heldJSON struct {
	Profile string `json:"profile"`
	Login   string `json:"login"`
}

// flagJSON is a flag, as far as the tests read it.
type flagJSON struct {
	Kind seam.FlagKind `json:"kind"`
	Unit string        `json:"unit"`
}

// unitJSON is a unit's part in a plan, as show gives it, as far as the
// tests read it.
type unitJSON struct {
	Unit      string `json:"unit"`
	Resources []struct {
		Kind       seam.ChangeKind `json:"kind"`
		Address    string          `json:"address"`
		Attributes []attributeJSON `json:"attributes"`
	} `json:"resources"`
}

// attributeJSON is an attribute of the demo's terraform_data, as far as the
// tests read it: its input's CIDR block, where it has one.
type attributeJSON struct {
	Name  string `json:"name"`
	After *struct {
		CIDR string `json:"cidr_block"`
	} `json:"after"`
}

// result is a unit's result, as far as the tests read it.
type result struct {
	Unit       string       `json:"unit"`
	Outcome    seam.Outcome `json:"outcome"`
	Round      int          `json:"round"`
	Diagnostic []string     `json:"diagnostic"`
}

// outcomes are each result's unit and outcome, in order.
func (r runJSON) outcomes() []string {
	out := make([]string, len(r.Results))
	for i, res := range r.Results {
		out[i] = res.Unit + " " + string(res.Outcome)
	}
	return out
}

// refusal is --json's error, as far as the tests read it, and the document
// it was read from.
type refusal struct {
	Error struct {
		Kind    errkind.Kind `json:"kind"`
		Message string       `json:"message"`
		Detail  []string     `json:"detail"`
		Run     *runJSON     `json:"run"`
		Next    []struct {
			Command string `json:"command"`
		} `json:"next"`
	} `json:"error"`
	doc string
}

// decode reads out as v, failing the test where it isn't one, keeping out
// in it where it has a place for it.
func decode[T any](t *testing.T, out string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("terrace printed %q: %v", out, err)
	}
	switch d := any(&v).(type) {
	case *runJSON:
		d.doc = out
	case *refusal:
		d.doc = out
	}
	return v
}

// start starts a run of verb on target with --json and flags, which
// returns at once (3.3.4), exiting 0, with the run as it stands once its
// process started: planning, unless it has moved on already, as a run no
// hold keeps may under load.
func (w *world) start(verb, target string, flags ...string) runJSON {
	w.t.Helper()
	code, out := w.terrace(append([]string{verb, target, "--json"}, flags...)...)
	r := decode[runJSON](w.t, out)
	if code != 0 || r.Code == "" || r.State == "" || r.By != seam.ByAgent || r.Watch != "terrace watch "+string(r.Code) {
		w.t.Fatalf("terrace %s %s --json = %d, %+v; want 0, a run by the agent with its state and watch", verb, target, code, r)
	}
	return r
}

// wait waits on the run with --json, wanting exit status want.
func (w *world) wait(code seam.Code, want int) runJSON {
	w.t.Helper()
	got, out := w.terrace("wait", string(code), "--json")
	r := decode[runJSON](w.t, out)
	if got != want {
		w.t.Fatalf("terrace wait %s --json = %d, %s; want exit %d", code, got, r.State, want)
	}
	return r
}

// hold turns the hold switch on for the runs terrace starts from here, its
// file made, so every unit's plan, apply and destroy waits while it exists,
// and is the file.
func (w *world) hold() string {
	w.t.Helper()
	hold := filepath.Join(w.dir, "tmp", "hold")
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		w.t.Fatal(err)
	}
	w.switches = []string{"TERRACE_DEMO_HOLD=" + hold}
	return hold
}

// waitBegun waits on the run with --json, as wait does, begun while hold
// holds its plan: wait returns at the run's next question, never at the
// one it's at (9.2.3), so the wait a test reads begins before the run can
// ask. The hold goes once the wait's terrace runs, which reads the run
// before the plan let go can finish.
func (w *world) waitBegun(code seam.Code, hold string, want int) runJSON {
	w.t.Helper()
	w.holding()
	waiting := w.background("wait", string(code), "--json")
	for i := 0; exec.CommandContext(w.t.Context(), "pgrep", "-f", "^terrace wait "+string(code)+" ").Run() != nil; i++ {
		if i == 600 {
			w.t.Fatalf("terrace wait %s never ran", code)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := os.Remove(hold); err != nil {
		w.t.Fatal(err)
	}
	got, out := w.ran(<-waiting)
	r := decode[runJSON](w.t, out)
	if got != want {
		w.t.Fatalf("terrace wait %s --json = %d, %s; want exit %d", code, got, r.State, want)
	}
	return r
}

// record is the run's record, as the person's answers reach it.
func (w *world) record(code seam.Code) *record.Run {
	w.t.Helper()
	host, err := machine.This()
	if err != nil {
		w.t.Fatal(err)
	}
	finder := repo.Finder{Git: git.Client{Runner: runner.Exec{}, Environ: w.env}, Stop: w.dir}
	o := runs.Opener{Finder: finder, Records: record.Config{Dir: filepath.Join(w.dir, "home", ".local", "state", "terrace"), Host: host}}
	r, err := o.Open(w.t.Context(), w.root)
	if err != nil {
		w.t.Fatal(err)
	}
	run, err := r.Store.Run(code)
	if err != nil {
		w.t.Fatal(err)
	}
	return run
}

// golden checks the JSON document doc against testdata/e2e/name.json,
// writing it there with -update. What changes from one run to the next is
// normalised first: times, the clock times the compact summary reads,
// durations, the world's folder, terraform_data's random ids, and codes,
// each as the code at its place in codes.
func (w *world) golden(name, doc string, codes ...seam.Code) {
	w.t.Helper()
	got := normalised(doc, w.dir, codes)
	file := filepath.Join("testdata", "e2e", name+".json")
	if *update {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			w.t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			w.t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		w.t.Fatal(err)
	}
	if got != string(want) {
		w.t.Errorf("%s =\n%s\nwant\n%s", file, got, want)
	}
}

var (
	timeRE = regexp.MustCompile(`"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(Z|[+-]\d{2}:\d{2})"`)
	// clockRE is a clock time, with the day a time to come carries where
	// it falls on another, as a run started just before midnight has.
	clockRE    = regexp.MustCompile(`\b(?:[A-Z][a-z]{2} \d{1,2} [A-Z][a-z]{2} )?\d{2}:\d{2}\b`)
	durationRE = regexp.MustCompile(`"duration": [0-9.e+-]+`)
	uuidRE     = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	wordRE     = regexp.MustCompile(`\b[a-z0-9]{4}\b`)
)

func normalised(doc, dir string, codes []seam.Code) string {
	doc = strings.ReplaceAll(doc, dir, "<world>")
	doc = timeRE.ReplaceAllString(doc, `"<time>"`)
	doc = clockRE.ReplaceAllString(doc, "<clock>")
	doc = durationRE.ReplaceAllString(doc, `"duration": 0`)
	doc = uuidRE.ReplaceAllString(doc, "<id>")
	return wordRE.ReplaceAllStringFunc(doc, func(word string) string {
		if i := slices.Index(codes, seam.Code(word)); i >= 0 {
			return "<code " + strconv.Itoa(i+1) + ">"
		}
		return word
	})
}

// approve clicks yes on the run's question, as the person.
func (w *world) approve(code seam.Code) {
	w.t.Helper()
	r := w.record(code)
	st, err := r.State(w.t.Context())
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := r.Approve(w.t.Context(), st.Question, seam.ByYou, seam.ViaTerminal); err != nil {
		w.t.Fatal(err)
	}
}

// edit replaces from with to in the estate's file, which must hold from.
func (w *world) edit(file, from, to string) {
	w.t.Helper()
	p := filepath.Join(w.root, file)
	b, err := os.ReadFile(p)
	if err != nil || !bytes.Contains(b, []byte(from)) {
		w.t.Fatalf("%s holds no %q: %v", file, from, err)
	}
	if err := os.WriteFile(p, bytes.Replace(b, []byte(from), []byte(to), 1), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

// 4.3, 3.S1, 9.2.7: a plan with changes returns at once, then wait returns
// it planned, its offer standing, with its summary, and exits 0; show,
// note and runs read it.
func TestE2EPlanWithChanges(t *testing.T) {
	w := newWorld(t, "fresh")
	hold := w.hold()
	r := w.start("plan", stagingVPC)

	planned := w.waitBegun(r.Code, hold, 0)

	if r.State != seam.StatePlanning {
		t.Errorf("the held plan as started = %s, want planning", r.State)
	}
	if planned.State != seam.StatePlanned || planned.Summary == nil || planned.Summary.Totals.Add == 0 {
		t.Fatalf("the plan once waited on = %s, %+v; want planned, with additions", planned.State, planned.Summary)
	}
	if code, out := w.terrace("note", string(r.Code), "one VPC, as expected"); code != 0 || !strings.HasPrefix(out, " ✓ note added to run "+string(r.Code)+" at ") {
		t.Errorf("terrace note = %d, %q", code, out)
	}
	code, out := w.terrace("show", string(r.Code), "--json")
	if shown := decode[runJSON](t, out); code != 0 || shown.Summary == nil || len(shown.Summary.Notes) != 1 {
		t.Errorf("terrace show --json = %d, %+v; want the run with its note", code, shown.Summary)
	}
	code, out = w.terrace("show", string(r.Code), stagingVPC, "--json")
	shownUnit := decode[unitJSON](t, out)
	if code != 0 || shownUnit.Unit != stagingVPC || len(shownUnit.Resources) != 1 {
		t.Fatalf("terrace show <code> <unit> --json = %d, %+v; want the unit's one resource", code, shownUnit)
	}
	res := shownUnit.Resources[0]
	input := slices.IndexFunc(res.Attributes, func(a attributeJSON) bool { return a.Name == "input" })
	if res.Kind != seam.ChangeKindAdd || res.Address != "terraform_data.main" || input < 0 || res.Attributes[input].After.CIDR != "10.20.0.0/16" {
		t.Errorf("the unit's resource = %+v; want terraform_data.main added, its input's cidr_block 10.20.0.0/16", res)
	}
	code, out = w.terrace("runs", "--json")
	listed := decode[struct {
		Runs []runJSON `json:"runs"`
	}](t, out)
	if code != 0 || len(listed.Runs) != 1 || listed.Runs[0].Code != r.Code || listed.Runs[0].Summary != nil {
		t.Errorf("terrace runs --json = %d, %+v; want the plan, without its summary", code, listed)
	}
	w.golden("plan", planned.doc, r.Code)
}

// 4.3.9: a plan with no changes closes done, with no next steps.
func TestE2EPlanWithoutChanges(t *testing.T) {
	w := newWorld(t, "applied")
	r := w.start("plan", stagingVPC)

	done := w.wait(r.Code, 0)

	if done.State != seam.StateDone || len(done.Next) != 0 {
		t.Errorf("a plan with no changes = %s, next %+v; want done, with no next", done.State, done.Next)
	}
	w.golden("plan-without-changes", done.doc, r.Code)
}

// 5.1, 3.5.1: an apply in a tier that allows it applies with no question,
// and wait returns it done with its results.
func TestE2EApplyInAnAllowTier(t *testing.T) {
	w := newWorld(t, "fresh")
	r := w.start("apply", stagingVPC)

	done := w.wait(r.Code, 0)

	if done.State != seam.StateDone || len(done.Results) != 1 || done.Results[0].Outcome != seam.OutcomeApplied {
		t.Errorf("the apply = %s, %+v; want done, its unit applied", done.State, done.Results)
	}
	w.golden("apply-allowed", done.doc, r.Code)
}

// 4.4, 3.5.5, 10.S3: an apply in a tier that needs a person waits for the
// click, wait exiting 4; approved, it applies, and wait returns it done. Its
// plan files are gone, and its folder and files are the user's alone.
func TestE2EApplyApprovedThenApplied(t *testing.T) {
	w := newWorld(t, "fresh")
	hold := w.hold()
	r := w.start("apply", prodVPC)

	waiting := w.waitBegun(r.Code, hold, 4)
	if r.State != seam.StatePlanning {
		t.Errorf("the held apply as started = %s, want planning", r.State)
	}
	if waiting.State != seam.StateWaiting || waiting.Needs != seam.NeedClick {
		t.Fatalf("the apply once waited on = %s needing %s; want waiting for the click", waiting.State, waiting.Needs)
	}
	w.golden("apply-waiting", waiting.doc, r.Code)
	w.approve(r.Code)

	done := w.wait(r.Code, 0)
	if done.State != seam.StateDone {
		t.Errorf("the apply once approved = %s, want done", done.State)
	}
	w.golden("apply-approved", done.doc, r.Code)
	w.exited(r.Code)
	dir := w.record(r.Code).Dir()
	if _, err := os.Stat(filepath.Join(dir, "rounds")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the applied run's plan files are kept: %v", err)
	}
	userAlone(t, dir)
}

// userAlone fails t for anything in dir, dir included, that anyone but its
// user can read, write or enter (10.3.1). It passes over what goes as it
// walks: a checkpoint's temporary file, renamed into place.
func userAlone(t *testing.T, dir string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		info, err := d.Info()
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if perm := info.Mode().Perm(); perm&0o077 != 0 {
			t.Errorf("%s is %s, want it its user's alone", p, perm)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// 3.4.5, 3.S5: a run rejected reads rejected, not cancelled, and wait
// exits 5.
func TestE2EReject(t *testing.T) {
	w := newWorld(t, "fresh")
	r := w.start("apply", prodVPC)
	w.asked(r.Code, 1)
	w.reject(r.Code)

	rejected := w.wait(r.Code, 5)

	if rejected.State != seam.StateRejected || len(rejected.Next) != 1 || rejected.Next[0].Command != "terrace apply "+prodVPC {
		t.Errorf("the rejected run = %s, next %+v; want rejected, and the apply again", rejected.State, rejected.Next)
	}
	w.golden("reject", rejected.doc, r.Code)
}

// reject clicks no on the run's question, as the person.
func (w *world) reject(code seam.Code) {
	w.t.Helper()
	rec := w.record(code)
	st, err := rec.State(w.t.Context())
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := rec.Reject(w.t.Context(), st.Question, seam.ByYou, seam.ViaTerminal); err != nil {
		w.t.Fatal(err)
	}
}

// 2.1.3: from a folder below the root, a target is read from that folder,
// and the next steps are written from it, where the run's own target stays
// the root's.
func TestE2EFromAFolderBelowTheRoot(t *testing.T) {
	w := newWorld(t, "fresh")
	w.cwd = "acme-prod/production"
	r := w.start("apply", "platform/eu-west-1/vpc")
	w.asked(r.Code, 1)
	w.reject(r.Code)

	rejected := w.wait(r.Code, 5)

	if rejected.Target != prodVPC || len(rejected.Next) != 1 || rejected.Next[0].Command != "terrace apply platform/eu-west-1/vpc" {
		t.Errorf("the run from acme-prod/production = target %s, next %+v; want %s, and the apply again from there",
			rejected.Target, rejected.Next, prodVPC)
	}
	w.golden("from-below-the-root", rejected.doc, r.Code)
	w.cwd = ""
	if fromRoot := w.wait(r.Code, 5); len(fromRoot.Next) != 1 || fromRoot.Next[0].Command != "terrace apply "+prodVPC {
		t.Errorf("the run from the root = next %+v, want the apply again from the root", fromRoot.Next)
	}
}

// 4.4.4, 4.5.9, 4.S8: a question left past its plan's expiry expires, wait
// exits 5, and the plan files it waited on are gone.
func TestE2EExpiry(t *testing.T) {
	w := newWorld(t, "fresh")
	w.edit("terrace.hcl", `plan_expiry   = "1h"`, `plan_expiry   = "3s"`)
	r := w.start("apply", prodVPC)
	w.asked(r.Code, 1)
	plans := planFiles(t, w.record(r.Code).Dir())
	if len(plans) == 0 {
		t.Fatal("the run waiting for the click holds no plan file")
	}

	expired := w.wait(r.Code, 5)
	if expired.State != seam.StateExpired {
		t.Errorf("the run past its expiry = %s, want expired", expired.State)
	}
	w.golden("expiry", expired.doc, r.Code)
	for _, p := range plans {
		if _, err := os.Stat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the expired run's plan file %s is kept: %v", p, err)
		}
	}
}

// planFiles are the plan files OpenTofu saved in the run's folder at dir.
func planFiles(t *testing.T, dir string) []string {
	t.Helper()
	var plans []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && filepath.Ext(p) == ".tfplan" {
			plans = append(plans, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return plans
}

// 4.8.2, 4.8.9, 3.1.15: a cancel while applying waits while the running
// unit stops, Terragrunt interrupted (decision 52), then returns the run's
// close, the unit cancelled, exiting 0.
func TestE2ECancelWhileApplying(t *testing.T) {
	w := newWorld(t, "fresh")
	hold := filepath.Join(w.dir, "tmp", "hold")
	w.switches = []string{"TERRACE_DEMO_HOLD=" + hold}
	r := w.start("apply", prodVPC)
	w.asked(r.Code, 1)
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.approve(r.Code)
	w.holding()

	cancelling := w.background("cancel", string(r.Code), "--json")
	w.logged(r.Code, "Interrupt signal received")
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	code, out := w.ran(<-cancelling)

	cancelled := decode[runJSON](t, out)
	want := []string{prodVPC + " cancelled"}
	if code != 0 || cancelled.State != seam.StateCancelled || !slices.Equal(cancelled.outcomes(), want) {
		t.Errorf("terrace cancel --json = %d, %s, %v; want 0, cancelled, %v", code, cancelled.State, cancelled.outcomes(), want)
	}
	w.golden("cancel-applying", cancelled.doc, r.Code)
}

// 4.8.3, 4.S15: a cancel of a run waiting for approval ends it at once as
// cancelled, nothing applied, exiting 0.
func TestE2ECancelWhileWaiting(t *testing.T) {
	w := newWorld(t, "fresh")
	r := w.start("apply", prodVPC)
	w.asked(r.Code, 1)

	code, out := w.terrace("cancel", string(r.Code), "--json")

	cancelled := decode[runJSON](t, out)
	if code != 0 || cancelled.State != seam.StateCancelled || slices.ContainsFunc(cancelled.Results, func(r result) bool { return r.Outcome == seam.OutcomeApplied }) {
		t.Errorf("terrace cancel --json = %d, %s, %v; want 0, cancelled, nothing applied", code, cancelled.State, cancelled.outcomes())
	}
	w.golden("cancel-waiting", cancelled.doc, r.Code)
}

// 4.S2, 4.2.4: a plan of the units an apply waiting for approval holds
// runs.
func TestE2EAPlanBesideAWaitingApply(t *testing.T) {
	w := newWorld(t, "fresh")
	apply := w.start("apply", prodVPC)
	w.asked(apply.Code, 1)

	plan := w.start("plan", prodVPC)

	planned := w.asked(plan.Code, 1)
	if planned.State != seam.StatePlanned {
		t.Errorf("the plan beside the waiting apply = %s, want planned", planned.State)
	}
	w.golden("plan-beside-waiting", planned.doc, plan.Code, apply.Code)
}

// 4.S3, 4.2.4: a plan of the units an applying run holds is refused, naming
// the run and that it's applying.
func TestE2EAPlanBesideAnApplyingRunIsRefused(t *testing.T) {
	w := newWorld(t, "fresh")
	hold := filepath.Join(w.dir, "tmp", "hold")
	w.switches = []string{"TERRACE_DEMO_HOLD=" + hold}
	apply := w.start("apply", prodVPC)
	w.asked(apply.Code, 1)
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.approve(apply.Code)
	w.holding()

	code, out := w.terrace("plan", prodVPC, "--json")

	got := decode[refusal](t, out)
	if code != 3 || got.Error.Kind != errkind.KindOverlap || got.Error.Run == nil || got.Error.Run.Code != apply.Code ||
		got.Error.Run.State != seam.StateApplying || !strings.Contains(got.Error.Message, "applying") {
		t.Errorf("the plan beside the applying run = %d, %+v; want 3, an overlap naming %s, applying", code, got.Error, apply.Code)
	}
	w.golden("plan-beside-applying", got.doc, apply.Code)
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	w.wait(apply.Code, 0)
}

// 4.S6, 4.3.5, 4.5.4: a unit planned against mock outputs waits for round
// 2; round 1 applies the rest; the unit is planned again against real
// outputs, and the run asks again with a summary of round 2 alone.
func TestE2ERounds(t *testing.T) {
	w := newWorld(t, "fresh")
	r := w.start("apply", prodDatabase, "--with-deps")

	first := w.asked(r.Code, 1)
	waits := slices.Contains(first.Summary.Flags, flagJSON{Kind: seam.FlagKindNextRound, Unit: prodDatabase})
	if first.Round != 1 || first.Summary.Round != 1 || !waits {
		t.Fatalf("round 1 = round %d, %+v; want the database flagged as waiting for round 2", first.Round, first.Summary)
	}
	w.golden("rounds-1", first.doc, r.Code)
	w.approve(r.Code)

	second := w.asked(r.Code, 2)
	if second.Round != 2 || second.Summary.Round != 2 || len(second.Summary.Units) != 1 || second.Summary.Units[0].Unit != prodDatabase {
		t.Fatalf("round 2 = round %d, %+v; want the database's changes alone", second.Round, second.Summary)
	}
	w.golden("rounds-2", second.doc, r.Code)
	w.approve(r.Code)

	done := w.wait(r.Code, 0)
	want := []string{prodVPC + " applied", prodDatabase + " applied"}
	if done.State != seam.StateDone || !slices.Equal(done.outcomes(), want) || done.Results[0].Round != 1 || done.Results[1].Round != 2 {
		t.Errorf("the run = %s, %+v; want done, the vpc applied in round 1 and the database in round 2", done.State, done.Results)
	}
	w.golden("rounds-done", done.doc, r.Code)
}

// 4.S17, 4.6.1 to 4.6.4: where api/database fails in round 1, api/service,
// which needs it, doesn't run, the alb, which doesn't, goes on, round 2
// isn't reached, and the close says so with the diagnostic verbatim.
func TestE2EAFailure(t *testing.T) {
	w := newWorld(t, "fresh")
	vpc := w.start("apply", prodVPC)
	w.asked(vpc.Code, 1)
	w.approve(vpc.Code)
	w.wait(vpc.Code, 0)
	w.switches = []string{"TERRACE_DEMO_FAIL=1"}
	r := w.start("apply", prodAPI)
	w.asked(r.Code, 1)
	w.approve(r.Code)

	failed := w.wait(r.Code, 1)

	byUnit := map[string]result{}
	for _, res := range failed.Results {
		byUnit[res.Unit] = res
	}
	database := byUnit[prodDatabase]
	if failed.State != seam.StateFailed || database.Outcome != seam.OutcomeFailed ||
		!slices.ContainsFunc(database.Diagnostic, func(l string) bool { return strings.Contains(l, "create-db-instance") }) {
		t.Errorf("the run = %s, the database %+v; want failed, the database failed with its diagnostic", failed.State, database)
	}
	if alb := byUnit["acme-prod/production/api/eu-west-1/alb"]; alb.Outcome != seam.OutcomeApplied {
		t.Errorf("the alb = %+v, want it applied", alb)
	}
	if service := byUnit["acme-prod/production/api/eu-west-1/service"]; service.Outcome == seam.OutcomeApplied || service.Outcome == "" || service.Round != 2 {
		t.Errorf("the service = %+v, want it not run, in the round 2 never reached", service)
	}
	w.golden("failure", failed.doc, r.Code)
}

// holding waits until TERRACE_DEMO_HOLD's hook holds a unit of the world,
// for up to a minute: a run approved goes on to apply once its process
// sees the click, and is held only once it's applying.
func (w *world) holding() {
	w.t.Helper()
	hook := filepath.Join(w.root, ".demo", "hold")
	for range 600 {
		if exec.CommandContext(w.t.Context(), "pgrep", "-f", regexp.QuoteMeta(hook)).Run() == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	w.t.Fatal("no unit of the world was ever held")
}

// logged waits until the run's log holds text, for up to a minute: the
// held unit's outcome turns on whether Terragrunt had the cancel's interrupt
// before the hold let it go, and Terragrunt logs that it had it.
func (w *world) logged(code seam.Code, text string) {
	w.t.Helper()
	log := filepath.Join(w.record(code).Dir(), "log")
	for range 600 {
		if b, err := os.ReadFile(log); err == nil && bytes.Contains(b, []byte(text)) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	w.t.Fatalf("run %s's log never said %q", code, text)
}

// 4.2.2, 3.S4: an apply over units another apply holds is refused, naming
// that run, with watch and cancel as its next steps, exiting 3.
func TestE2EOverlapRefused(t *testing.T) {
	w := newWorld(t, "fresh")
	first := w.start("apply", prodVPC)
	w.asked(first.Code, 1)

	code, out := w.terrace("apply", prodVPC, "--json")

	got := decode[refusal](t, out)
	if code != 3 || got.Error.Kind != errkind.KindOverlap || got.Error.Run == nil || got.Error.Run.Code != first.Code {
		t.Fatalf("the overlapping apply = %d, %+v; want 3, an overlap naming %s", code, got.Error, first.Code)
	}
	want := []string{"terrace watch " + string(first.Code), "terrace cancel " + string(first.Code)}
	if len(got.Error.Next) != 2 || got.Error.Next[0].Command != want[0] || got.Error.Next[1].Command != want[1] {
		t.Errorf("the overlap's next = %+v, want %v", got.Error.Next, want)
	}
	w.golden("overlap", got.doc, first.Code)
}

// 3.4.23, 4.4.7, 6.3.5: an approved apply whose profile's sign-in has
// expired holds its click; show gives the command that signs it in, as
// the world's AWS config says, and so does the overlap a plan of its units
// is refused with, naming it.
func TestE2EAHeldRunGivesItsLogin(t *testing.T) {
	w := newWorld(t, "fresh")
	r := w.start("apply", prodVPC)
	w.asked(r.Code, 1)
	signedOut := filepath.Join(w.dir, "home", ".aws", "terrace-demo.json")
	if err := os.WriteFile(signedOut, []byte(`{"signed_out": ["acme-prod-apply"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	w.approve(r.Code)
	held := w.held(r.Code)

	_, out := w.terrace("plan", prodVPC, "--json")
	overlap := decode[refusal](t, out)

	want := heldJSON{Profile: "acme-prod-apply", Login: "aws sso login --profile acme-prod-apply"}
	if *held.Held != want {
		t.Errorf("show of the held run gives held %+v, want %+v", *held.Held, want)
	}
	if got := overlap.Error.Run; got == nil || got.Held == nil || *got.Held != want {
		t.Errorf("the overlap naming the held run = %s, want its held %+v", out, want)
	}
}

// asked is the run as show gives it once it waits at round's question, or
// its plan's offer stands, or it has ended, polled for up to a minute.
// wait returns at a run's next question, never at the one it's at (9.2.3),
// and a run asks as soon as it has planned: a wait begun after it asked
// would block until its plan expired. Tests use it where wait itself isn't
// what they test.
func (w *world) asked(code seam.Code, round int) runJSON {
	w.t.Helper()
	for range 600 {
		_, out := w.terrace("show", string(code), "--json")
		r := decode[runJSON](w.t, out)
		if r.State.Ended() || (r.State == seam.StateWaiting || r.State == seam.StatePlanned) && r.Round == round {
			return r
		}
		time.Sleep(100 * time.Millisecond)
	}
	w.t.Fatalf("run %s never asked in round %d", code, round)
	return runJSON{}
}

// held is the run as show gives it once its click is held, waited for up
// to a minute: the run's process holds it once it sees the click.
func (w *world) held(code seam.Code) runJSON {
	w.t.Helper()
	for range 600 {
		_, out := w.terrace("show", string(code), "--json")
		if r := decode[runJSON](w.t, out); r.Held != nil {
			return r
		}
		time.Sleep(100 * time.Millisecond)
	}
	w.t.Fatalf("run %s's click was never held", code)
	return runJSON{}
}

// 3.4.16, 3.5.3, 3.5.4, 4.1.2: each refusal prints its error with its kind
// and exit status, and starts no run.
func TestE2ERefusals(t *testing.T) {
	tests := []struct {
		name, golden string
		setup        func(w *world)
		args         []string
		kind         errkind.Kind
		code         int
	}{
		{"a tier that never allows it", "refusal-never", nil, []string{"destroy", prodVPC}, errkind.KindNever, 3},
		{"no units under the target", "refusal-no-units", func(w *world) {
			if err := os.Mkdir(filepath.Join(w.root, "empty"), 0o755); err != nil {
				w.t.Fatal(err)
			}
		}, []string{"plan", "empty"}, errkind.KindNoUnits, 3},
		{"signed-out credentials", "refusal-signed-out", func(w *world) {
			if err := os.WriteFile(filepath.Join(w.dir, "home", ".aws", "terrace-demo.json"), []byte(`{"signed_out": ["acme-prod"]}`), 0o600); err != nil {
				w.t.Fatal(err)
			}
		}, []string{"plan", prodVPC}, errkind.KindSignedOut, 3},
		{"the wrong account", "refusal-account-mismatch", func(w *world) {
			w.edit(filepath.Join("acme-prod", "account.hcl"), "111122223333", "777788889999")
		}, []string{"apply", prodVPC}, errkind.KindAccountMismatch, 3},
		{"a code no kept run has", "refusal-not-found", nil, []string{"wait", "z9z9"}, errkind.KindNotFound, 2},
		{"the log as JSON", "refusal-log", nil, []string{"show", "z9z9", "--log"}, errkind.KindUsage, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t, "fresh")
			if tt.setup != nil {
				tt.setup(w)
			}

			code, out := w.terrace(append(tt.args, "--json")...)

			if got := decode[refusal](t, out); code != tt.code || got.Error.Kind != tt.kind || got.Error.Message == "" {
				t.Errorf("terrace %q --json = %d, %+v; want %d and kind %s", tt.args, code, got.Error, tt.code, tt.kind)
			}
			w.golden(tt.golden, out)
			if _, listed := w.terrace("runs", "--json"); listed != "{\n  \"runs\": []\n}\n" {
				t.Errorf("a refusal left runs: %s", listed)
			}
		})
	}
}

// 4.6.6, 4.S18: a run whose process dies is closed as failed by the wait
// that follows it, saying what it was doing; its plan files are gone, and
// it holds its units no more, so an apply of them starts.
func TestE2ECrashClosedAsFailed(t *testing.T) {
	w := newWorld(t, "fresh")
	r := w.start("apply", prodVPC)
	w.asked(r.Code, 1)
	w.signal(r.Code, syscall.SIGKILL)

	failed := w.wait(r.Code, 1)

	if failed.State != seam.StateFailed || failed.StoppedWhile != seam.StateWaiting {
		t.Errorf("the run whose process died = %s, stopped while %s; want failed, stopped while waiting", failed.State, failed.StoppedWhile)
	}
	w.golden("crash", failed.doc, r.Code)
	if _, err := os.Stat(filepath.Join(w.record(r.Code).Dir(), "rounds")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the crashed run's plan files are kept: %v", err)
	}
	w.start("apply", prodVPC)
}

// signal sends sig to the run's own process, as a person or the system
// would, and is its pid.
func (w *world) signal(code seam.Code, sig syscall.Signal) int {
	w.t.Helper()
	pid, running := w.runProcess(code)
	if !running {
		w.t.Fatalf("run %s's process isn't running", code)
	}
	if err := syscall.Kill(pid, sig); err != nil {
		w.t.Fatal(err)
	}
	return pid
}

// runProcess is the pid of the run's own process, and whether it runs.
func (w *world) runProcess(code seam.Code) (int, bool) {
	w.t.Helper()
	out, err := exec.CommandContext(w.t.Context(), "pgrep", "-f", regexp.QuoteMeta(launch.ProcessCommand+" "+string(code)+" "+w.dir)).Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok && exit.ExitCode() == 1 {
		return 0, false
	}
	if err != nil {
		w.t.Fatalf("pgrep: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		w.t.Fatalf("pgrep found %q", out)
	}
	return pid, true
}

// exited waits until the run's own process has gone, as gone does: it
// writes the record's checkpoint after the close a wait returns at.
func (w *world) exited(code seam.Code) {
	w.t.Helper()
	if pid, running := w.runProcess(code); running {
		w.gone(pid)
	}
}

// gone waits until the process pid has gone, and been reaped, for up to a
// minute: a run's process gives up its lease as it dies.
func (w *world) gone(pid int) {
	w.t.Helper()
	for range 600 {
		if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	w.t.Fatalf("process %d never went", pid)
}

// 4.6.8: a run's process told to stop with SIGTERM, as launchd or a
// shutdown tells it, stops as an interrupt stops it: it interrupts its
// Terragrunt, and once that has exited, closes failed, saying what it was
// doing, with what applied before the stop, and the unit it stopped, each
// unit once.
func TestE2EARunsProcessStoppedMidApplyClosesWithWhatApplied(t *testing.T) {
	w := newWorld(t, "fresh")
	hold := filepath.Join(w.dir, "tmp", "hold")
	w.switches = []string{"TERRACE_DEMO_HOLD=" + hold}
	r := w.start("apply", prodDatabase, "--with-deps")
	w.asked(r.Code, 1)
	w.approve(r.Code)
	w.asked(r.Code, 2)
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.approve(r.Code)
	w.holding()

	pid := w.signal(r.Code, syscall.SIGTERM)
	w.logged(r.Code, "Interrupt signal received")
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	// The process frees the run's lease a moment before it writes its last
	// words to stderr, which stopped_said reads.
	w.gone(pid)

	stopped := w.wait(r.Code, 1)
	want := []string{prodVPC + " applied", prodDatabase + " cancelled"}
	if stopped.State != seam.StateFailed || stopped.StoppedWhile != seam.StateApplying || !slices.Equal(stopped.outcomes(), want) {
		t.Errorf("the run whose process was stopped = %s, stopped while %s, %v; want failed, stopped while applying, %v",
			stopped.State, stopped.StoppedWhile, stopped.outcomes(), want)
	}
	w.golden("stopped", stopped.doc, r.Code)
}

// 4.8.9, decisions 52, 58, 59: a cancel of a run whose process has gone,
// its Terragrunt applying on, interrupts that Terragrunt itself, then waits
// for it to exit and returns the close: failed, saying what the run was
// doing, the unit unknown, as no process was left to hear how it ended.
func TestE2ECancelOfARunWhoseProcessHasGone(t *testing.T) {
	w := newWorld(t, "fresh")
	hold := filepath.Join(w.dir, "tmp", "hold")
	w.switches = []string{"TERRACE_DEMO_HOLD=" + hold}
	r := w.start("apply", prodVPC)
	w.asked(r.Code, 1)
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.approve(r.Code)
	w.holding()
	w.gone(w.signal(r.Code, syscall.SIGKILL))

	cancelling := w.background("cancel", string(r.Code), "--json")
	w.logged(r.Code, "Interrupt signal received")
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	code, out := w.ran(<-cancelling)

	closed := decode[runJSON](t, out)
	want := []string{prodVPC + " unknown"}
	if code != 1 || closed.State != seam.StateFailed || closed.StoppedWhile != seam.StateApplying || !slices.Equal(closed.outcomes(), want) {
		t.Errorf("terrace cancel --json = %d, %s, stopped while %s, %v; want 1, failed, stopped while applying, %v",
			code, closed.State, closed.StoppedWhile, closed.outcomes(), want)
	}
	w.golden("cancel-orphaned", closed.doc, r.Code)
}

// 4.6.4: a failed plan's summary accounts for every unit of its round: the
// unit whose plan failed has no plan, its error flag saying why; the one
// Terragrunt didn't run for it needs it; the one that planned has its
// changes.
func TestE2EAFailedPlanAccountsForEveryUnit(t *testing.T) {
	w := newWorld(t, "fresh")
	w.edit(filepath.Join("acme-prod", "production", "api", "eu-west-1", "database", "main.tf"),
		"vpc_id               = var.vpc_id", "vpc_id               = var.vpc")
	r := w.start("plan", prodAPI)

	failed := w.wait(r.Code, 1)

	if failed.State != seam.StateFailed || failed.Summary == nil {
		t.Fatalf("the plan = %s, %+v; want failed, with its summary", failed.State, failed.Summary)
	}
	want := []notPlannedJSON{{Unit: prodDatabase}, {Unit: "acme-prod/production/api/eu-west-1/service", Needs: prodDatabase}}
	if !slices.Equal(failed.Summary.NotPlanned, want) || !slices.Contains(failed.Summary.Flags, flagJSON{Kind: seam.FlagKindError, Unit: prodDatabase}) {
		t.Errorf("the summary = not planned %+v, flags %+v; want %+v, the database's error flagged", failed.Summary.NotPlanned, failed.Summary.Flags, want)
	}
	w.golden("plan-failed", failed.doc, r.Code)
}
