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
