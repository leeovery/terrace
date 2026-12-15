//go:build integration

package main

import (
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/seam"
)

// The agent's side end to end: terrace init in a demo world's estate,
// the agent's approve refused, and the hook terrace 0.3.0 wired letting
// every call through, each run as the agent runs it, with no terminal.

// 0.3.0's Claude Code wiring, as terrace claude wrote it, with a rule of
// the estate's own beside it.
const wired = `{
  "permissions": {
    "ask": ["Bash(git status)", "Bash(terrace approve *)", "Edit(/terrace.hcl)", "Edit(/.claude/settings.json)", "Edit(/.claude/settings.local.json)"]
  },
  "hooks": {
    "PreToolUse": [{"matcher": "Bash|Monitor", "hooks": [{"type": "command", "command": "terrace hook || exit 2", "onFailure": "block"}]}]
  }
}
`

// terrace init in the estate keeps its terrace.hcl, adds terrace's
// section to a new CLAUDE.md, and takes 0.3.0's wiring out of its
// settings, keeping the estate's own rule; run again, it keeps all it
// wrote and changes nothing.
func TestE2EInitSetsTheEstateUp(t *testing.T) {
	w := newWorld(t, "fresh")
	settings := filepath.Join(w.root, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(wired), 0o644); err != nil {
		t.Fatal(err)
	}

	code, out := w.terrace("init")

	for _, want := range []string{
		"\n  kept     terrace.hcl            the repo's own policy, left as it is\n",
		"\n  wrote    CLAUDE.md              a new file, with terrace's section",
		"\n  removed  .claude/settings.json  terrace 0.3.0's hook and 4 ask rules\n",
	} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("terrace init = %d, %q; want 0, and %q", code, out, want)
		}
	}
	first, err := os.ReadFile(settings)
	if err != nil || strings.Contains(string(first), "terrace") || !strings.Contains(string(first), `"Bash(git status)"`) {
		t.Errorf("the settings once set up =\n%s\n%v; want the estate's rule alone", first, err)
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

// The hook 0.3.0 wired lets every call through: it reads the call, says
// nothing and exits 0, even on a raw apply 0.3.0 refused.
func TestE2EThe03HookLetsEveryCallThrough(t *testing.T) {
	w := newWorld(t, "fresh")
	call, err := json.Marshal(map[string]any{
		"session_id": "4f1c2a9e", "cwd": w.root, "hook_event_name": "PreToolUse", "tool_name": "Bash",
		"tool_input": map[string]any{"command": "terragrunt apply", "description": "Apply it"},
	})
	if err != nil {
		t.Fatal(err)
	}

	got := w.invokeOn(string(call), "hook")

	if got.err != nil || got.code != 0 || got.stdout != "" || got.stderr != "" {
		t.Errorf("terrace hook = %d, %q, %q, %v; want 0 and nothing written", got.code, got.stdout, got.stderr, got.err)
	}
}
