//go:build integration

package git_test

import (
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/git/gittest"
)

var update = flag.Bool("update", false, "rewrite testdata's stderr samples from real git runs")

// sample writes real git's stderr for a failure to testdata under -update,
// with the test's folders taken out, for the fake runner's tests to read.
func sample(t *testing.T, name string, err error, dirs ...string) {
	t.Helper()
	gitErr, ok := errors.AsType[*git.Error](err)
	if !ok {
		t.Fatalf("error = %v, want a *git.Error", err)
	}
	if !*update {
		return
	}
	said := gitErr.Stderr
	for _, dir := range dirs {
		said = strings.ReplaceAll(said, dir, "/tmp/sample")
	}
	if err := os.WriteFile(filepath.Join("testdata", name), []byte(said), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newRepo(t *testing.T, env []string, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gittest.Run(t, env, dir, "init", "-q", "-b", "main")
	gittest.Run(t, env, dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "--allow-empty", "-m", "start")
}

// writeFile writes content at path, and the folders it's in.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTopLevelOutsideAWorkTreeIsNotARepository(t *testing.T) {
	tests := []struct {
		name   string
		env    string
		sample string
	}{
		{"stopping at a filesystem boundary", "GIT_DISCOVERY_ACROSS_FILESYSTEM=0", "not-a-repository-boundary.stderr"},
		{"searching every folder above", "GIT_DISCOVERY_ACROSS_FILESYSTEM=1", "not-a-repository.stderr"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := append(gittest.Env(t), tt.env)
			dir := gittest.TempDir(t)

			_, err := gittest.Client(env).TopLevel(t.Context(), dir)

			if !errors.Is(err, git.ErrNotRepository) {
				t.Fatalf("TopLevel(%s) = %v, want ErrNotRepository", dir, err)
			}
			sample(t, tt.sample, err, dir)
		})
	}
}

func TestTopLevelInABrokenWorktreeIsAnError(t *testing.T) {
	env := gittest.Env(t)
	base := gittest.TempDir(t)
	main := filepath.Join(base, "infra")
	newRepo(t, env, main)
	worktree := filepath.Join(base, "feature")
	gittest.Run(t, env, main, "worktree", "add", "-q", worktree)
	if err := os.RemoveAll(filepath.Join(main, ".git", "worktrees")); err != nil {
		t.Fatal(err)
	}

	_, err := gittest.Client(env).TopLevel(t.Context(), worktree)

	if err == nil || errors.Is(err, git.ErrNotRepository) {
		t.Fatalf("TopLevel(a broken worktree) = %v, want an error other than ErrNotRepository", err)
	}
	sample(t, "broken-worktree.stderr", err, base)
}

func TestTopLevelAndCommonDirOfALinkedWorktree(t *testing.T) {
	env := gittest.Env(t)
	base := gittest.TempDir(t)
	main := filepath.Join(base, "infra")
	newRepo(t, env, main)
	worktree := filepath.Join(base, "feature")
	gittest.Run(t, env, main, "worktree", "add", "-q", worktree)
	sub := filepath.Join(worktree, "acme-prod")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	c := gittest.Client(env)

	top, err := c.TopLevel(t.Context(), sub)
	if err != nil || top != worktree {
		t.Errorf("TopLevel(%s) = %q, %v, want %q", sub, top, err, worktree)
	}
	common, err := c.CommonDir(t.Context(), sub)
	if want := filepath.Join(main, ".git"); err != nil || common != want {
		t.Errorf("CommonDir(%s) = %q, %v, want %q", sub, common, err, want)
	}
}

func TestRemotesListsFetchURLsRewrittenInGitsOrder(t *testing.T) {
	env := gittest.Env(t)
	dir := t.TempDir()
	gittest.Run(t, env, dir, "init", "-q", "-b", "main")
	gittest.Run(t, env, dir, "config", "url.git@github.com:.insteadOf", "gh:")
	gittest.Run(t, env, dir, "remote", "add", "upstream", "gh:acme/infra.git")
	gittest.Run(t, env, dir, "remote", "add", "fork", "https://github.com/acme/fork.git")
	gittest.Run(t, env, dir, "remote", "set-url", "--push", "fork", "https://github.com/acme/push-only.git")

	got, err := gittest.Client(env).Remotes(t.Context(), dir)

	want := []git.Remote{
		{Name: "fork", URL: "https://github.com/acme/fork.git"},
		{Name: "upstream", URL: "git@github.com:acme/infra.git"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("Remotes(%s) = %v, %v, want %v", dir, got, err, want)
	}
}

// An inherited GIT_DIR, or a ceiling above the work tree, can't steer the
// answer: git never sees them.
func TestTopLevelIgnoresInheritedGitVariables(t *testing.T) {
	env := gittest.Env(t)
	base := gittest.TempDir(t)
	other := filepath.Join(base, "other")
	newRepo(t, env, other)
	top := filepath.Join(base, "infra")
	newRepo(t, env, top)
	sub := filepath.Join(top, "acme-prod")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	steered := append(slices.Clone(env),
		"GIT_DIR="+filepath.Join(other, ".git"),
		"GIT_WORK_TREE="+other,
		"GIT_CEILING_DIRECTORIES="+top,
	)

	got, err := gittest.Client(steered).TopLevel(t.Context(), sub)

	if err != nil || got != top {
		t.Errorf("TopLevel(%s) with GIT_DIR and a ceiling set = %q, %v, want %q", sub, got, err, top)
	}
}

func TestRemotesKeepsASpaceInAURL(t *testing.T) {
	env := gittest.Env(t)
	dir := t.TempDir()
	gittest.Run(t, env, dir, "init", "-q", "-b", "main")
	gittest.Run(t, env, dir, "remote", "add", "origin", "/srv/git/acme infra.git")

	got, err := gittest.Client(env).Remotes(t.Context(), dir)

	if want := []git.Remote{{Name: "origin", URL: "/srv/git/acme infra.git"}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("Remotes(%s) = %v, %v, want %v", dir, got, err, want)
	}
}

// A repo's checkouts are its work trees and the other repos its index
// records: a submodule, and a checkout added with no .gitmodules entry,
// which submodule status refuses to list.
func TestWorkTreesAndGitlinksNameTheCheckoutsARepoHolds(t *testing.T) {
	env := gittest.Env(t)
	base := gittest.TempDir(t)
	top := filepath.Join(base, "infra")
	newRepo(t, env, top)
	worktree := filepath.Join(top, ".claude", "worktrees", "agent")
	gittest.Run(t, env, top, "worktree", "add", "-q", "-b", "agent", worktree)
	module := filepath.Join(base, "modules")
	newRepo(t, env, module)
	gittest.Run(t, env, top, "-c", "protocol.file.allow=always", "submodule", "add", "-q", module, "vendor/modules")
	stray := filepath.Join(top, "scratch", "embedded")
	newRepo(t, env, stray)
	gittest.Run(t, env, top, "add", "scratch/embedded")
	c := gittest.Client(env)

	trees, err := c.WorkTrees(t.Context(), top)
	if want := []string{top, worktree}; err != nil || !slices.Equal(trees, want) {
		t.Errorf("WorkTrees(%s) = %q, %v, want %q", top, trees, err, want)
	}
	links, err := c.Gitlinks(t.Context(), top)
	if want := []string{stray, filepath.Join(top, "vendor", "modules")}; err != nil || !slices.Equal(links, want) {
		t.Errorf("Gitlinks(%s) = %q, %v, want %q", top, links, err, want)
	}
}

// git lists a repo of its own inside the work tree as a folder it doesn't
// look inside, untracked however deep in untracked folders, or ignored;
// and a folder wholly ignored, though not one wholly untracked, as one.
// untrackedAndIgnored is a repo at infra holding a clone git doesn't
// track, a repo deep in an untracked folder, a repo in an ignored folder,
// an untracked unit holding an ignored cache, and a folder holding only an
// ignored cache, and its folders by name.
func untrackedAndIgnored(t *testing.T) (env []string, top string, folders map[string]string) {
	t.Helper()
	env = gittest.Env(t)
	top = filepath.Join(gittest.TempDir(t), "infra")
	newRepo(t, env, top)
	writeFile(t, filepath.Join(top, ".gitignore"), "tmp/\n.terragrunt-cache/\n")
	gittest.Run(t, env, top, "add", ".gitignore")
	gittest.Run(t, env, top, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-qm", "Ignore tmp")
	folders = map[string]string{
		"clone":   filepath.Join(top, "clone"),
		"deep":    filepath.Join(top, "scratch", "clone"),
		"ignored": filepath.Join(top, "tmp"),
		"new":     filepath.Join(top, "acme-staging", "new"),
		"cached":  filepath.Join(top, "acme-prod"),
	}
	gittest.Run(t, env, top, "clone", "-q", top, folders["clone"])
	newRepo(t, env, folders["ignored"])
	newRepo(t, env, folders["deep"])
	writeFile(t, filepath.Join(top, "scratch", "notes.txt"), "")
	writeFile(t, filepath.Join(folders["new"], "terragrunt.hcl"), "")
	writeFile(t, filepath.Join(folders["new"], ".terragrunt-cache", "x"), "")
	writeFile(t, filepath.Join(folders["cached"], ".terragrunt-cache", "x"), "")
	return env, top, folders
}

func TestUntrackedFoldersNameTheReposGitDoesntTrack(t *testing.T) {
	env, top, f := untrackedAndIgnored(t)

	got, err := gittest.Client(env).UntrackedFolders(t.Context(), top)

	want := []string{f["clone"], f["deep"]}
	slices.Sort(got)
	slices.Sort(want)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("UntrackedFolders(%s) = %q, %v, want %q", top, got, err, want)
	}
}

// A folder wholly ignored is one, a repo inside it not apart, and so is
// one holding only what's ignored; a new unit holding an ignored cache
// isn't, its cache alone is.
func TestIgnoredFoldersNameTheFoldersGitIgnores(t *testing.T) {
	env, top, f := untrackedAndIgnored(t)

	got, err := gittest.Client(env).IgnoredFolders(t.Context(), top)

	want := []string{f["ignored"], f["cached"], filepath.Join(f["cached"], ".terragrunt-cache"), filepath.Join(f["new"], ".terragrunt-cache")}
	slices.Sort(got)
	slices.Sort(want)
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("IgnoredFolders(%s) = %q, %v, want %q", top, got, err, want)
	}
}

// Differs names, from a folder below the top, the files that differ
// between two commits and between a commit and the work tree, as paths
// from that folder, and fails on a commit git doesn't know.
func TestDiffersNamesTheFilesThatDiffer(t *testing.T) {
	env := gittest.Env(t)
	top := gittest.TempDir(t)
	root := filepath.Join(top, "infra")
	newRepo(t, env, top)
	writeFile(t, filepath.Join(root, "terrace.hcl"), "tier {}\n")
	writeFile(t, filepath.Join(root, ".claude", "settings.json"), "{}\n")
	commit := func(msg string) {
		gittest.Run(t, env, top, "add", "-A")
		gittest.Run(t, env, top, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "-m", msg)
	}
	commit("guard")
	gittest.Run(t, env, top, "checkout", "-q", "-b", "loose")
	writeFile(t, filepath.Join(root, "terrace.hcl"), "tier { allow = true }\n")
	commit("loosen")
	gittest.Run(t, env, top, "checkout", "-q", "main")
	writeFile(t, filepath.Join(root, ".claude", "settings.json"), `{"disableAllHooks": true}`+"\n")
	paths := []string{"terrace.hcl", ".claude/settings.json", ".claude/settings.local.json"}
	c := gittest.Client(env)

	branch, err := c.Differs(t.Context(), root, "HEAD", "loose", paths)
	if want := []string{"terrace.hcl"}; err != nil || !slices.Equal(branch, want) {
		t.Errorf("Differs(HEAD, loose) = %q, %v, want %q", branch, err, want)
	}
	tree, err := c.Differs(t.Context(), root, "HEAD", "", paths)
	if want := []string{".claude/settings.json"}; err != nil || !slices.Equal(tree, want) {
		t.Errorf("Differs(HEAD, the work tree) = %q, %v, want %q", tree, err, want)
	}
	if _, err := c.Differs(t.Context(), root, "HEAD", "no-such-branch", paths); err == nil {
		t.Error("Differs(HEAD, no-such-branch) = nil error, want git's failure")
	}
}
