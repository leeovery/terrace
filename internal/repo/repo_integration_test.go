//go:build integration

package repo_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/unit"
)

// realGit is git as terrace runs it, with a home and config of the test's
// own, so the person's git config can't reach it.
func realGit(t *testing.T) (git.Client, []string) {
	t.Helper()
	home := t.TempDir()
	global := filepath.Join(home, "gitconfig")
	if err := os.WriteFile(global, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + home, "GIT_CONFIG_GLOBAL=" + global, "GIT_CONFIG_NOSYSTEM=1"}
	return git.Client{Runner: runner.Exec{Env: env}}, env
}

func gitIn(t *testing.T, env []string, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func newRepo(t *testing.T, env []string, dir string) {
	t.Helper()
	mkdirs(t, dir)
	gitIn(t, env, dir, "init", "-q", "-b", "main")
	gitIn(t, env, dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "--allow-empty", "-m", "start")
}

func TestRealGitWorktreesOfARemoteLessRepoShareAnIdentity(t *testing.T) {
	g, env := realGit(t)
	base := tempDir(t)
	main := filepath.Join(base, "infra")
	newRepo(t, env, main)
	worktree := filepath.Join(base, "infra-feature")
	gitIn(t, env, main, "worktree", "add", "-q", worktree)
	f := repo.Finder{Git: g, Stop: base}

	want := repo.Identity{Origin: filepath.ToSlash(main), Sub: unit.Root()}
	for _, dir := range []string{main, worktree} {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			if got := identity(t, f, dir); got != want {
				t.Errorf("identity of %s = %+v, want %+v", dir, got, want)
			}
		})
	}
}

func TestRealGitCloneOfARemoteLessRepoSharesItsIdentity(t *testing.T) {
	g, env := realGit(t)
	base := tempDir(t)
	original := filepath.Join(base, "infra")
	newRepo(t, env, original)
	clone := filepath.Join(base, "infra-clone")
	gitIn(t, env, base, "clone", "-q", original, clone)
	f := repo.Finder{Git: g, Stop: base}

	if got, want := identity(t, f, clone), identity(t, f, original); got != want {
		t.Errorf("the clone's identity = %+v, want the original's %+v", got, want)
	}
}

// D1, with real git: a worktree nested in a checkout that has a config file
// reads none of the checkout's.
func TestRealGitNestedWorktreeReadsNoConfigAboveItsTop(t *testing.T) {
	g, env := realGit(t)
	checkout := tempDir(t)
	newRepo(t, env, checkout)
	touch(t, filepath.Join(checkout, repo.ConfigFile))
	worktree := filepath.Join(checkout, ".claude", "worktrees", "feature")
	gitIn(t, env, checkout, "worktree", "add", "-q", worktree)

	got := find(t, repo.Finder{Git: g, Stop: checkout}, worktree)

	if want := (repo.Repo{Root: worktree, GitTop: worktree}); got != want {
		t.Errorf("Find(%s) = %+v, want %+v", worktree, got, want)
	}
}

func TestRealGitWronglyCasedPathAgreesWithGit(t *testing.T) {
	g, env := realGit(t)
	base := tempDir(t)
	if !caseInsensitive(t, base) {
		t.Skip("the disk under the temporary folder heeds case")
	}
	top := filepath.Join(base, "Infra")
	newRepo(t, env, top)
	gitIn(t, env, top, "remote", "add", "origin", "git@github.com:acme/infra.git")
	estate := filepath.Join(top, "Estates", "East")
	touch(t, filepath.Join(estate, repo.ConfigFile))
	typed := strings.ToLower(estate)

	f := repo.Finder{Git: g, Stop: base}
	r := find(t, f, typed)
	id := identity(t, f, typed)

	if want := (repo.Repo{Root: estate, GitTop: top}); r != want {
		t.Errorf("Find(%s) = %+v, want %+v", typed, r, want)
	}
	if want := (repo.Identity{Origin: "github.com/acme/infra", Sub: subPath(t, "Estates/East")}); id != want {
		t.Errorf("identity of %s = %+v, want %+v", typed, id, want)
	}
}
