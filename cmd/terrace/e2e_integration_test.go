//go:build integration

package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/launch"
	"github.com/leeovery/terrace/internal/machine"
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
	stagingVPC = "acme-staging/staging/platform/eu-west-1/vpc"
	prodVPC    = "acme-prod/production/platform/eu-west-1/vpc"
)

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
}

// newWorld copies a demo world built in mode, fresh or applied, with
// terrace in its bin.
func newWorld(t *testing.T, mode string) *world {
	t.Helper()
	data := miseData(t)
	bin := once(t, "terrace", buildTerrace)
	master := once(t, "world "+mode, func(ctx context.Context) (string, error) { return buildWorld(ctx, data, mode, bin) })
	dir := filepath.Join(physicalTempDir(t), "world")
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

// stopRuns kills the process group of every run's process still going in
// the world at dir, its tools with it, and waits for them to go, so none
// writes to the world as it's deleted.
func stopRuns(t *testing.T, dir string) {
	t.Helper()
	for range 50 {
		out, _ := exec.Command("pgrep", "-f", launch.ProcessCommand+" .* "+dir).Output() //nolint:noctx // the test's context has ended
		pids := strings.Fields(string(out))
		if len(pids) == 0 {
			return
		}
		for _, p := range pids {
			if pid, err := strconv.Atoi(p); err == nil {
				_ = syscall.Kill(-pid, syscall.SIGKILL) // a group gone already is what's wanted
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Errorf("runs' processes in %s outlived the test", dir)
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

func physicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := repo.Physical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// terrace runs terrace's command line args in the world's estate, as the
// agent, and is its exit status and stdout, its stderr in the log.
func (w *world) terrace(args ...string) (int, string) {
	w.t.Helper()
	cmd := exec.CommandContext(w.t.Context(), filepath.Join(w.dir, "bin", "world-exec"), append([]string{"terrace"}, args...)...)
	cmd.Env = append([]string{"PATH=/usr/bin:/bin"}, w.switches...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		code = exit.ExitCode()
	} else if err != nil {
		w.t.Fatalf("terrace %q: %v", args, err)
	}
	if stderr.Len() > 0 {
		w.t.Logf("terrace %q stderr:\n%s", args, stderr.String())
	}
	return code, stdout.String()
}

// runJSON is a run as --json gives it, as far as the tests read it.
type runJSON struct {
	Code         seam.Code  `json:"code"`
	Verb         string     `json:"verb"`
	State        seam.State `json:"state"`
	Needs        seam.Need  `json:"needs"`
	By           seam.By    `json:"by"`
	Watch        string     `json:"watch"`
	StoppedWhile seam.State `json:"stopped_while"`
	Next         []struct {
		Lead    string `json:"lead"`
		Command string `json:"command"`
	} `json:"next"`
	Summary *struct {
		Totals seam.Totals `json:"totals"`
		Units  []struct {
			Unit string `json:"unit"`
		} `json:"units"`
		Notes []struct {
			Text string `json:"text"`
		} `json:"notes"`
	} `json:"summary"`
	Results []struct {
		Unit    string       `json:"unit"`
		Outcome seam.Outcome `json:"outcome"`
	} `json:"results"`
}

// refusal is --json's error, as far as the tests read it.
type refusal struct {
	Error struct {
		Kind    errkind.Kind `json:"kind"`
		Message string       `json:"message"`
		Run     *runJSON     `json:"run"`
		Next    []struct {
			Command string `json:"command"`
		} `json:"next"`
	} `json:"error"`
}

// decode reads out as v, failing the test where it isn't one.
func decode[T any](t *testing.T, out string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(out), &v); err != nil {
		t.Fatalf("terrace printed %q: %v", out, err)
	}
	return v
}

// start starts a run of verb on target with --json, which returns at once
// (3.3.4), exiting 0.
func (w *world) start(verb, target string) runJSON {
	w.t.Helper()
	code, out := w.terrace(verb, target, "--json")
	r := decode[runJSON](w.t, out)
	if code != 0 || r.Code == "" || r.State != seam.StatePlanning || r.By != seam.ByAgent || r.Watch != "terrace watch "+string(r.Code) {
		w.t.Fatalf("terrace %s %s --json = %d, %+v; want 0, a run planning by the agent with its watch", verb, target, code, r)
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

// record is the run's record, as the person's answers reach it.
func (w *world) record(code seam.Code) *record.Run {
	w.t.Helper()
	host, err := machine.This()
	if err != nil {
		w.t.Fatal(err)
	}
	finder := repo.Finder{Git: git.Client{Runner: runner.Exec{}, Environ: w.env}, Stop: w.dir}
	o := runs.Opener{Finder: finder, Records: record.Config{Dir: filepath.Join(w.dir, "home", ".local", "state", "terrace"), Host: host}}
	r, err := o.Run(w.t.Context(), w.root, code)
	if err != nil {
		w.t.Fatal(err)
	}
	return r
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
	r := w.start("plan", stagingVPC)

	planned := w.wait(r.Code, 0)

	if planned.State != seam.StatePlanned || planned.Summary == nil || planned.Summary.Totals.Add == 0 {
		t.Fatalf("the plan once waited on = %s, %+v; want planned, with additions", planned.State, planned.Summary)
	}
	if code, out := w.terrace("note", string(r.Code), "one VPC, as expected"); code != 0 || !strings.HasPrefix(out, "✓ note attached to "+string(r.Code)+" at ") {
		t.Errorf("terrace note = %d, %q", code, out)
	}
	code, out := w.terrace("show", string(r.Code), "--json")
	if shown := decode[runJSON](t, out); code != 0 || shown.Summary == nil || len(shown.Summary.Notes) != 1 {
		t.Errorf("terrace show --json = %d, %+v; want the run with its note", code, shown.Summary)
	}
	code, out = w.terrace("show", string(r.Code), stagingVPC, "--json")
	if code != 0 || !strings.Contains(out, `"resources"`) {
		t.Errorf("terrace show <code> <unit> --json = %d, %s", code, out)
	}
	code, out = w.terrace("runs", "--json")
	listed := decode[struct {
		Runs []runJSON `json:"runs"`
	}](t, out)
	if code != 0 || len(listed.Runs) != 1 || listed.Runs[0].Code != r.Code || listed.Runs[0].Summary != nil {
		t.Errorf("terrace runs --json = %d, %+v; want the plan, without its summary", code, listed)
	}
}

// 4.3.9: a plan with no changes closes done, with no next steps.
func TestE2EPlanWithoutChanges(t *testing.T) {
	w := newWorld(t, "applied")
	r := w.start("plan", stagingVPC)

	done := w.wait(r.Code, 0)

	if done.State != seam.StateDone || len(done.Next) != 0 {
		t.Errorf("a plan with no changes = %s, next %+v; want done, with no next", done.State, done.Next)
	}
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
}

// 4.4, 3.5.5: an apply in a tier that needs a person waits for the click,
// wait exiting 4; approved, it applies, and wait returns it done.
func TestE2EApplyApprovedThenApplied(t *testing.T) {
	w := newWorld(t, "fresh")
	r := w.start("apply", prodVPC)

	waiting := w.wait(r.Code, 4)
	if waiting.State != seam.StateWaiting || waiting.Needs != seam.NeedClick {
		t.Fatalf("the apply once waited on = %s needing %s; want waiting for the click", waiting.State, waiting.Needs)
	}
	w.approve(r.Code)

	if done := w.wait(r.Code, 0); done.State != seam.StateDone {
		t.Errorf("the apply once approved = %s, want done", done.State)
	}
}

// 3.4.5, 3.S5: a run rejected reads rejected, not cancelled, and wait
// exits 5.
func TestE2EReject(t *testing.T) {
	w := newWorld(t, "fresh")
	r := w.start("apply", prodVPC)
	w.wait(r.Code, 4)
	rec := w.record(r.Code)
	st, err := rec.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rec.Reject(t.Context(), st.Question, seam.ByYou, seam.ViaTerminal); err != nil {
		t.Fatal(err)
	}

	rejected := w.wait(r.Code, 5)

	if rejected.State != seam.StateRejected || len(rejected.Next) != 1 || rejected.Next[0].Command != "terrace apply "+prodVPC {
		t.Errorf("the rejected run = %s, next %+v; want rejected, and the apply again", rejected.State, rejected.Next)
	}
}

// 4.4.4: a question left past its plan's expiry expires, and wait exits 5.
func TestE2EExpiry(t *testing.T) {
	w := newWorld(t, "fresh")
	w.edit("terrace.hcl", `plan_expiry   = "1h"`, `plan_expiry   = "3s"`)
	r := w.start("apply", prodVPC)
	w.wait(r.Code, 4)

	if expired := w.wait(r.Code, 5); expired.State != seam.StateExpired {
		t.Errorf("the run past its expiry = %s, want expired", expired.State)
	}
}

// 4.8.2, 4.8.9, 3.1.15: a cancel while applying lets the running unit
// finish, then cancel returns the run's close, exiting 0.
func TestE2ECancelWhileApplying(t *testing.T) {
	w := newWorld(t, "fresh")
	hold := filepath.Join(w.dir, "tmp", "hold")
	w.switches = []string{"TERRACE_DEMO_HOLD=" + hold}
	r := w.start("apply", prodVPC)
	w.wait(r.Code, 4)
	if err := os.WriteFile(hold, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.approve(r.Code)
	w.until(r.Code, func(st record.RunState) bool { return st.State == seam.StateApplying })

	var (
		code int
		out  string
		done = make(chan struct{})
	)
	go func() {
		defer close(done)
		code, out = w.terrace("cancel", string(r.Code), "--json")
	}()
	w.until(r.Code, func(st record.RunState) bool { return st.State == seam.StateCancelling })
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	<-done

	if cancelled := decode[runJSON](t, out); code != 0 || cancelled.State != seam.StateCancelled || len(cancelled.Results) != 1 {
		t.Errorf("terrace cancel --json = %d, %+v; want 0, cancelled, with its unit's result", code, cancelled)
	}
}

// until polls the run's record until done says so of its state, for up to
// a minute.
func (w *world) until(code seam.Code, done func(record.RunState) bool) {
	w.t.Helper()
	rec := w.record(code)
	for range 600 {
		st, err := rec.State(w.t.Context())
		if err != nil {
			w.t.Fatal(err)
		}
		if done(st) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	w.t.Fatalf("run %s never came to the state the test waits for", code)
}

// 4.2.2, 3.S4: an apply over units another apply holds is refused, naming
// that run, with watch and cancel as its next steps, exiting 3.
func TestE2EOverlapRefused(t *testing.T) {
	w := newWorld(t, "fresh")
	first := w.start("apply", prodVPC)
	w.wait(first.Code, 4)

	code, out := w.terrace("apply", prodVPC, "--json")

	got := decode[refusal](t, out)
	if code != 3 || got.Error.Kind != errkind.KindOverlap || got.Error.Run == nil || got.Error.Run.Code != first.Code {
		t.Fatalf("the overlapping apply = %d, %+v; want 3, an overlap naming %s", code, got.Error, first.Code)
	}
	want := []string{"terrace watch " + string(first.Code), "terrace cancel " + string(first.Code)}
	if len(got.Error.Next) != 2 || got.Error.Next[0].Command != want[0] || got.Error.Next[1].Command != want[1] {
		t.Errorf("the overlap's next = %+v, want %v", got.Error.Next, want)
	}
}

// 3.4.16, 3.5.3, 3.5.4, 4.1.2: each refusal prints its error with its kind
// and exit status, and starts no run.
func TestE2ERefusals(t *testing.T) {
	tests := []struct {
		name  string
		setup func(w *world)
		args  []string
		kind  errkind.Kind
		code  int
	}{
		{"a tier that never allows it", nil, []string{"destroy", prodVPC}, errkind.KindNever, 3},
		{"no units under the target", func(w *world) {
			if err := os.Mkdir(filepath.Join(w.root, "empty"), 0o755); err != nil {
				w.t.Fatal(err)
			}
		}, []string{"plan", "empty"}, errkind.KindNoUnits, 3},
		{"signed-out credentials", func(w *world) {
			if err := os.WriteFile(filepath.Join(w.dir, "home", ".aws", "terrace-demo.json"), []byte(`{"signed_out": ["acme-prod"]}`), 0o600); err != nil {
				w.t.Fatal(err)
			}
		}, []string{"plan", prodVPC}, errkind.KindSignedOut, 3},
		{"the wrong account", func(w *world) {
			w.edit(filepath.Join("acme-prod", "account.hcl"), "111122223333", "777788889999")
		}, []string{"apply", prodVPC}, errkind.KindAccountMismatch, 3},
		{"a code no kept run has", nil, []string{"wait", "z9z9"}, errkind.KindNotFound, 2},
		{"the log as JSON", nil, []string{"show", "z9z9", "--log"}, errkind.KindUsage, 2},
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
			if _, listed := w.terrace("runs", "--json"); listed != "{\n  \"runs\": []\n}\n" {
				t.Errorf("a refusal left runs: %s", listed)
			}
		})
	}
}

// 4.6.6: a run whose process dies is closed as failed by the next command
// that reads it, saying what it was doing.
func TestE2ECrashClosedAsFailed(t *testing.T) {
	w := newWorld(t, "fresh")
	r := w.start("apply", prodVPC)
	w.wait(r.Code, 4)
	out, err := exec.CommandContext(t.Context(), "pgrep", "-f", "__run "+string(r.Code)+" ").Output()
	if err != nil {
		t.Fatalf("pgrep: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("pgrep found %q", out)
	}
	if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	w.until(r.Code, func(st record.RunState) bool { return !st.Live() })

	failed := w.wait(r.Code, 1)

	if failed.State != seam.StateFailed || failed.StoppedWhile != seam.StateWaiting {
		t.Errorf("the run whose process died = %s, stopped while %s; want failed, stopped while waiting", failed.State, failed.StoppedWhile)
	}
}
