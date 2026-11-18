//go:build integration

package git_test

import (
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/runner"
)

var update = flag.Bool("update", false, "rewrite testdata's stderr samples from real git runs")

// gitEnv is the environment of every real git run here: a home and config of
// the test's own, so the person's git config can't reach it.
func gitEnv(t *testing.T) []string {
	t.Helper()
	home := t.TempDir()
	global := filepath.Join(home, "gitconfig")
	if err := os.WriteFile(global, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return []string{"HOME=" + home, "GIT_CONFIG_GLOBAL=" + global, "GIT_CONFIG_NOSYSTEM=1", "LC_ALL=C"}
}

func realClient(env []string) git.Client {
	return git.Client{Runner: runner.Exec{}, Environ: env}
}

func gitIn(t *testing.T, env []string, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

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

func physicalTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func newRepo(t *testing.T, env []string, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, env, dir, "init", "-q", "-b", "main")
	gitIn(t, env, dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "--allow-empty", "-m", "start")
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
			env := append(gitEnv(t), tt.env)
			dir := physicalTempDir(t)

			_, err := realClient(env).TopLevel(t.Context(), dir)

			if !errors.Is(err, git.ErrNotRepository) {
				t.Fatalf("TopLevel(%s) = %v, want ErrNotRepository", dir, err)
			}
			sample(t, tt.sample, err, dir)
		})
	}
}

func TestTopLevelInABrokenWorktreeIsAnError(t *testing.T) {
	env := gitEnv(t)
	base := physicalTempDir(t)
	main := filepath.Join(base, "infra")
	newRepo(t, env, main)
	worktree := filepath.Join(base, "feature")
	gitIn(t, env, main, "worktree", "add", "-q", worktree)
	if err := os.RemoveAll(filepath.Join(main, ".git", "worktrees")); err != nil {
		t.Fatal(err)
	}

	_, err := realClient(env).TopLevel(t.Context(), worktree)

	if !errors.Is(err, git.ErrBrokenRepository) {
		t.Fatalf("TopLevel(a broken worktree) = %v, want ErrBrokenRepository", err)
	}
	sample(t, "broken-worktree.stderr", err, base)
}

// A .git file that leads nowhere, holds junk, or names no path is broken.
func TestTopLevelOfABrokenGitFileIsBroken(t *testing.T) {
	tests := []struct {
		name, content, sample string
	}{
		{"leading nowhere", "gitdir: gone\n", "git-file-leading-nowhere.stderr"},
		{"holding junk", "not a gitfile\n", "git-file-invalid.stderr"},
		{"naming no path", "gitdir: \n", "git-file-no-path.stderr"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := gitEnv(t)
			dir := physicalTempDir(t)
			if err := os.WriteFile(filepath.Join(dir, ".git"), []byte(tt.content), 0o644); err != nil {
				t.Fatal(err)
			}

			_, err := realClient(env).TopLevel(t.Context(), dir)

			if !errors.Is(err, git.ErrBrokenRepository) {
				t.Fatalf("TopLevel(a .git file %s) = %v, want ErrBrokenRepository", tt.name, err)
			}
			sample(t, tt.sample, err, dir)
		})
	}
}

// Inside a bare repo, or inside a work tree's git folder, git finds a repo
// but no work tree.
func TestTopLevelInAGitFolderIsNoWorkTree(t *testing.T) {
	env := gitEnv(t)
	base := physicalTempDir(t)
	top := filepath.Join(base, "infra")
	newRepo(t, env, top)
	bare := filepath.Join(base, "bare.git")
	gitIn(t, env, base, "init", "-q", "--bare", bare)
	tests := []struct{ name, dir string }{
		{"a bare repo", bare},
		{"a git folder", filepath.Join(top, ".git")},
		{"a folder in a git folder", filepath.Join(top, ".git", "objects")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := realClient(env).TopLevel(t.Context(), tt.dir)

			if !errors.Is(err, git.ErrNoWorkTree) {
				t.Fatalf("TopLevel(%s) = %v, want ErrNoWorkTree", tt.dir, err)
			}
			sample(t, "no-work-tree.stderr", err, base)
		})
	}
}

func TestGitDirOfAWorkTreeAndALinkedWorktree(t *testing.T) {
	env := gitEnv(t)
	base := physicalTempDir(t)
	main := filepath.Join(base, "infra")
	newRepo(t, env, main)
	worktree := filepath.Join(base, "feature")
	gitIn(t, env, main, "worktree", "add", "-q", worktree)
	c := realClient(env)

	for dir, want := range map[string]string{
		main:     filepath.Join(main, ".git"),
		worktree: filepath.Join(main, ".git", "worktrees", "feature"),
	} {
		if got, err := c.GitDir(t.Context(), dir); err != nil || got != want {
			t.Errorf("GitDir(%s) = %q, %v, want %q", dir, got, err, want)
		}
	}
}

func TestTopLevelAndCommonDirOfALinkedWorktree(t *testing.T) {
	env := gitEnv(t)
	base := physicalTempDir(t)
	main := filepath.Join(base, "infra")
	newRepo(t, env, main)
	worktree := filepath.Join(base, "feature")
	gitIn(t, env, main, "worktree", "add", "-q", worktree)
	sub := filepath.Join(worktree, "acme-prod")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	c := realClient(env)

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
	env := gitEnv(t)
	dir := t.TempDir()
	gitIn(t, env, dir, "init", "-q", "-b", "main")
	gitIn(t, env, dir, "config", "url.git@github.com:.insteadOf", "gh:")
	gitIn(t, env, dir, "remote", "add", "upstream", "gh:acme/infra.git")
	gitIn(t, env, dir, "remote", "add", "fork", "https://github.com/acme/fork.git")
	gitIn(t, env, dir, "remote", "set-url", "--push", "fork", "https://github.com/acme/push-only.git")

	got, err := realClient(env).Remotes(t.Context(), dir)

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
	env := gitEnv(t)
	base := physicalTempDir(t)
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

	got, err := realClient(steered).TopLevel(t.Context(), sub)

	if err != nil || got != top {
		t.Errorf("TopLevel(%s) with GIT_DIR and a ceiling set = %q, %v, want %q", sub, got, err, top)
	}
}

func TestRemotesKeepsASpaceInAURL(t *testing.T) {
	env := gitEnv(t)
	dir := t.TempDir()
	gitIn(t, env, dir, "init", "-q", "-b", "main")
	gitIn(t, env, dir, "remote", "add", "origin", "/srv/git/acme infra.git")

	got, err := realClient(env).Remotes(t.Context(), dir)

	if want := []git.Remote{{Name: "origin", URL: "/srv/git/acme infra.git"}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("Remotes(%s) = %v, %v, want %v", dir, got, err, want)
	}
}

func TestWorkTreesAndSubmodulesNameTheCheckoutsARepoHolds(t *testing.T) {
	env := gitEnv(t)
	base := physicalTempDir(t)
	top := filepath.Join(base, "infra")
	newRepo(t, env, top)
	worktree := filepath.Join(top, ".claude", "worktrees", "agent")
	gitIn(t, env, top, "worktree", "add", "-q", "-b", "agent", worktree)
	module := filepath.Join(base, "modules")
	newRepo(t, env, module)
	gitIn(t, env, top, "-c", "protocol.file.allow=always", "submodule", "add", "-q", module, "vendor/modules")
	c := realClient(env)

	trees, err := c.WorkTrees(t.Context(), top)
	if want := []string{top, worktree}; err != nil || !slices.Equal(trees, want) {
		t.Errorf("WorkTrees(%s) = %q, %v, want %q", top, trees, err, want)
	}
	modules, err := c.Submodules(t.Context(), top)
	if want := []string{filepath.Join(top, "vendor", "modules")}; err != nil || !slices.Equal(modules, want) {
		t.Errorf("Submodules(%s) = %q, %v, want %q", top, modules, err, want)
	}
}

// A repo cloned from one whose branch is master has origin's HEAD naming
// it, whatever init.defaultBranch says; one with no origin falls back to
// init.defaultBranch, then main.
func TestDefaultBranchOfAMasterRepo(t *testing.T) {
	tests := []struct {
		name   string
		clone  bool
		config string
		want   string
	}{
		{"takes the master origin's HEAD names", true, "trunk", "master"},
		{"takes init.defaultBranch with no origin", false, "trunk", "trunk"},
		{"takes main with neither", false, "", "main"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := gitEnv(t)
			base := physicalTempDir(t)
			repo := filepath.Join(base, "infra")
			gitIn(t, env, base, "init", "-q", "-b", "master", repo)
			gitIn(t, env, repo, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "--allow-empty", "-m", "start")
			if tt.clone {
				clone := filepath.Join(base, "clone")
				gitIn(t, env, base, "clone", "-q", repo, clone)
				repo = clone
			}
			if tt.config != "" {
				gitIn(t, env, repo, "config", "--global", "init.defaultBranch", tt.config)
			}

			got, err := realClient(env).DefaultBranch(t.Context(), repo)

			if err != nil || got != tt.want {
				t.Errorf("DefaultBranch(%s) = %q, %v, want %q", repo, got, err, tt.want)
			}
		})
	}
}
