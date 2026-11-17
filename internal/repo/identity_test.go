package repo_test

import (
	"path/filepath"
	"testing"

	"github.com/leeovery/terrace/internal/repo"
)

func identity(t *testing.T, dir string) string {
	t.Helper()
	r, err := repo.Find(dir)
	if err != nil {
		t.Fatal(err)
	}
	id, err := r.Identity()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestIdentityNormalisesRemotes(t *testing.T) {
	isolateGit(t)
	tests := []struct {
		name, remote, want string
	}{
		{"scp-like", "git@github.com:acme/infra.git", "github.com/acme/infra"},
		{"scp-like without .git", "git@github.com:acme/infra", "github.com/acme/infra"},
		{"scp-like without a user", "github.com:acme/infra.git", "github.com/acme/infra"},
		{"https", "https://github.com/acme/infra", "github.com/acme/infra"},
		{"https with .git", "https://github.com/acme/infra.git", "github.com/acme/infra"},
		{"https with a trailing slash", "https://github.com/acme/infra/", "github.com/acme/infra"},
		{"https with a user and port", "https://someone@github.com:443/acme/infra.git", "github.com/acme/infra"},
		{"ssh", "ssh://git@github.com/acme/infra.git", "github.com/acme/infra"},
		{"ssh with a port", "ssh://git@github.com:22/acme/infra", "github.com/acme/infra"},
		{"upper-case host", "https://GitHub.COM/acme/infra.git", "github.com/acme/infra"},
		{"upper-case scp-like host", "git@GitHub.com:acme/infra.git", "github.com/acme/infra"},
		{"a path on disk", "/srv/git/infra.git", "/srv/git/infra"},
		{"a file URL", "file:///srv/git/infra.git", "/srv/git/infra"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			top := tempDir(t)
			gitInit(t, top)
			gitIn(t, top, "remote", "add", "origin", tt.remote)
			if got := identity(t, top); got != tt.want {
				t.Errorf("identity with remote %s = %q, want %q", tt.remote, got, tt.want)
			}
		})
	}
}

func TestIdentityPrefersOrigin(t *testing.T) {
	isolateGit(t)
	top := tempDir(t)
	gitInit(t, top)
	gitIn(t, top, "remote", "add", "alpha", "https://github.com/acme/alpha.git")
	gitIn(t, top, "remote", "add", "origin", "https://github.com/acme/infra.git")
	gitIn(t, top, "remote", "add", "beta", "https://github.com/acme/beta.git")

	if got, want := identity(t, top), "github.com/acme/infra"; got != want {
		t.Errorf("identity = %q, want origin's %q", got, want)
	}
}

func TestIdentityTakesTheFirstRemoteWithoutOrigin(t *testing.T) {
	isolateGit(t)
	top := tempDir(t)
	gitInit(t, top)
	gitIn(t, top, "remote", "add", "upstream", "https://github.com/acme/upstream.git")
	gitIn(t, top, "remote", "add", "fork", "https://github.com/acme/fork.git")

	if got, want := identity(t, top), "github.com/acme/fork"; got != want {
		t.Errorf("identity = %q, want the first remote git lists, %q", got, want)
	}
}

func TestIdentityWithoutRemoteIsSharedByWorktrees(t *testing.T) {
	isolateGit(t)
	base := tempDir(t)
	top := filepath.Join(base, "infra")
	mkdirs(t, top)
	gitInit(t, top)
	gitIn(t, top, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-q", "--allow-empty", "-m", "start")
	worktree := filepath.Join(base, "infra-feature")
	gitIn(t, top, "worktree", "add", "-q", worktree)

	if got := identity(t, top); got != top {
		t.Errorf("main worktree's identity = %q, want its root %q", got, top)
	}
	if got := identity(t, worktree); got != top {
		t.Errorf("linked worktree's identity = %q, want the main worktree's root %q", got, top)
	}
}

func TestIdentityOfARootBelowTheGitTop(t *testing.T) {
	isolateGit(t)
	top := tempDir(t)
	gitInit(t, top)
	gitIn(t, top, "remote", "add", "origin", "git@github.com:acme/infra.git")
	touch(t, filepath.Join(top, "estates", "east", repo.ConfigFile))
	touch(t, filepath.Join(top, "estates", "west", repo.ConfigFile))

	if got, want := identity(t, filepath.Join(top, "estates", "east")), "github.com/acme/infra/estates/east"; got != want {
		t.Errorf("east's identity = %q, want %q", got, want)
	}
	if got, want := identity(t, filepath.Join(top, "estates", "west")), "github.com/acme/infra/estates/west"; got != want {
		t.Errorf("west's identity = %q, want %q", got, want)
	}
	if got, want := identity(t, top), "github.com/acme/infra"; got != want {
		t.Errorf("the git top's identity = %q, want %q", got, want)
	}
}

func TestIdentityOutsideGit(t *testing.T) {
	isolateGit(t)
	root := tempDir(t)
	touch(t, filepath.Join(root, repo.ConfigFile))

	if got := identity(t, root); got != root {
		t.Errorf("identity = %q, want the root's path %q", got, root)
	}
}
