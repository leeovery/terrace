package cli_test

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/guide"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
)

// estateRecords finds the repo on disk, as the app does, its runs the
// world's own.
type estateRecords struct {
	finder runs.Opener
	store  *record.Store
}

func (e estateRecords) Locate(ctx context.Context, cwd string) (runs.Repo, error) {
	return e.finder.Locate(ctx, cwd)
}

func (e estateRecords) Open(ctx context.Context, cwd string) (runs.Repo, error) {
	r, err := e.Locate(ctx, cwd)
	r.Store = e.store
	return r, err
}

// tiered is a terrace.hcl with tiers, one naming a delete sign-in and one
// plan arguments.
const tiered = `default {
  apply   = "human"
  destroy = "human"
}

tier "production" {
  match         = ["*/production/**"]
  apply         = "human"
  destroy       = "never"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
  delete_signin = "{account}-delete"
}

tier "staging" {
  match         = ["*/staging/**", "*/sandbox/**"]
  apply         = "allow"
  destroy       = "human"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
  delete_signin = "{account}-delete"
}

tier "legacy" {
  match     = ["*/legacy/**"]
  apply     = "never"
  destroy   = "never"
  plan_args = ["-lock=false"]
}

account_guard {
  file      = "account.hcl"
  attribute = "locals.account_id"
}
`

// stagingApply is an apply of two units in a tier that allows it.
func stagingApply() seam.RunStarted {
	return seam.RunStarted{
		Verb: config.VerbApply, Target: path("acme-staging/staging"), By: seam.ByAgent, Tier: "staging",
		Levels: seam.TierLevels{Apply: config.LevelAllow, Destroy: config.LevelHuman},
		Units: []seam.Unit{
			{Path: path("acme-staging/staging/queue/worker"), Name: "queue/worker"},
			{Path: path("acme-staging/staging/queue/dlq"), Name: "queue/dlq"},
		},
		Count: 2,
	}
}

// inEstate is a world whose repo is on disk in tree, its terrace.hcl
// config where it's given, the agent in cwd below the repo's folder, HOME
// and the state folder its own.
func inEstate(t *testing.T, tree func(string) workTree, conf string, cwd ...string) (*world, string) {
	t.Helper()
	w := newWorld(t)
	dir := w.onDisk(tree, cwd...)
	w.records = estateRecords{finder: w.records.(runs.Opener), store: w.store}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	w.env = map[string]string{"HOME": home}
	if conf != "" {
		writeFile(t, filepath.Join(dir, "terrace.hcl"), conf)
	}
	return w, dir
}

// Decision D7d9w9: terrace agent says where the estate it runs in stands,
// from terrace.hcl, git and its runs alone, before the guide, which
// follows it unchanged; and it never fails.
func TestAgentSaysWhereTheEstateStands(t *testing.T) {
	tests := []struct {
		name string
		tree func(string) workTree
		conf string
		cwd  []string
		// arrange, where set, adds to the world, whose folder is dir.
		arrange func(w *world, dir string)
	}{
		{name: "tiers", tree: inWorkTree, conf: tiered},
		{name: "runs", tree: inWorkTree, conf: tiered, cwd: []string{"acme-prod"}, arrange: func(w *world, _ string) {
			w.start(started(config.VerbPlan), seam.RunFinished{End: seam.StateFailed, Round: 1, Rounds: 1})
			w.clock.set(epoch.Add(time.Minute))
			w.waiting(seam.NeedClickAndSignin)
			w.clock.set(epoch.Add(2 * time.Minute))
			w.start(stagingApply(), seam.ApplyStarted{Round: 1}, seam.Progress{Phase: seam.PhaseApply, Round: 1, Done: 1, Total: 2, Running: 1})
			w.clock.set(epoch.Add(5 * time.Minute))
		}},
		{name: "no-config", tree: inWorkTree},
		{name: "config-below", tree: inWorkTree, arrange: func(w *world, dir string) {
			writeFile(w.t, filepath.Join(dir, "estates", "acme", "terrace.hcl"), tiered)
			writeFile(w.t, filepath.Join(dir, "estates", "acme-old", "terrace.hcl"), tiered)
		}},
		{name: "broken-config", tree: inWorkTree, conf: "tier \"production\" {\n  apply = \"sometimes\"\n"},
		{name: "outside-git", tree: inNoWorkTree},
		{name: "folder-unreadable", tree: inNoWorkTree, arrange: func(w *world, _ string) {
			w.cwdErr = errors.New("getwd: no such file or directory")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, dir := inEstate(t, tt.tree, tt.conf, tt.cwd...)
			if tt.arrange != nil {
				tt.arrange(w, dir)
			}

			code, stdout, stderr := w.terrace("agent")

			section, isGuide := strings.CutSuffix(stdout, "\n"+guide.Agent())
			if code != 0 || stderr != "" || !isGuide {
				t.Fatalf("terrace agent = %d, stderr %q, stdout %q; want 0, and the guide after the section", code, stderr, stdout)
			}
			golden(t, filepath.Join("agent", tt.name+".txt"), section)
		})
	}
}

// The guide follows the section whole, as the binary holds it, after a
// blank line.
func TestAgentPrintsTheGuideUnchangedAfterTheSection(t *testing.T) {
	w, _ := inEstate(t, inWorkTree, tiered)

	_, stdout, _ := w.terrace("agent")

	if _, after, found := strings.Cut(stdout, "\n\n# terrace: the agent's guide\n"); !found || "# terrace: the agent's guide\n"+after != guide.Agent() {
		t.Errorf("terrace agent = %q; want the guide, unchanged, after the section", stdout)
	}
}
