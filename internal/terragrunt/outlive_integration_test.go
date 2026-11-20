//go:build integration

package terragrunt_test

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"flag"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/git/gittest"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/terragrunt"
)

// applyParent has the test binary play the parent of
// TestApplyRunsToItsEndOnceTerraceHasDied, in the folder it names.
var applyParent = flag.String("terragrunt.apply-parent", "", "play the parent that dies mid-apply, in this folder")

// parentBrief is what the test hands the parent: the estate's root, the
// unit to apply, and the environment its runs are cleaned from.
type parentBrief struct {
	Root    string   `json:"root"`
	Unit    string   `json:"unit"`
	Environ []string `json:"environ"`
}

// A run's process can die mid-apply, a crash or a kill: Terragrunt, and
// the OpenTofu it runs, run on to the end, as their output goes to the
// run's log, a file, which never loses its reader. Through a pipe each
// would die at its next line, OpenTofu mid-apply, leaving its state's lock
// held and the resource half made. The parent, this test binary run
// again, dies once the resource's local-exec says its first line, and the
// lines it says after, each a second apart, are Terragrunt's next and
// OpenTofu's.
func TestApplyRunsToItsEndOnceTerraceHasDied(t *testing.T) {
	if *applyParent != "" {
		applyUntilKilled(t, *applyParent)
		return
	}
	d := newDemo(t, "fresh")
	writeScratch(t, d, map[string]string{"slow": ""})
	unitDir := filepath.Join(d.root, "scratch", "slow")
	writeFile(t, filepath.Join(unitDir, "main.tf"),
		"resource \"terraform_data\" \"x\" {\n  input = \"x\"\n  provisioner \"local-exec\" {\n"+
			"    command = \"for i in 1 2 3 4 5; do echo tick $i; sleep 1; done\"\n  }\n}\n")
	units := d.discover(t, d.client(), terragrunt.DiscoverInput{Target: mustPath(t, "scratch/slow")})
	dir := gittest.TempDir(t)
	brief, err := json.Marshal(parentBrief{Root: d.root, Unit: units[0].Path.String(), Environ: d.env})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "brief.json"), string(brief))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	parent := exec.CommandContext(t.Context(), exe, "-test.run=^TestApplyRunsToItsEndOnceTerraceHasDied$", "-terragrunt.apply-parent="+dir)
	parent.Env = d.env
	var said bytes.Buffer
	parent.Stdout, parent.Stderr = &said, &said
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	var group []byte
	midApply := eventually(2*time.Minute, func() bool {
		_, tickErr := os.Stat(filepath.Join(dir, "provisioning"))
		group, err = os.ReadFile(filepath.Join(dir, "group"))
		return tickErr == nil && err == nil
	})
	_ = parent.Process.Kill()
	_ = parent.Wait() // killed: its status says nothing
	if !midApply {
		t.Fatalf("the parent's apply never reached the resource's local-exec:\n%s", said.String())
	}
	pgid, err := strconv.Atoi(string(group))
	if err != nil {
		t.Fatalf("Terragrunt's group %q: %v", group, err)
	}
	var ended bool
	t.Cleanup(func() {
		if !ended {
			_ = syscall.Kill(-pgid, syscall.SIGKILL) // a group the test gave up on, which holds its id while it's there
		}
	})

	ended = eventually(2*time.Minute, func() bool { return errors.Is(syscall.Kill(-pgid, 0), syscall.ESRCH) })

	if !ended {
		t.Fatalf("Terragrunt's group %d still running 2m after its parent died", pgid)
	}
	if locks := namedBelow(t, unitDir, ".terraform.tfstate.lock.info"); len(locks) != 0 {
		t.Errorf("the unit's apply ended leaving its state locked by %q, want no lock", locks)
	}
	states := namedBelow(t, unitDir, "terraform.tfstate")
	if len(states) != 1 {
		t.Fatalf("the unit's apply ended leaving states %q, want one", states)
	}
	if created := stateResources(t, states[0]); !slices.Contains(created, "terraform_data.x") {
		t.Errorf("the unit's state holds %q, want terraform_data.x created", created)
	}
	log, err := os.ReadFile(filepath.Join(dir, "log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"(local-exec): tick 5", "terraform_data.x: Creation complete", "Apply complete!", "Run Summary"} {
		if !strings.Contains(string(log), want) {
			t.Errorf("the run's log holds no %q, want the whole run:\n%s", want, log)
		}
	}
}

// applyUntilKilled plays the parent: it applies the unit dir/brief.json
// names through a client of its own, its log dir/log, writing Terragrunt's
// group to dir/group as it starts and dir/provisioning as the resource's
// local-exec says its first line, until the test kills it.
func applyUntilKilled(t *testing.T, dir string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "brief.json"))
	if err != nil {
		t.Fatal(err)
	}
	var brief parentBrief
	if err := json.Unmarshal(b, &brief); err != nil {
		t.Fatal(err)
	}
	log, err := os.OpenFile(filepath.Join(dir, "log"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	slow := mustPath(t, brief.Unit)
	group := func(s runner.Started) {
		written := filepath.Join(dir, "group.tmp")
		if err := os.WriteFile(written, []byte(strconv.Itoa(s.Group)), 0o600); err == nil {
			_ = os.Rename(written, filepath.Join(dir, "group")) // a group file missing fails the test
		}
	}
	provisioning := func(e terragrunt.Event) {
		if e.Unit == slow && e.Command == "apply" && strings.Contains(e.Text, "(local-exec): tick 1") {
			_ = os.WriteFile(filepath.Join(dir, "provisioning"), nil, 0o600) // a mark missing fails the test
		}
	}
	c := terragrunt.Client{Runner: runner.Exec{}, Environ: brief.Environ}

	_, _ = c.Apply(t.Context(), terragrunt.ApplyInput{ // killed before it returns
		Root: brief.Root, Units: []terragrunt.Unit{{Path: slow}}, Dir: filepath.Join(dir, "run"),
		Events: provisioning, LogFile: log, OnStart: group, Verb: config.VerbApply,
	})
}

// namedBelow are the files named name in dir or below it, as in the
// Terragrunt cache a unit's OpenTofu runs in.
func namedBelow(t *testing.T, dir, name string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err == nil && e.Name() == name {
			found = append(found, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// stateResources are the resources the OpenTofu state at path holds, as
// type.name.
func stateResources(t *testing.T, path string) []string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Resources []struct {
			Type string `json:"type"`
			Name string `json:"name"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(b, &state); err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var names []string
	for _, r := range state.Resources {
		names = append(names, r.Type+"."+r.Name)
	}
	return names
}

// eventually reports whether cond holds within d, asked every few
// milliseconds: what it waits on is another process, which no bubble's
// clock can drive.
func eventually(d time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
	return true
}
