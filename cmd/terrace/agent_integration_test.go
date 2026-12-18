//go:build integration

package main

import (
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/git/gittest"
	"github.com/leeovery/terrace/internal/guide"
	"github.com/leeovery/terrace/internal/seam"
)

// The agent's side end to end: terrace init in a demo world's estate, and
// the agent's approve refused, each run as the agent runs it, with no
// terminal.

// terrace init in the estate keeps its terrace.hcl and adds terrace's
// section to a new CLAUDE.md; run again, it keeps all it wrote and
// changes nothing.
func TestE2EInitSetsTheEstateUp(t *testing.T) {
	w := newWorld(t, "fresh")

	code, out := w.terrace("init")

	for _, want := range []string{
		"\n  kept   terrace.hcl  the repo's own policy, left as it is\n",
		"\n  wrote  CLAUDE.md    a new file, with terrace's section",
	} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("terrace init = %d, %q; want 0, and %q", code, out, want)
		}
	}
	memory, err := os.ReadFile(filepath.Join(w.root, "CLAUDE.md"))
	if err != nil || !strings.HasPrefix(string(memory), "## Infrastructure with terrace\n") {
		t.Errorf("CLAUDE.md = %q, %v; want terrace's section", memory, err)
	}

	code, out = w.terrace("init")

	if want := "\n  kept  CLAUDE.md    already has terrace's section, left as it is\n"; code != 0 || !strings.HasSuffix(out, want) {
		t.Errorf("terrace init again = %d, %q; want 0, ending %q", code, out, want)
	}
	if again, err := os.ReadFile(filepath.Join(w.root, "CLAUDE.md")); err != nil || string(again) != string(memory) {
		t.Errorf("CLAUDE.md after init again = %q, %v; want it as it was", again, err)
	}
}

// The agent never approves: its approve of a waiting run, in text or
// --json, is refused, exit 3, naming the command that has the person
// approve; and the run keeps waiting.
func TestE2EAgentsApproveIsRefused(t *testing.T) {
	w := newWorld(t, "fresh")
	r := w.start("apply", prodVPC)
	w.asked(r.Code, 1)

	got := w.invoke("approve", string(r.Code))
	asJSON := w.invoke("approve", string(r.Code), "--json")

	if watch := "terrace watch " + string(r.Code); got.code != 3 || !strings.Contains(got.stderr, "only a person approves a run, in their own terminal") || !strings.Contains(got.stderr, watch) {
		t.Errorf("terrace approve = %d, %q; want 3, naming %s", got.code, got.stderr, watch)
	}
	var doc struct {
		Error struct {
			Kind   string `json:"kind"`
			Reason string `json:"reason"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(asJSON.stdout), &doc); err != nil || asJSON.code != 3 || doc.Error.Kind != "never" || doc.Error.Reason != "needs_a_person" {
		t.Errorf("terrace approve --json = %d, %q, %v; want 3, kind never, reason needs_a_person", asJSON.code, asJSON.stdout, err)
	}
	if again := w.asked(r.Code, 1); again.State != seam.StateWaiting {
		t.Errorf("the run after approve = %s, want still waiting", again.State)
	}
}

// terrace agent, in the estate, says where it stands before the guide,
// from the estate's terrace.hcl, git and its runs: its tiers, and a run
// waiting for the user; then the guide, unchanged.
func TestE2EAgentSaysWhereTheEstateStands(t *testing.T) {
	w := newWorld(t, "fresh")
	r := w.start("apply", prodVPC)
	w.asked(r.Code, 1)

	code, out := w.terrace("agent")

	for _, want := range []string{
		"# This folder, as terrace reads it\n\nThis folder is the estate's root: it holds `terrace.hcl`.",
		"\n- `production`, units matching `*/production/**`: apply waits for the user's approval, then their delete sign-in where it deletes or replaces; destroy never runs here.\n",
		"\n- `legacy`, units matching `*/legacy/**`: apply and destroy never run here. Plans run with `-lock=false`.\n",
		"\n## Runs going or waiting for the user\n\n- `" + string(r.Code) + "` apply `" + prodVPC + "`: waits for the user's approval",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("terrace agent = %q; want %q in it", out, want)
		}
	}
	if code != 0 || !strings.HasSuffix(out, "\n\n"+guide.Agent()) {
		t.Errorf("terrace agent = %d, %q; want 0, ending in the guide", code, out)
	}
}

// terrace agent in a fresh git repo, with no terrace.hcl, says terrace
// takes the work tree's top as the estate, and writes nothing: no state
// folder is made.
func TestE2EAgentInAFreshGitRepoWritesNothing(t *testing.T) {
	bin := once(t, "terrace", buildTerrace)
	dir := gittest.TempDir(t)
	env := gittest.Env(t)
	gittest.Run(t, env, dir, "init", "-q")
	state := filepath.Join(gittest.TempDir(t), "state")
	cmd := exec.CommandContext(t.Context(), bin, "agent")
	cmd.Dir = dir
	cmd.Env = append([]string{"PATH=/usr/bin:/bin", "XDG_STATE_HOME=" + state}, env...)

	out, err := cmd.Output()

	want := "# This folder, as terrace reads it\n\nThere's no `terrace.hcl` at or above this folder, or below it in this git work tree. " +
		"terrace takes the work tree's top, this folder, as the estate, with no policy, so every apply and destroy waits for the user's approval."
	if err != nil || !strings.HasPrefix(string(out), want) || !strings.HasSuffix(string(out), "\n\n"+guide.Agent()) {
		t.Errorf("terrace agent = %v, %q; want it to begin %q, and end in the guide", err, out, want)
	}
	if _, err := os.Lstat(state); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the state folder after terrace agent = %v; want it absent", err)
	}
}
