//go:build integration

package git_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/git/gittest"
)

// rootSpecs are the pathspecs of the guarded files of a root at infra,
// below the top of its work tree, case folded.
var rootSpecs = []string{":(top,icase)infra/terrace.hcl", ":(top,icase)infra/.claude/settings.json", ":(top,icase)infra/.claude/settings.local.json"}

// guardedWork is a work tree whose root, infra, is below its top: main
// guards, the branch loose loosens terrace.hcl, spelled Terrace.hcl, the
// branch local moves the settings to the local settings, which git would
// read as a rename, and the work tree loosens the settings. It's asked
// from a folder below the root.
func guardedWork(t *testing.T) (env []string, top, below string) {
	t.Helper()
	env = gittest.Env(t)
	top = gittest.TempDir(t)
	root := filepath.Join(top, "infra")
	below = filepath.Join(root, "live")
	newRepo(t, env, top)
	commit := func(msg string) {
		gittest.Run(t, env, top, "add", "-A")
		gittest.Run(t, env, top, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "-m", msg)
	}
	writeFile(t, filepath.Join(root, "terrace.hcl"), "tier {}\n")
	writeFile(t, filepath.Join(root, ".claude", "settings.json"), "{}\n")
	writeFile(t, filepath.Join(below, "main.tf"), "\n")
	commit("guard")
	gittest.Run(t, env, top, "checkout", "-q", "-b", "loose")
	gittest.Run(t, env, top, "mv", "infra/terrace.hcl", "infra/Terrace.hcl")
	writeFile(t, filepath.Join(root, "Terrace.hcl"), "tier { allow = true }\n")
	commit("loosen")
	gittest.Run(t, env, top, "checkout", "-q", "-b", "local", "main")
	gittest.Run(t, env, top, "mv", "infra/.claude/settings.json", "infra/.claude/settings.local.json")
	commit("localise")
	gittest.Run(t, env, top, "checkout", "-q", "main")
	writeFile(t, filepath.Join(root, ".claude", "settings.json"), `{"disableAllHooks": true}`+"\n")
	return env, top, below
}

// TestQuestionsAskRealGit pins each question against real git, asked from
// a folder below the root: a move across a range, two dots or three, a
// file spelled in another case among them; the work tree's changes; and a
// name git doesn't know, which fails.
func TestQuestionsAskRealGit(t *testing.T) {
	env, _, below := guardedWork(t)
	c := gittest.Client(env)
	tests := []struct {
		name string
		ask  func() ([]string, error)
		want []string
	}{
		{"a move to a branch", func() ([]string, error) { return c.Differs(t.Context(), below, "HEAD..loose", rootSpecs) },
			[]string{"infra/Terrace.hcl", "infra/terrace.hcl"}},
		{"a merge of a branch", func() ([]string, error) { return c.Differs(t.Context(), below, "HEAD...loose", rootSpecs) },
			[]string{"infra/Terrace.hcl", "infra/terrace.hcl"}},
		{"a move to where HEAD stands", func() ([]string, error) { return c.Differs(t.Context(), below, "HEAD..main", rootSpecs) },
			nil},
		{"a move across a rename, both its files", func() ([]string, error) {
			return c.Differs(t.Context(), below, "HEAD..local", rootSpecs)
		}, []string{"infra/.claude/settings.json", "infra/.claude/settings.local.json"}},
		{"the work tree's changes", func() ([]string, error) { return c.Changed(t.Context(), below, "HEAD", rootSpecs) },
			[]string{"infra/.claude/settings.json"}},
		{"any guarded file of the work tree", func() ([]string, error) {
			return c.Differs(t.Context(), below, "HEAD..loose", []string{":(top,glob,icase)**/terrace.hcl", ":(top,glob,icase)**/.claude/settings*.json"})
		}, []string{"infra/Terrace.hcl", "infra/terrace.hcl"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.ask()
			if err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("%s = %q, %v, want %q", tt.name, got, err, tt.want)
			}
		})
	}
	if _, err := c.Differs(t.Context(), below, "HEAD..no-such-branch", rootSpecs); err == nil {
		t.Error("Differs(HEAD..no-such-branch) = nil error, want git's failure")
	}
}

// TestChangedLeavesTheIndexAlone pins that asking about the work tree
// writes nothing of git's, and names a file by its content: one whose
// times alone changed doesn't have git refresh its index, and isn't
// named, from HEAD or the index; one whose content changed is.
func TestChangedLeavesTheIndexAlone(t *testing.T) {
	env, top, below := guardedWork(t)
	index := filepath.Join(top, ".git", "index")
	before, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	later := before.ModTime().Add(2 * time.Second)
	if err := os.Chtimes(filepath.Join(top, "infra", "terrace.hcl"), later, later); err != nil {
		t.Fatal(err)
	}
	c := gittest.Client(env)

	changed, err := c.Changed(t.Context(), below, "HEAD", rootSpecs)
	if want := []string{"infra/.claude/settings.json"}; err != nil || !slices.Equal(changed, want) {
		t.Errorf("Changed(HEAD) = %q, %v, want %q", changed, err, want)
	}
	unstaged, err := c.Unstaged(t.Context(), below, rootSpecs)
	if want := []string{"infra/.claude/settings.json"}; err != nil || !slices.Equal(unstaged, want) {
		t.Errorf("Unstaged = %q, %v, want %q", unstaged, err, want)
	}

	after, err := os.Stat(index)
	if err != nil || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("the index after Changed = %v, %v, want it as it was, %v", after.ModTime(), err, before.ModTime())
	}
}

// TestUnstagedNamesWhatTheIndexDoesNotHold pins that a change staged is
// none of Unstaged's, though still one of Changed's from HEAD; and a file
// gone from the work tree is one.
func TestUnstagedNamesWhatTheIndexDoesNotHold(t *testing.T) {
	env, top, below := guardedWork(t)
	gittest.Run(t, env, top, "add", "infra/.claude/settings.json")
	if err := os.Remove(filepath.Join(top, "infra", "terrace.hcl")); err != nil {
		t.Fatal(err)
	}
	c := gittest.Client(env)

	unstaged, err := c.Unstaged(t.Context(), below, rootSpecs)
	if want := []string{"infra/terrace.hcl"}; err != nil || !slices.Equal(unstaged, want) {
		t.Errorf("Unstaged = %q, %v, want %q", unstaged, err, want)
	}
	changed, err := c.Changed(t.Context(), below, "HEAD", rootSpecs)
	if want := []string{"infra/.claude/settings.json", "infra/terrace.hcl"}; err != nil || !slices.Equal(changed, want) {
		t.Errorf("Changed(HEAD) = %q, %v, want %q", changed, err, want)
	}
}

// TestIsCommitOfAStashsUntrackedFiles pins that a stash made without -u
// has no third parent, which IsCommit tells, and one made with it has.
func TestIsCommitOfAStashsUntrackedFiles(t *testing.T) {
	env, top, below := guardedWork(t)
	c := gittest.Client(env)
	gittest.Run(t, env, top, "stash", "-q")

	if got, err := c.IsCommit(t.Context(), below, "stash@{0}^3"); got || err != nil {
		t.Errorf("IsCommit(stash@{0}^3) of a plain stash = %v, %v, want false", got, err)
	}
	writeFile(t, filepath.Join(top, "infra", ".claude", "settings.local.json"), "{}\n")
	gittest.Run(t, env, top, "stash", "-q", "-u")
	if got, err := c.IsCommit(t.Context(), below, "stash@{0}^3"); !got || err != nil {
		t.Errorf("IsCommit(stash@{0}^3) of a stash with -u = %v, %v, want true", got, err)
	}
}

// TestRebasesReadsRealGitsConfig pins that a pull takes what it pulls as
// git's config says: a merge where nothing's set, a rebase where
// pull.rebase is, and a merge where the branch's own setting says so.
func TestRebasesReadsRealGitsConfig(t *testing.T) {
	env, top, below := guardedWork(t)
	c := gittest.Client(env)
	rebases := func() bool {
		t.Helper()
		got, err := c.Rebases(t.Context(), below, "HEAD")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if rebases() {
		t.Error("Rebases with nothing set = true, want false")
	}
	gittest.Run(t, env, top, "config", "pull.rebase", "merges")
	if !rebases() {
		t.Error("Rebases with pull.rebase merges = false, want true")
	}
	gittest.Run(t, env, top, "config", "branch.main.rebase", "false")
	if rebases() {
		t.Error("Rebases with the branch's own rebase false = true, want false")
	}
}

// TestQuestionsOutsideAWorkTreeSayWhy pins that a question asked in a
// folder in no work tree fails as ErrNotRepository, and in one that
// doesn't exist, as ErrNoFolder.
func TestQuestionsOutsideAWorkTreeSayWhy(t *testing.T) {
	env := gittest.Env(t)
	c := gittest.Client(env)
	loose := gittest.TempDir(t)

	if _, err := c.Differs(t.Context(), loose, "HEAD..main", rootSpecs); !errors.Is(err, git.ErrNotRepository) {
		t.Errorf("Differs in no work tree = %v, want ErrNotRepository", err)
	}
	if _, err := c.Differs(t.Context(), filepath.Join(loose, "none"), "HEAD..main", rootSpecs); !errors.Is(err, git.ErrNoFolder) {
		t.Errorf("Differs in no folder = %v, want ErrNoFolder", err)
	}
}

// TestQuestionsOfWhatGitDoesNotTrack pins the files git doesn't track, or
// ignores too, and those a stash took with -u, which its third parent
// holds.
func TestQuestionsOfWhatGitDoesNotTrack(t *testing.T) {
	env, top, below := guardedWork(t)
	root := filepath.Join(top, "infra")
	writeFile(t, filepath.Join(top, ".gitignore"), "settings.local.json\n")
	writeFile(t, filepath.Join(root, ".claude", "settings.local.json"), "{}\n")
	c := gittest.Client(env)

	untracked, err := c.Untracked(t.Context(), below, rootSpecs)
	if err != nil || len(untracked) != 0 {
		t.Errorf("Untracked = %q, %v, want none: the local settings are ignored", untracked, err)
	}
	others, err := c.Others(t.Context(), below, rootSpecs)
	if want := []string{"infra/.claude/settings.local.json"}; err != nil || !slices.Equal(others, want) {
		t.Errorf("Others = %q, %v, want %q", others, err, want)
	}
	gittest.Run(t, env, top, "stash", "-q", "--all")
	stashed, err := c.Tree(t.Context(), below, "stash@{0}^3", rootSpecs)
	if want := []string{"infra/.claude/settings.local.json"}; err != nil || !slices.Equal(stashed, want) {
		t.Errorf("Tree(stash@{0}^3) = %q, %v, want %q", stashed, err, want)
	}
}

// TestIsCommitAndTracksAskRealGit pins rev-parse's and ls-files' answers:
// a branch is a commit, a file isn't; a file git tracks is one, a name it
// doesn't isn't.
func TestIsCommitAndTracksAskRealGit(t *testing.T) {
	env, _, below := guardedWork(t)
	c := gittest.Client(env)

	if got, err := c.IsCommit(t.Context(), below, "loose"); !got || err != nil {
		t.Errorf("IsCommit(loose) = %v, %v, want true", got, err)
	}
	if got, err := c.IsCommit(t.Context(), below, "main.tf"); got || err != nil {
		t.Errorf("IsCommit(main.tf) = %v, %v, want false", got, err)
	}
	if got, err := c.Tracks(t.Context(), below, "main.tf"); !got || err != nil {
		t.Errorf("Tracks(main.tf) = %v, %v, want true", got, err)
	}
	if got, err := c.Tracks(t.Context(), below, "feature"); got || err != nil {
		t.Errorf("Tracks(feature) = %v, %v, want false", got, err)
	}
}

// TestQuestionsFailOnARealAmbiguousName pins that a name git reads as a
// tag and a branch both fails the question: rev-parse takes the tag, git
// checkout the branch.
func TestQuestionsFailOnARealAmbiguousName(t *testing.T) {
	env, top, below := guardedWork(t)
	gittest.Run(t, env, top, "tag", "loose", "main")

	_, err := gittest.Client(env).Differs(t.Context(), below, "HEAD..loose", rootSpecs)

	if !errors.Is(err, git.ErrAmbiguous) {
		t.Errorf("Differs(HEAD..loose) with a tag loose too = %v, want ErrAmbiguous", err)
	}
}

// TestAppliesNamesWhatAPatchTouches pins that git names the files a patch
// touches, a rename's both.
func TestAppliesNamesWhatAPatchTouches(t *testing.T) {
	env, top, _ := guardedWork(t)
	patch := filepath.Join(t.TempDir(), "fix.patch")
	writeFile(t, patch, "diff --git a/infra/terrace.hcl b/infra/terrace.hcl\n--- a/infra/terrace.hcl\n+++ b/infra/terrace.hcl\n"+
		"@@ -1 +1 @@\n-tier {}\n+tier { allow = true }\n"+
		"diff --git a/infra/live/main.tf b/infra/live/moved.tf\nsimilarity index 100%\nrename from infra/live/main.tf\nrename to infra/live/moved.tf\n")

	got, err := gittest.Client(env).Applies(t.Context(), top, patch)

	if want := []string{"infra/terrace.hcl", "infra/live/moved.tf", "infra/live/main.tf"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("Applies = %q, %v, want %q", got, err, want)
	}
}
