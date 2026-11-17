package repo_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/repo"
)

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

func (f *fakeGit) CommonDir(_ context.Context, dir string) (string, error) {
	return f.common[dir], nil
}

func (f *fakeGit) Remotes(_ context.Context, dir string) ([]git.Remote, error) {
	return f.remotes[dir], nil
}

// workTree seeds a work tree at top, holding each of dirs, with its git
// folder at common.
func (f *fakeGit) workTree(top, common string, dirs ...string) {
	f.tops[top] = top
	for _, d := range dirs {
		f.tops[d] = top
	}
	f.common[top] = common
}

// tempDir is a fresh folder's physical path, since the system's temporary
// folder can sit behind a symlink, as on macOS.
func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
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

func find(t *testing.T, f repo.Finder, dir string) repo.Repo {
	t.Helper()
	r, err := f.Find(t.Context(), dir)
	if err != nil {
		t.Fatalf("Find(%s) error = %v", dir, err)
	}
	return r
}

func TestFindTakesTheFolderHoldingTheConfigFile(t *testing.T) {
	top := tempDir(t)
	root := filepath.Join(top, "estate")
	cwd := filepath.Join(root, "acme-prod", "production")
	mkdirs(t, cwd)
	touch(t, filepath.Join(root, repo.ConfigFile))
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"), root, cwd)

	got := find(t, repo.Finder{Git: g, Stop: top}, cwd)

	if want := (repo.Repo{Root: root, GitTop: top}); got != want {
		t.Errorf("Find(%s) = %+v, want %+v", cwd, got, want)
	}
}

func TestFindTakesTheConfigFileOutsideGit(t *testing.T) {
	stop := tempDir(t)
	root := filepath.Join(stop, "infra")
	cwd := filepath.Join(root, "acme-prod")
	mkdirs(t, cwd)
	touch(t, filepath.Join(root, repo.ConfigFile))

	got := find(t, repo.Finder{Git: newFakeGit(), Stop: stop}, cwd)

	if want := (repo.Repo{Root: root}); got != want {
		t.Errorf("Find(%s) = %+v, want %+v", cwd, got, want)
	}
}

func TestFindTakesTheGitTopWithoutAConfigFile(t *testing.T) {
	top := tempDir(t)
	cwd := filepath.Join(top, "acme-prod", "production")
	mkdirs(t, cwd)
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"), cwd)

	got := find(t, repo.Finder{Git: g, Stop: top}, cwd)

	if want := (repo.Repo{Root: top, GitTop: top}); got != want {
		t.Errorf("Find(%s) = %+v, want %+v", cwd, got, want)
	}
}

// D1: a worktree nested in another checkout never reads the checkout's
// config.
func TestFindReadsNoConfigFileAboveTheGitTop(t *testing.T) {
	checkout := tempDir(t)
	touch(t, filepath.Join(checkout, repo.ConfigFile))
	worktree := filepath.Join(checkout, ".claude", "worktrees", "feature")
	cwd := filepath.Join(worktree, "acme-prod")
	mkdirs(t, cwd)
	g := newFakeGit()
	g.workTree(checkout, filepath.Join(checkout, ".git"))
	g.workTree(worktree, filepath.Join(checkout, ".git"), cwd)

	got := find(t, repo.Finder{Git: g, Stop: checkout}, cwd)

	if want := (repo.Repo{Root: worktree, GitTop: worktree}); got != want {
		t.Errorf("Find(%s) = %+v, want the worktree's own top %+v", cwd, got, want)
	}
}

// D2: a config file below another in one work tree is refused, naming both.
func TestFindRefusesANestedConfigFile(t *testing.T) {
	top := tempDir(t)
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
	top := tempDir(t)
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
	base := tempDir(t)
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

// 2.1.2: with neither, terrace names the file that would make a repo.
func TestFindWithNeitherNamesTheConfigFile(t *testing.T) {
	stop := tempDir(t)
	dir := filepath.Join(stop, "loose")
	mkdirs(t, dir)

	_, err := repo.Finder{Git: newFakeGit(), Stop: stop}.Find(t.Context(), dir)

	noRepo, ok := errors.AsType[*repo.NoRepoError](err)
	if !ok {
		t.Fatalf("Find(%s) = %v, want a NoRepoError", dir, err)
	}
	if noRepo.Dir != dir || !strings.Contains(err.Error(), repo.ConfigFile) {
		t.Errorf("NoRepoError = %q for %s, want one naming %s and %s", err, noRepo.Dir, dir, repo.ConfigFile)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindNoRepo {
		t.Errorf("kind = %q, want %q", kind, errkind.KindNoRepo)
	}
}

// unreadableConfig is a repo at stop/infra whose own config file is still to
// be placed, below a readable one at stop that the search must not reach.
func unreadableConfig(t *testing.T) (stop, root, path string) {
	t.Helper()
	stop = tempDir(t)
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
	dir := tempDir(t)
	broken := errors.New("gitfile does not point to a valid repository")
	g := newFakeGit()
	g.err = broken

	_, err := repo.Finder{Git: g, Stop: dir}.Find(t.Context(), dir)

	if !errors.Is(err, broken) {
		t.Errorf("Find(%s) = %v, want git's error, not a repo or none", dir, err)
	}
}

func TestFindRefusesARelativeFolder(t *testing.T) {
	_, err := repo.Finder{Git: newFakeGit(), Stop: tempDir(t)}.Find(t.Context(), "acme-prod")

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
	base := tempDir(t)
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

	if want := (repo.Repo{Root: top, GitTop: top}); r != want {
		t.Errorf("Find(%s) = %+v, want %+v", typed, r, want)
	}
	target, err := r.Target(repo.TargetInput{Cwd: typed, Target: "."})
	if err != nil || target.String() != "acme-prod/Production" {
		t.Errorf("Target(. from %s) = %q, %v, want acme-prod/Production", typed, target, err)
	}
}

func TestTarget(t *testing.T) {
	base := tempDir(t)
	root := filepath.Join(base, "infra")
	prod := filepath.Join(root, "acme-prod", "production")
	outside := filepath.Join(base, "elsewhere")
	mkdirs(t, prod, outside)
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(prod, filepath.Join(base, "into-prod")); err != nil {
		t.Fatal(err)
	}
	r := repo.Repo{Root: root}

	tests := []struct {
		name, cwd, target, want string
	}{
		{"reads the root as .", root, ".", "."},
		{"reads a folder", root, "acme-prod/production", "acme-prod/production"},
		{"reads a ./ folder", root, "./acme-prod/production", "acme-prod/production"},
		{"reads .. from below", prod, "..", "acme-prod"},
		{"reads the root from below", prod, "../..", "."},
		{"reads an absolute path", base, prod, "acme-prod/production"},
		{"follows a link from outside", base, "into-prod", "acme-prod/production"},
		{"takes a folder not there yet", root, "acme-prod/staging", "acme-prod/staging"},
		{"leaves a link's folder on a ..", root, "escape/../infra/acme-prod", "acme-prod"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := r.Target(repo.TargetInput{Cwd: tt.cwd, Target: tt.target})
			if err != nil || got.String() != tt.want {
				t.Errorf("Target(%s from %s) = %q, %v, want %q", tt.target, tt.cwd, got, err, tt.want)
			}
		})
	}
}

func TestTargetRefuses(t *testing.T) {
	base := tempDir(t)
	root := filepath.Join(base, "infra")
	mkdirs(t, root, filepath.Join(base, "elsewhere"), filepath.Join(base, "infra-other"))
	if err := os.Symlink(filepath.Join(base, "elsewhere"), filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	r := repo.Repo{Root: root}

	tests := []struct {
		name, target string
		want         error
	}{
		{"the folder above", "..", repo.ErrOutsideRoot},
		{"a sibling", "../elsewhere", repo.ErrOutsideRoot},
		{"a sibling sharing the name's start", "../infra-other", repo.ErrOutsideRoot},
		{"the filesystem's root", "/", repo.ErrOutsideRoot},
		{"a link leading out", "escape", repo.ErrOutsideRoot},
		{"a .. after a folder not there", "ghost/../acme-prod", repo.ErrClimbsFromMissing},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := r.Target(repo.TargetInput{Cwd: root, Target: tt.target})
			targetErr, ok := errors.AsType[*repo.TargetError](err)
			if !ok || !errors.Is(err, tt.want) {
				t.Fatalf("Target(%s) = %q, %v, want a TargetError matching %v", tt.target, got, err, tt.want)
			}
			if targetErr.Target != tt.target || targetErr.Root != root {
				t.Errorf("TargetError = %+v, want target %s and root %s", targetErr, tt.target, root)
			}
			if kind, _ := errkind.Of(err); kind != errkind.KindUsage {
				t.Errorf("kind = %q, want %q", kind, errkind.KindUsage)
			}
		})
	}
}
