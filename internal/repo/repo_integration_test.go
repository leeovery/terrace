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
	return git.Client{Runner: runner.Exec{}, Environ: env}, env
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

	want := repo.Identity{Origin: strings.ToLower(filepath.ToSlash(main)), Sub: unit.Root()}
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

	if want := (repo.Repo{Root: estate, GitTop: top, Config: filepath.Join(estate, repo.ConfigFile)}); r != want {
		t.Errorf("Find(%s) = %+v, want %+v", typed, r, want)
	}
	if want := (repo.Identity{Origin: "github.com/acme/infra", Sub: subPath(t, "estates/east")}); id != want {
		t.Errorf("identity of %s = %+v, want %+v", typed, id, want)
	}
}

// (a) with real git: a nested worktree, a nested clone and a submodule,
// each targeted from the checkout around it, are other work trees.
func TestRealGitTargetRefusesAnotherWorkTree(t *testing.T) {
	g, env := realGit(t)
	base := tempDir(t)
	upstream := filepath.Join(base, "modules")
	newRepo(t, env, upstream)
	top := filepath.Join(base, "infra")
	newRepo(t, env, top)
	touch(t, filepath.Join(top, repo.ConfigFile))
	worktree := filepath.Join(top, ".claude", "worktrees", "feature")
	gitIn(t, env, top, "worktree", "add", "-q", worktree)
	clone := filepath.Join(top, "vendor", "modules")
	gitIn(t, env, top, "clone", "-q", upstream, clone)
	gitIn(t, env, top, "-c", "protocol.file.allow=always", "submodule", "add", "-q", upstream, "submodules/modules")
	submodule := filepath.Join(top, "submodules", "modules")
	f := repo.Finder{Git: g, Stop: base}
	r := find(t, f, top)

	tests := []struct {
		name, target, other string
	}{
		{"a nested worktree", ".claude/worktrees/feature", worktree},
		{"a folder not there yet in a nested worktree", ".claude/worktrees/feature/acme-prod/app", worktree},
		{"a nested clone", "vendor/modules", clone},
		{"a submodule", "submodules/modules", submodule},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.Target(t.Context(), r, repo.TargetInput{Cwd: top, Target: tt.target})

			checkBoundaryError(t, err, repo.BoundaryError{Target: tt.target, Root: top, Other: tt.other, Err: repo.ErrOtherWorkTree})
		})
	}
}

// (b) and (c) with real git: a terrace.hcl between the root and the target
// is another estate's, below a root with a config or at a git top with none.
func TestRealGitTargetRefusesAnotherConfig(t *testing.T) {
	tests := []struct {
		name       string
		rootConfig bool
	}{
		{"below the root's config", true},
		{"at a git top with no config", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g, env := realGit(t)
			top := tempDir(t)
			newRepo(t, env, top)
			if tt.rootConfig {
				touch(t, filepath.Join(top, repo.ConfigFile))
			}
			east := filepath.Join(top, "estates", "east")
			touch(t, filepath.Join(east, repo.ConfigFile))
			mkdirs(t, filepath.Join(east, "acme-prod", "app"))
			f := repo.Finder{Git: g, Stop: top}
			r := find(t, f, top)

			_, err := f.Target(t.Context(), r, repo.TargetInput{Cwd: top, Target: "estates/east/acme-prod/app"})

			checkBoundaryError(t, err, repo.BoundaryError{
				Target: "estates/east/acme-prod/app", Root: top, Other: filepath.Join(east, repo.ConfigFile), Err: repo.ErrOtherConfig,
			})
		})
	}
}

// Real git's answer for a folder of the root's own work tree passes.
func TestRealGitTargetTakesTheRootsOwnWorkTree(t *testing.T) {
	g, env := realGit(t)
	top := tempDir(t)
	newRepo(t, env, top)
	mkdirs(t, filepath.Join(top, "acme-prod", "app"))
	f := repo.Finder{Git: g, Stop: top}
	r := find(t, f, top)

	got, err := f.Target(t.Context(), r, repo.TargetInput{Cwd: top, Target: "acme-prod/app/new"})

	if err != nil || got.String() != "acme-prod/app/new" {
		t.Errorf("Target(acme-prod/app/new) = %q, %v, want acme-prod/app/new", got, err)
	}
}

func TestRealGitTargetRefusesALinkWithAMissingDestination(t *testing.T) {
	g, env := realGit(t)
	top := filepath.Join(tempDir(t), "infra")
	newRepo(t, env, top)
	gitIn(t, env, top, "worktree", "add", "-q", filepath.Join(top, ".claude", "worktrees", "feature"))
	danglingLinks(t, top)
	f := repo.Finder{Git: g, Stop: top}
	r := find(t, f, top)

	for link := range danglingLinkDests() {
		t.Run(link, func(t *testing.T) {
			_, err := f.Target(t.Context(), r, repo.TargetInput{Cwd: top, Target: link})

			checkDanglingLink(t, err, repo.TargetError{Target: link, Root: top}, filepath.Join(top, link))
		})
	}
}

// A clone inside the root whose core.worktree is the root's top: git gives
// the root's top for it, and its own git folder.
func TestRealGitTargetRefusesACloneWorkingInTheRootsTree(t *testing.T) {
	g, env := realGit(t)
	base := tempDir(t)
	upstream := filepath.Join(base, "modules")
	newRepo(t, env, upstream)
	top := filepath.Join(base, "infra")
	newRepo(t, env, top)
	clone := filepath.Join(top, "vendor", "modules")
	gitIn(t, env, top, "clone", "-q", "--no-checkout", upstream, clone)
	gitIn(t, env, clone, "config", "core.worktree", top)
	f := repo.Finder{Git: g, Stop: base}
	r := find(t, f, top)

	_, err := f.Target(t.Context(), r, repo.TargetInput{Cwd: top, Target: "vendor/modules"})

	checkBoundaryError(t, err, repo.BoundaryError{Target: "vendor/modules", Root: top, Other: filepath.Join(clone, ".git"), Err: repo.ErrOtherWorkTree})
}

func TestRealGitTargetRefusesAFolderGitCantPlace(t *testing.T) {
	g, env := realGit(t)
	top := tempDir(t)
	newRepo(t, env, top)
	gitIn(t, env, top, "init", "-q", "--bare", "modules.git")
	broken := filepath.Join(top, "broken")
	mkdirs(t, broken)
	if err := os.WriteFile(filepath.Join(broken, ".git"), []byte("gitdir: "+filepath.Join(top, "gone")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := repo.Finder{Git: g, Stop: top}
	r := find(t, f, top)

	tests := []struct {
		name, target string
		want         error
	}{
		{"a nested bare repo", "modules.git", repo.ErrGitFolder},
		{"the git folder", ".git", repo.ErrGitFolder},
		{"a folder in the git folder", ".git/objects", repo.ErrGitFolder},
		{"a .git file leading nowhere", "broken", repo.ErrBrokenWorkTree},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := f.Target(t.Context(), r, repo.TargetInput{Cwd: top, Target: tt.target})

			checkBoundaryError(t, err, repo.BoundaryError{Target: tt.target, Root: top, Other: filepath.Join(top, tt.target), Err: tt.want})
		})
	}
}

// With the root's own core.worktree set to its top, git places its git
// folder in the work tree; terrace still refuses it.
func TestRealGitTargetRefusesTheRootsGitFolderWithCoreWorktreeSet(t *testing.T) {
	g, env := realGit(t)
	top := tempDir(t)
	newRepo(t, env, top)
	gitIn(t, env, top, "config", "core.worktree", top)
	f := repo.Finder{Git: g, Stop: top}
	r := find(t, f, top)
	gitDir := filepath.Join(top, ".git")

	tests := []struct{ target, other string }{
		{".git", gitDir},
		{".git/objects", filepath.Join(gitDir, "objects")},
		{".git/new", gitDir},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			_, err := f.Target(t.Context(), r, repo.TargetInput{Cwd: top, Target: tt.target})

			checkBoundaryError(t, err, repo.BoundaryError{Target: tt.target, Root: top, Other: tt.other, Err: repo.ErrGitFolder})
		})
	}
}
