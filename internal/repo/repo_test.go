package repo_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/git/gittest"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// fakeGit answers as git would for the folders a test seeded, each by its
// exact path; any other folder is in no work tree.
type fakeGit struct {
	tops    map[string]string
	common  map[string]string
	remotes map[string][]git.Remote
	err     error
}

func newFakeGit() *fakeGit {
	return &fakeGit{tops: map[string]string{}, common: map[string]string{}, remotes: map[string][]git.Remote{}}
}

func (f *fakeGit) TopLevel(_ context.Context, dir string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	top, ok := f.tops[dir]
	if !ok {
		return "", fmt.Errorf("git rev-parse in %s: %w", dir, git.ErrNotRepository)
	}
	return top, nil
}

// Tops gives the common git folder workTree seeded, or the top itself
// where it seeded none.
func (f *fakeGit) Tops(ctx context.Context, dir string) (top, common string, err error) {
	if top, err = f.TopLevel(ctx, dir); err != nil {
		return "", "", err
	}
	if common = f.common[top]; common == "" {
		common = top
	}
	return top, common, nil
}

func (f *fakeGit) CommonDir(_ context.Context, dir string) (string, error) {
	return f.common[dir], nil
}

func (f *fakeGit) Remotes(_ context.Context, dir string) ([]git.Remote, error) {
	return f.remotes[dir], nil
}

// workTree seeds a work tree at top, holding each of dirs, with its git
// folder at common.
func (f *fakeGit) workTree(top, common string, dirs ...string) {
	// git names only git folders that exist; one a test can't make reads as
	// none, and fails the test that leans on it.
	_ = os.MkdirAll(common, 0o755)
	f.tops[top] = top
	for _, d := range dirs {
		f.tops[d] = top
	}
	f.common[top] = common
}

func mkdirs(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func touch(t *testing.T, path string) {
	t.Helper()
	mkdirs(t, filepath.Dir(path))
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// lock makes dir with mode, and gives it back its search and write
// permission after, so the temporary folder can go.
func lock(t *testing.T, dir string, mode os.FileMode) {
	t.Helper()
	mkdirs(t, dir)
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
}

func find(t *testing.T, f repo.Finder, dir string) repo.Repo {
	t.Helper()
	r, err := f.Find(t.Context(), dir)
	if err != nil {
		t.Fatalf("Find(%s) error = %v", dir, err)
	}
	return r
}

func TestFindTakesTheFolderHoldingTheConfigFile(t *testing.T) {
	top := gittest.TempDir(t)
	root := filepath.Join(top, "estate")
	cwd := filepath.Join(root, "acme-prod", "production")
	mkdirs(t, cwd)
	touch(t, filepath.Join(root, repo.ConfigFile))
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"), root, cwd)

	got := find(t, repo.Finder{Git: g, Stop: top}, cwd)

	if want := (repo.Repo{Root: root, GitTop: top, Main: top, Config: filepath.Join(root, repo.ConfigFile)}); got != want {
		t.Errorf("Find(%s) = %+v, want %+v", cwd, got, want)
	}
}

func TestFindTakesTheConfigFileOutsideGit(t *testing.T) {
	stop := gittest.TempDir(t)
	root := filepath.Join(stop, "infra")
	cwd := filepath.Join(root, "acme-prod")
	mkdirs(t, cwd)
	touch(t, filepath.Join(root, repo.ConfigFile))

	got := find(t, repo.Finder{Git: newFakeGit(), Stop: stop}, cwd)

	if want := (repo.Repo{Root: root, Config: filepath.Join(root, repo.ConfigFile)}); got != want {
		t.Errorf("Find(%s) = %+v, want %+v", cwd, got, want)
	}
}

func TestFindTakesTheGitTopWithoutAConfigFile(t *testing.T) {
	top := gittest.TempDir(t)
	cwd := filepath.Join(top, "acme-prod", "production")
	mkdirs(t, cwd)
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"), cwd)

	got := find(t, repo.Finder{Git: g, Stop: top}, cwd)

	if want := (repo.Repo{Root: top, GitTop: top, Main: top}); got != want {
		t.Errorf("Find(%s) = %+v, want %+v", cwd, got, want)
	}
}

// D1: a worktree nested in another checkout never reads the checkout's
// config, though the checkout is its main worktree.
func TestFindReadsNoConfigFileAboveTheGitTop(t *testing.T) {
	checkout := gittest.TempDir(t)
	touch(t, filepath.Join(checkout, repo.ConfigFile))
	worktree := filepath.Join(checkout, ".claude", "worktrees", "feature")
	cwd := filepath.Join(worktree, "acme-prod")
	mkdirs(t, cwd)
	g := newFakeGit()
	g.workTree(checkout, filepath.Join(checkout, ".git"))
	g.workTree(worktree, filepath.Join(checkout, ".git"), cwd)

	got := find(t, repo.Finder{Git: g, Stop: checkout}, cwd)

	if want := (repo.Repo{Root: worktree, GitTop: worktree, Main: checkout}); got != want {
		t.Errorf("Find(%s) = %+v, want the worktree's own top, its main checkout the checkout's, %+v", cwd, got, want)
	}
}

// D2: a config file below another in one work tree is refused, naming both.
func TestFindRefusesANestedConfigFile(t *testing.T) {
	top := gittest.TempDir(t)
	inner := filepath.Join(top, "estates", "east")
	cwd := filepath.Join(inner, "acme-prod")
	mkdirs(t, cwd)
	touch(t, filepath.Join(top, repo.ConfigFile))
	touch(t, filepath.Join(inner, repo.ConfigFile))
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"), cwd)

	_, err := repo.Finder{Git: g, Stop: top}.Find(t.Context(), cwd)

	nested, ok := errors.AsType[*repo.NestedConfigError](err)
	if !ok {
		t.Fatalf("Find(%s) = %v, want a NestedConfigError", cwd, err)
	}
	want := repo.NestedConfigError{Inner: filepath.Join(inner, repo.ConfigFile), Outer: filepath.Join(top, repo.ConfigFile)}
	if *nested != want {
		t.Errorf("NestedConfigError = %+v, want %+v", *nested, want)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
		t.Errorf("kind = %q, want %q", kind, errkind.KindConfig)
	}
}

func TestFindTakesSiblingEstatesApart(t *testing.T) {
	top := gittest.TempDir(t)
	east, west := filepath.Join(top, "estates", "east"), filepath.Join(top, "estates", "west")
	touch(t, filepath.Join(east, repo.ConfigFile))
	touch(t, filepath.Join(west, repo.ConfigFile))
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"), east, west)

	for _, root := range []string{east, west} {
		t.Run(filepath.Base(root), func(t *testing.T) {
			if got := find(t, repo.Finder{Git: g, Stop: top}, root); got.Root != root {
				t.Errorf("Find(%s).Root = %s, want %s", root, got.Root, root)
			}
		})
	}
}

func TestFindResolvesSymlinks(t *testing.T) {
	base := gittest.TempDir(t)
	root := filepath.Join(base, "infra")
	touch(t, filepath.Join(root, repo.ConfigFile))
	link := filepath.Join(base, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}

	got := find(t, repo.Finder{Git: newFakeGit(), Stop: base}, link)

	if got.Root != root {
		t.Errorf("Find(%s).Root = %s, want the physical %s", link, got.Root, root)
	}
}

// 2.1.2: with neither, terrace says so, for the folder it searched from.
func TestFindWithNeitherNamesTheConfigFile(t *testing.T) {
	stop := gittest.TempDir(t)
	dir := filepath.Join(stop, "loose")
	mkdirs(t, dir)

	_, err := repo.Finder{Git: newFakeGit(), Stop: stop}.Find(t.Context(), dir)

	noRepo, ok := errors.AsType[*repo.NoRepoError](err)
	if !ok {
		t.Fatalf("Find(%s) = %v, want a NoRepoError", dir, err)
	}
	if noRepo.Dir != dir {
		t.Errorf("NoRepoError.Dir = %s, want %s", noRepo.Dir, dir)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindNoRepo {
		t.Errorf("kind = %q, want %q", kind, errkind.KindNoRepo)
	}
}

// unreadableConfig is a repo at stop/infra whose own config file is still to
// be placed, below a readable one at stop that the search must not reach.
func unreadableConfig(t *testing.T) (stop, root, path string) {
	t.Helper()
	stop = gittest.TempDir(t)
	root = filepath.Join(stop, "infra")
	mkdirs(t, root)
	touch(t, filepath.Join(stop, repo.ConfigFile))
	return stop, root, filepath.Join(root, repo.ConfigFile)
}

func checkConfigFileError(t *testing.T, err error, path string) {
	t.Helper()
	cfgErr, ok := errors.AsType[*repo.ConfigFileError](err)
	if !ok || cfgErr.Path != path {
		t.Fatalf("Find error = %v, want a ConfigFileError for %s", err, path)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
		t.Errorf("kind = %q, want %q", kind, errkind.KindConfig)
	}
}

func TestFindRefusesAConfigLinkLeadingNowhere(t *testing.T) {
	stop, root, path := unreadableConfig(t)
	if err := os.Symlink(filepath.Join(root, "gone.hcl"), path); err != nil {
		t.Fatal(err)
	}

	_, err := repo.Finder{Git: newFakeGit(), Stop: stop}.Find(t.Context(), root)

	checkConfigFileError(t, err, path)
}

func TestFindRefusesAConfigFolder(t *testing.T) {
	stop, root, path := unreadableConfig(t)
	mkdirs(t, path)

	_, err := repo.Finder{Git: newFakeGit(), Stop: stop}.Find(t.Context(), root)

	checkConfigFileError(t, err, path)
}

func TestFindReturnsGitsFailures(t *testing.T) {
	dir := gittest.TempDir(t)
	broken := errors.New("gitfile does not point to a valid repository")
	g := newFakeGit()
	g.err = broken

	_, err := repo.Finder{Git: g, Stop: dir}.Find(t.Context(), dir)

	if !errors.Is(err, broken) {
		t.Errorf("Find(%s) = %v, want git's error, not a repo or none", dir, err)
	}
}

func TestFindRefusesARelativeFolder(t *testing.T) {
	_, err := repo.Finder{Git: newFakeGit(), Stop: gittest.TempDir(t)}.Find(t.Context(), "acme-prod")

	if !errors.Is(err, repo.ErrRelative) {
		t.Errorf("Find(acme-prod) = %v, want ErrRelative", err)
	}
}

// caseInsensitive reports whether dir's disk ignores case, as macOS's does
// by default.
func caseInsensitive(t *testing.T, dir string) bool {
	t.Helper()
	probe := filepath.Join(dir, "CaseProbe")
	mkdirs(t, probe)
	_, err := os.Stat(filepath.Join(dir, "caseprobe"))
	return err == nil
}

func TestFindSpellsPathsAsTheDiskDoes(t *testing.T) {
	base := gittest.TempDir(t)
	if !caseInsensitive(t, base) {
		t.Skip("the disk under the temporary folder heeds case")
	}
	top := filepath.Join(base, "Infra")
	cwd := filepath.Join(top, "acme-prod", "Production")
	mkdirs(t, cwd)
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"), cwd)
	typed := filepath.Join(base, "infra", "ACME-PROD", "production")

	r := find(t, repo.Finder{Git: g, Stop: base}, typed)

	if want := (repo.Repo{Root: top, GitTop: top, Main: top}); r != want {
		t.Errorf("Find(%s) = %+v, want %+v", typed, r, want)
	}
	target, err := (repo.Finder{Git: g}).Target(t.Context(), r, repo.TargetInput{Cwd: typed, Target: "."})
	if err != nil || target.String() != "acme-prod/Production" {
		t.Errorf("Target(. from %s) = %q, %v, want acme-prod/Production", typed, target, err)
	}
}

// D1 under Unicode normalisation: git may spell its top composed where the
// disk lists it decomposed. The search still stops at the top, and never
// reads the config above it.
func TestFindStopsAtTheGitTopSpelledInAnotherNormalForm(t *testing.T) {
	base := gittest.TempDir(t)
	decomposed, composed := "café", "café"
	top := filepath.Join(base, decomposed)
	cwd := filepath.Join(top, "acme-prod")
	mkdirs(t, cwd)
	if _, err := os.Stat(filepath.Join(base, composed)); err != nil {
		t.Skip("the disk under the temporary folder heeds Unicode normalisation")
	}
	touch(t, filepath.Join(base, repo.ConfigFile))
	g := newFakeGit()
	g.tops[cwd] = filepath.Join(base, composed)

	got := find(t, repo.Finder{Git: g, Stop: base}, filepath.Join(base, composed, "acme-prod"))

	if want := (repo.Repo{Root: top, GitTop: top, Main: top}); got != want {
		t.Errorf("Find = %+v, want the top as the disk lists it, %+v", got, want)
	}
}

// A folder git places in a work tree whose top isn't above it fails closed.
func TestFindRefusesAGitTopNotAboveTheFolder(t *testing.T) {
	base := gittest.TempDir(t)
	cwd := filepath.Join(base, "infra", "acme-prod")
	elsewhere := filepath.Join(base, "elsewhere")
	mkdirs(t, cwd, elsewhere)
	touch(t, filepath.Join(cwd, repo.ConfigFile))
	touch(t, filepath.Join(base, "infra", repo.ConfigFile))
	g := newFakeGit()
	g.tops[cwd] = elsewhere

	_, err := repo.Finder{Git: g, Stop: base}.Find(t.Context(), cwd)

	if !errors.Is(err, repo.ErrOutsideGitTop) {
		t.Errorf("Find(%s) with git's top at %s = %v, want ErrOutsideGitTop, not configs nested", cwd, elsewhere, err)
	}
}

// macOS's /System/Volumes/Data firmlinks give a second spelling of a
// folder; F_GETPATH always gives the plain one. A folder given through the
// firmlink, or a top git gives through it, is the plain folder.
func TestFindSpellsAFirmlinkedFolderPlainly(t *testing.T) {
	top := gittest.TempDir(t)
	firm := filepath.Join("/System/Volumes/Data", top)
	if a, b := statOf(t, top), statOf(t, firm); b == nil || !os.SameFile(a, b) {
		t.Skip("the temporary folder has no firmlinked spelling")
	}
	plainCwd := filepath.Join(top, "acme-prod")
	mkdirs(t, plainCwd)

	tests := []struct {
		name, cwd, gitTop string
	}{
		{"a folder given through the firmlink", filepath.Join(firm, "acme-prod"), top},
		{"a top git gives through the firmlink", plainCwd, firm},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := newFakeGit()
			g.tops[plainCwd] = tt.gitTop

			got := find(t, repo.Finder{Git: g, Stop: top}, tt.cwd)

			if want := (repo.Repo{Root: top, GitTop: top, Main: top}); got != want {
				t.Errorf("Find(%s) with git's top %s = %+v, want %+v", tt.cwd, tt.gitTop, got, want)
			}
		})
	}
}

// A folder terrace may only search, not list, is still a folder to start
// from.
func TestFindFromAFolderItMayOnlySearch(t *testing.T) {
	stop := gittest.TempDir(t)
	root := filepath.Join(stop, "infra")
	cwd := filepath.Join(root, "acme-prod")
	touch(t, filepath.Join(root, repo.ConfigFile))
	lock(t, cwd, 0o111)

	got := find(t, repo.Finder{Git: newFakeGit(), Stop: stop}, cwd)

	if want := (repo.Repo{Root: root, Config: filepath.Join(root, repo.ConfigFile)}); got != want {
		t.Errorf("Find(%s) = %+v, want %+v", cwd, got, want)
	}
}

func statOf(t *testing.T, p string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(p)
	if err != nil {
		return nil
	}
	return info
}
