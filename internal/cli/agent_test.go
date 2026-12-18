package cli_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/guide"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// estateRecords finds the repo on disk, as the app does, its runs those
// kept in store; or, where failed is set, fails to open them with it.
type estateRecords struct {
	finder runs.Opener
	store  *record.Store
	failed error
}

func (e estateRecords) Locate(ctx context.Context, cwd string) (runs.Repo, error) {
	return e.finder.Locate(ctx, cwd)
}

func (e estateRecords) Open(ctx context.Context, cwd string) (runs.Repo, error) {
	if e.failed != nil {
		return runs.Repo{}, e.failed
	}
	r, err := e.Locate(ctx, cwd)
	r.Store = e.store
	return r, err
}

func (e estateRecords) OpenExisting(ctx context.Context, cwd string) (runs.Repo, error) {
	return e.Open(ctx, cwd)
}

// tiered is a terrace.hcl with tiers: in file order, one whose destroy
// never runs, one waiting for both verbs, one allowing an apply with two
// globs, one allowing both, and one taking plan arguments; each but the
// last naming a delete sign-in.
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

tier "shared" {
  match         = ["*/shared/**"]
  apply         = "human"
  destroy       = "human"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
  delete_signin = "{account}-delete"
}

tier "staging" {
  match         = ["*/staging/**", "*/preview/**"]
  apply         = "allow"
  destroy       = "human"
  plan_profile  = "{account}"
  apply_profile = "{account}-apply"
  delete_signin = "{account}-delete"
}

tier "sandbox" {
  match         = ["*/sandbox/**"]
  apply         = "allow"
  destroy       = "allow"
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

// gitFails is a work tree whose git fails, as it does in a repo another
// user owns.
func gitFails(dir string) workTree {
	return workTree{failed: &git.Error{
		Dir: dir, Args: []string{"rev-parse", "--show-toplevel", "--git-common-dir"},
		Stderr: "fatal: detected dubious ownership in repository at '" + dir + "'", Err: errors.New("exit status 128"),
	}}
}

// unlistable is a store in the state folder dir whose runs can't be
// listed: its runs folder can't be read.
func unlistable(w *world, dir string) *record.Store {
	w.t.Helper()
	s, err := record.Open(record.Config{
		Dir: dir, Identity: repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()},
		Now: w.clock.Now, Host: here, LongestPlanExpiry: config.DefaultPlanExpiry,
	})
	if err != nil {
		w.t.Fatal(err)
	}
	runsDir, err := filepath.Glob(filepath.Join(dir, "*", "runs"))
	if err != nil || len(runsDir) != 1 {
		w.t.Fatalf("the store's runs folder = %v, %v", runsDir, err)
	}
	if err := os.Chmod(runsDir[0], 0); err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = os.Chmod(runsDir[0], 0o700) })
	return s
}

// Decision D7d9w9: terrace agent says where the folder it runs in stands,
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
		{name: "no-tiers", tree: inWorkTree, conf: "default {\n  apply   = \"allow\"\n  destroy = \"human\"\n}\n"},
		{name: "runs", tree: inWorkTree, conf: tiered, cwd: []string{"acme-prod"}, arrange: func(w *world, _ string) {
			w.start(started(config.VerbPlan), seam.RunFinished{End: seam.StateFailed, Round: 1, Rounds: 1})
			w.clock.set(epoch.Add(time.Minute))
			w.waiting(seam.NeedClickAndSignin)
			w.clock.set(epoch.Add(2 * time.Minute))
			w.start(stagingApply(), seam.ApplyStarted{Round: 1}, seam.Progress{Phase: seam.PhaseApply, Round: 1, Done: 1, Total: 2, Running: 1})
			w.clock.set(epoch.Add(5 * time.Minute))
		}},
		{name: "planned", tree: inWorkTree, conf: tiered, arrange: func(w *world, _ string) {
			w.planned(seam.NeedClick)
		}},
		{name: "state-folder-unusable", tree: inWorkTree, conf: tiered, arrange: func(w *world, _ string) {
			r := w.records.(estateRecords)
			r.failed = fmt.Errorf("open run records: %w", &record.StateFolderError{Dir: "/Volumes/share/state/terrace", FileSystem: "smbfs"})
			w.records = r
		}},
		{name: "runs-unlisted", tree: inWorkTree, conf: tiered, arrange: func(w *world, dir string) {
			r := w.records.(estateRecords)
			r.store = unlistable(w, filepath.Join(dir, "state"))
			w.records = r
		}},
		{name: "no-config", tree: inWorkTree},
		{name: "no-config-below-top", tree: inWorkTree, cwd: []string{"modules", "network"}},
		{name: "config-below", tree: inWorkTree, arrange: func(w *world, dir string) {
			writeFile(w.t, filepath.Join(dir, "estates", "acme", "terrace.hcl"), tiered)
			writeFile(w.t, filepath.Join(dir, "estates", "acme-old", "terrace.hcl"), tiered)
		}},
		{name: "broken-config", tree: inWorkTree, conf: "tier \"production\" {\n  apply = \"sometimes\"\n"},
		{name: "nested-config", tree: inWorkTree, conf: tiered, cwd: []string{"acme"}, arrange: func(w *world, dir string) {
			writeFile(w.t, filepath.Join(dir, "acme", "terrace.hcl"), tiered)
		}},
		{name: "git-fails", tree: gitFails},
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
			golden(t, filepath.Join("agent", tt.name+".txt"), strings.ReplaceAll(section, dir, "<dir>"))
		})
	}
}

// inState is the arrange of inEveryState's run in state.
func inState(t *testing.T, state seam.State) func(w *world) *record.Run {
	t.Helper()
	for _, s := range inEveryState {
		if s.state == state {
			return s.arrange
		}
	}
	t.Fatalf("no run in state %s", state)
	return nil
}

// signInUnset is a question of run's whose delete sign-in wasn't set up.
func signInUnset(w *world, ev seam.RunStarted) *record.Run {
	sum := seam.Summary{Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: epoch.Add(time.Hour), Needs: seam.NeedClickAndSignin, Units: changes(), Applies: []unit.Path{vpc, database}}
	return w.start(ev, sum, seam.ApprovalWaiting{Round: 1, Needs: sum.Needs, ExpiresAt: sum.ExpiresAt, SignInMissing: true})
}

// Each run going or waiting is worded for the agent: what it waits on the
// user for, or what it's doing.
func TestAgentWordsEachRunForTheAgent(t *testing.T) {
	const at = "`k7f2` apply `acme-prod/production`: "
	tests := []struct {
		name    string
		arrange func(w *world) *record.Run
		want    string
	}{
		{"waiting for a login", func(w *world) *record.Run { return heldFor(w.t, w, "acme-prod-apply") }, at + "approved, and waits for the user to log in"},
		{"waiting for the delete sign-in", inState(t, seam.StateSigningIn), at + "approved, and waits for the user's delete sign-in"},
		{"waiting, its sign-in unset", func(w *world) *record.Run { return signInUnset(w, started(config.VerbApply)) },
			at + "can't be approved: its delete sign-in wasn't set up"},
		{"planned, its sign-in unset", func(w *world) *record.Run { return signInUnset(w, started(config.VerbPlan)) },
			"`k7f2` plan `acme-prod/production`: planned; it can't be approved: its delete sign-in wasn't set up"},
		{"cancelling", inState(t, seam.StateCancelling), at + "cancelling, once the units already running finish"},
		{"a record that can't be read", func(w *world) *record.Run { return noStart(w.t, w.start(started(config.VerbApply))) },
			"`k7f2`: its record can't be read"},
		{"planning", inState(t, seam.StatePlanning), at + "planning"},
		{"applying", inState(t, seam.StateApplying), at + "applying"},
		{"destroying", inState(t, seam.StateDestroying), "`k7f2` destroy `acme-prod/production`: destroying"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, _ := inEstate(t, inWorkTree, tiered)
			tt.arrange(w)

			_, stdout, _ := w.terrace("agent")

			if want := "## Runs going or waiting for the user\n\n- " + tt.want + "\n\n"; !strings.Contains(stdout, want) {
				t.Errorf("terrace agent = %q; want %q in it", stdout, want)
			}
		})
	}
}

// In an estate with no runs kept, terrace agent makes no state folder,
// and lists no runs.
func TestAgentMakesNoStateFolder(t *testing.T) {
	w, _ := inEstate(t, inNoWorkTree, tiered)
	state := filepath.Join(t.TempDir(), "state")
	w.records = runs.Opener{
		Finder:  w.records.(estateRecords).finder.Finder,
		Records: record.Config{Dir: state, Now: w.clock.Now, Host: here},
	}

	code, stdout, _ := w.terrace("agent")

	if code != 0 || !strings.Contains(stdout, "\n## Tiers\n") || strings.Contains(stdout, "## Runs") {
		t.Errorf("terrace agent = %d, %q; want 0, the tiers, and no runs", code, stdout)
	}
	if _, err := os.Lstat(state); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the state folder after terrace agent = %v; want it absent", err)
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
