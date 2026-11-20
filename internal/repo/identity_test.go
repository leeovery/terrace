package repo_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/git/gittest"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/unit"
)

func identity(t *testing.T, f repo.Finder, dir string) repo.Identity {
	t.Helper()
	id, err := f.Identity(t.Context(), find(t, f, dir))
	if err != nil {
		t.Fatalf("Identity of %s error = %v", dir, err)
	}
	return id
}

func subPath(t *testing.T, s string) unit.Path {
	t.Helper()
	p, err := unit.ParsePath(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestIdentityNormalisesTheRemote(t *testing.T) {
	tests := []struct {
		name, remote, want string
	}{
		{"reads scp-like", "git@github.com:acme/infra.git", "github.com/acme/infra"},
		{"reads scp-like without .git", "git@github.com:acme/infra", "github.com/acme/infra"},
		{"reads scp-like without a user", "github.com:acme/infra.git", "github.com/acme/infra"},
		{"reads https", "https://github.com/acme/infra", "github.com/acme/infra"},
		{"reads https with .git", "https://github.com/acme/infra.git", "github.com/acme/infra"},
		{"reads https with a trailing slash", "https://github.com/acme/infra/", "github.com/acme/infra"},
		{"drops a user and port", "https://someone@github.com:443/acme/infra.git", "github.com/acme/infra"},
		{"reads ssh", "ssh://git@github.com/acme/infra.git", "github.com/acme/infra"},
		{"reads ssh with a port", "ssh://git@github.com:22/acme/infra", "github.com/acme/infra"},
		{"lower-cases the host", "https://GitHub.COM/acme/infra.git", "github.com/acme/infra"},
		{"lower-cases an scp-like host", "git@GitHub.com:acme/infra.git", "github.com/acme/infra"},
		{"reads a path on disk", "/srv/git/infra.git", "/srv/git/infra"},
		{"reads a file URL", "file:///srv/git/infra.git", "/srv/git/infra"},
		{"folds the path to lower case", "https://github.com/Acme/Infra.git", "github.com/acme/infra"},
		{"trims every .git suffix", "https://github.com/acme/infra.git.git/", "github.com/acme/infra"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			top := gittest.TempDir(t)
			g := newFakeGit()
			g.workTree(top, filepath.Join(top, ".git"))
			g.remotes[top] = []git.Remote{{Name: "origin", URL: tt.remote}}

			got := identity(t, repo.Finder{Git: g, Stop: top}, top)

			if want := (repo.Identity{Origin: tt.want, Sub: unit.Root()}); got != want {
				t.Errorf("identity with remote %s = %+v, want %+v", tt.remote, got, want)
			}
		})
	}
}

func TestIdentityReadsARelativeRemoteFromTheMainWorktree(t *testing.T) {
	base := gittest.TempDir(t)
	top := filepath.Join(base, "infra")
	mkdirs(t, top, filepath.Join(base, "upstream"))
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"))
	g.remotes[top] = []git.Remote{{Name: "origin", URL: "../upstream.git"}}

	got := identity(t, repo.Finder{Git: g, Stop: base}, top)

	if want := strings.ToLower(filepath.ToSlash(filepath.Join(base, "upstream"))); got.Origin != want {
		t.Errorf("identity with a relative remote = %q, want %q", got.Origin, want)
	}
}

// A remote on the local disk is spelled as the disk spells it as far as
// terrace can open it, and as written past that, so clones of an original
// that's gone, spelled through a link or not, still agree.
func TestIdentityReadsALocalRemote(t *testing.T) {
	base := gittest.TempDir(t)
	top := filepath.Join(base, "infra")
	touch(t, filepath.Join(base, "real", "infra.bundle"))
	mkdirs(t, top)
	if err := os.Symlink(filepath.Join(base, "real"), filepath.Join(base, "alias")); err != nil {
		t.Fatal(err)
	}
	lock(t, filepath.Join(base, "locked"), 0)

	tests := []struct {
		name, remote, want string
	}{
		{"through a link, to an original that's gone", "alias/gone", "real/gone"},
		{"spelled plainly, to an original that's gone", "real/gone", "real/gone"},
		{"below a folder terrace may not read", "locked/infra", "locked/infra"},
		{"a bundle file through a link", "alias/infra.bundle", "real/infra.bundle"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newFakeGit()
			g.workTree(top, filepath.Join(top, ".git"))
			g.remotes[top] = []git.Remote{{Name: "origin", URL: filepath.Join(base, tt.remote)}}

			got := identity(t, repo.Finder{Git: g, Stop: base}, top)

			if want := strings.ToLower(filepath.ToSlash(filepath.Join(base, tt.want))); got.Origin != want {
				t.Errorf("identity with remote %s = %q, want %q", tt.remote, got.Origin, want)
			}
		})
	}
}

// A remote's path that could climb or skip a folder could name another
// repo's state folder: it's refused, never cleaned into one.
func TestIdentityRefusesARemotePathThatClimbs(t *testing.T) {
	for _, remote := range []string{
		"https://github.com/acme/../../../../tmp/x",
		"git@github.com:acme/../infra.git",
		"https://github.com/acme/./infra",
		"https://github.com/acme//infra",
		"https://github.com//acme/infra",
		"https://github.com/acme/infra%2F..%2F..%2Fother",
	} {
		t.Run(remote, func(t *testing.T) {
			top := gittest.TempDir(t)
			g := newFakeGit()
			g.workTree(top, filepath.Join(top, ".git"))
			g.remotes[top] = []git.Remote{{Name: "origin", URL: remote}}
			f := repo.Finder{Git: g, Stop: top}

			got, err := f.Identity(t.Context(), find(t, f, top))

			if !errors.Is(err, repo.ErrRemotePath) {
				t.Errorf("Identity with remote %s = %+v, %v, want ErrRemotePath", remote, got, err)
			}
		})
	}
}

func TestIdentityRefusesARemoteHostThatIsntAName(t *testing.T) {
	for _, remote := range []string{"#:acme/infra.git", ".:acme/infra.git", "ssh://[::1]/acme/infra"} {
		t.Run(remote, func(t *testing.T) {
			top := gittest.TempDir(t)
			g := newFakeGit()
			g.workTree(top, filepath.Join(top, ".git"))
			g.remotes[top] = []git.Remote{{Name: "origin", URL: remote}}
			f := repo.Finder{Git: g, Stop: top}

			got, err := f.Identity(t.Context(), find(t, f, top))

			if !errors.Is(err, repo.ErrRemoteHost) {
				t.Errorf("Identity with remote %s = %+v, %v, want ErrRemoteHost", remote, got, err)
			}
		})
	}
}

// Two checkouts below one git top whose folders differ only in case share
// an identity: it's lower case throughout.
func TestIdentityFoldsTheRootsPathBelowTheGitTop(t *testing.T) {
	top := gittest.TempDir(t)
	root := filepath.Join(top, "Estates", "East")
	mkdirs(t, root)
	touch(t, filepath.Join(root, repo.ConfigFile))
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"), root)
	g.remotes[top] = []git.Remote{{Name: "origin", URL: "https://GitHub.com/Acme/Infra.git"}}

	got := identity(t, repo.Finder{Git: g, Stop: top}, root)

	if want := (repo.Identity{Origin: "github.com/acme/infra", Sub: subPath(t, "estates/east")}); got != want {
		t.Errorf("identity = %+v, want %+v", got, want)
	}
}

// A root the disk lists decomposed has the identity of one written composed.
func TestIdentityComposesTheRootsPathBelowTheGitTop(t *testing.T) {
	top := gittest.TempDir(t)
	root := filepath.Join(top, "estates", "café")
	touch(t, filepath.Join(root, repo.ConfigFile))
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"), root)
	g.remotes[top] = []git.Remote{{Name: "origin", URL: "https://github.com/acme/infra.git"}}

	got := identity(t, repo.Finder{Git: g, Stop: top}, root)

	if want := (repo.Identity{Origin: "github.com/acme/infra", Sub: subPath(t, "estates/café")}); got != want {
		t.Errorf("identity = %+v, want %+v", got, want)
	}
}

func TestIdentityPrefersOrigin(t *testing.T) {
	top := gittest.TempDir(t)
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"))
	g.remotes[top] = []git.Remote{
		{Name: "alpha", URL: "https://github.com/acme/alpha.git"},
		{Name: "origin", URL: "https://github.com/acme/infra.git"},
	}

	if got := identity(t, repo.Finder{Git: g, Stop: top}, top); got.Origin != "github.com/acme/infra" {
		t.Errorf("identity = %q, want origin's github.com/acme/infra", got.Origin)
	}
}

func TestIdentityTakesTheFirstRemoteWithoutOrigin(t *testing.T) {
	top := gittest.TempDir(t)
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"))
	g.remotes[top] = []git.Remote{
		{Name: "fork", URL: "https://github.com/acme/fork.git"},
		{Name: "upstream", URL: "https://github.com/acme/upstream.git"},
	}

	if got := identity(t, repo.Finder{Git: g, Stop: top}, top); got.Origin != "github.com/acme/fork" {
		t.Errorf("identity = %q, want the first remote's github.com/acme/fork", got.Origin)
	}
}

func TestIdentityWithoutARemoteIsSharedByWorktrees(t *testing.T) {
	base := gittest.TempDir(t)
	main := filepath.Join(base, "infra")
	worktree := filepath.Join(base, "infra-feature")
	mkdirs(t, filepath.Join(main, ".git"), worktree)
	g := newFakeGit()
	g.workTree(main, filepath.Join(main, ".git"))
	g.workTree(worktree, filepath.Join(main, ".git"))
	f := repo.Finder{Git: g, Stop: base}

	want := repo.Identity{Origin: strings.ToLower(filepath.ToSlash(main)), Sub: unit.Root()}
	for _, dir := range []string{main, worktree} {
		t.Run(filepath.Base(dir), func(t *testing.T) {
			if got := identity(t, f, dir); got != want {
				t.Errorf("identity of %s = %+v, want the main worktree's %+v", dir, got, want)
			}
		})
	}
}

func TestIdentityOfARootBelowTheGitTopInAWorktree(t *testing.T) {
	base := gittest.TempDir(t)
	main := filepath.Join(base, "infra")
	worktree := filepath.Join(base, "infra-feature")
	mkdirs(t, filepath.Join(main, ".git"))
	east := filepath.Join(worktree, "estates", "east")
	touch(t, filepath.Join(east, repo.ConfigFile))
	g := newFakeGit()
	g.workTree(worktree, filepath.Join(main, ".git"), east)

	got := identity(t, repo.Finder{Git: g, Stop: base}, east)

	if want := (repo.Identity{Origin: strings.ToLower(filepath.ToSlash(main)), Sub: subPath(t, "estates/east")}); got != want {
		t.Errorf("identity of %s = %+v, want %+v", east, got, want)
	}
}

func TestIdentityKeepsTwoRootsInOneWorkTreeApart(t *testing.T) {
	top := gittest.TempDir(t)
	east, west := filepath.Join(top, "estates", "east"), filepath.Join(top, "estates", "west")
	touch(t, filepath.Join(east, repo.ConfigFile))
	touch(t, filepath.Join(west, repo.ConfigFile))
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"), east, west)
	g.remotes[top] = []git.Remote{{Name: "origin", URL: "git@github.com:acme/infra.git"}}
	f := repo.Finder{Git: g, Stop: top}

	tests := []struct {
		dir  string
		want repo.Identity
	}{
		{east, repo.Identity{Origin: "github.com/acme/infra", Sub: subPath(t, "estates/east")}},
		{west, repo.Identity{Origin: "github.com/acme/infra", Sub: subPath(t, "estates/west")}},
		{top, repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()}},
	}
	for _, tt := range tests {
		t.Run(filepath.Base(tt.dir), func(t *testing.T) {
			if got := identity(t, f, tt.dir); got != tt.want {
				t.Errorf("identity of %s = %+v, want %+v", tt.dir, got, tt.want)
			}
		})
	}
}

func TestIdentityOutsideGitIsTheRootsPath(t *testing.T) {
	root := gittest.TempDir(t)
	touch(t, filepath.Join(root, repo.ConfigFile))

	got := identity(t, repo.Finder{Git: newFakeGit(), Stop: root}, root)

	if want := (repo.Identity{Origin: strings.ToLower(filepath.ToSlash(root)), Sub: unit.Root()}); got != want {
		t.Errorf("identity = %+v, want %+v", got, want)
	}
}

func TestIdentityRefusesARootOutsideItsGitTop(t *testing.T) {
	base := gittest.TempDir(t)
	r := repo.Repo{Root: filepath.Join(base, "infra"), GitTop: filepath.Join(base, "other")}

	if got, err := (repo.Finder{Git: newFakeGit()}).Identity(t.Context(), r); err == nil {
		t.Errorf("Identity(%+v) = %+v, want an error", r, got)
	}
}

// D5: the repo's name comes from its identity, never the checkout's folder.
func TestIdentityName(t *testing.T) {
	tests := []struct {
		name string
		id   repo.Identity
		want string
	}{
		{"is the remote's last name", repo.Identity{Origin: "github.com/acme/infra", Sub: unit.Root()}, "infra"},
		{"is the main worktree's folder", repo.Identity{Origin: "/srv/infra", Sub: unit.Root()}, "infra"},
		{"is the root's folder below the git top", repo.Identity{Origin: "github.com/acme/infra", Sub: subPath(t, "estates/east")}, "east"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.id.Name(); got != tt.want {
				t.Errorf("%+v.Name() = %q, want %q", tt.id, got, tt.want)
			}
		})
	}
}
