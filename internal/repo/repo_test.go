package repo_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/repo"
)

// isolateGit keeps the user's and the system's git config out of a test's
// git commands, and the user's home out of the test.
func isolateGit(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	global := filepath.Join(home, "gitconfig")
	if err := os.WriteFile(global, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func gitInit(t *testing.T, dir string) {
	t.Helper()
	gitIn(t, dir, "init", "-q", "-b", "main")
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

func TestFindByConfigFile(t *testing.T) {
	isolateGit(t)
	top := tempDir(t)
	gitInit(t, top)
	root := filepath.Join(top, "estate")
	touch(t, filepath.Join(root, repo.ConfigFile))
	touch(t, filepath.Join(root, "acme-prod", repo.ConfigFile, "not-a-file"))
	cwd := filepath.Join(root, "acme-prod", "production")
	mkdirs(t, cwd)

	got, err := repo.Find(cwd)
	if err != nil {
		t.Fatal(err)
	}
	want := repo.Repo{Root: root, GitTop: top}
	if got != want {
		t.Errorf("Find(%s) = %+v, want %+v", cwd, got, want)
	}
	if got.ConfigPath() != filepath.Join(root, repo.ConfigFile) {
		t.Errorf("ConfigPath() = %s, want the root's %s", got.ConfigPath(), repo.ConfigFile)
	}
}

func TestFindByConfigFileOutsideGit(t *testing.T) {
	isolateGit(t)
	root := tempDir(t)
	touch(t, filepath.Join(root, repo.ConfigFile))
	cwd := filepath.Join(root, "acme-prod")
	mkdirs(t, cwd)

	got, err := repo.Find(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if want := (repo.Repo{Root: root}); got != want {
		t.Errorf("Find(%s) = %+v, want %+v", cwd, got, want)
	}
}

func TestFindByGitTop(t *testing.T) {
	isolateGit(t)
	top := tempDir(t)
	gitInit(t, top)
	cwd := filepath.Join(top, "acme-prod", "production")
	mkdirs(t, cwd)

	got, err := repo.Find(cwd)
	if err != nil {
		t.Fatal(err)
	}
	if want := (repo.Repo{Root: top, GitTop: top}); got != want {
		t.Errorf("Find(%s) = %+v, want %+v", cwd, got, want)
	}
}

func TestFindResolvesSymlinks(t *testing.T) {
	isolateGit(t)
	base := tempDir(t)
	root := filepath.Join(base, "infra")
	touch(t, filepath.Join(root, repo.ConfigFile))
	link := filepath.Join(base, "link")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}

	got, err := repo.Find(link)
	if err != nil {
		t.Fatal(err)
	}
	if got.Root != root {
		t.Errorf("Find(%s).Root = %s, want the physical %s", link, got.Root, root)
	}
}

func TestFindNeither(t *testing.T) {
	isolateGit(t)
	dir := filepath.Join(tempDir(t), "loose")
	mkdirs(t, dir)

	_, err := repo.Find(dir)
	noRepo, ok := errors.AsType[*repo.NoRepoError](err)
	if !ok {
		t.Fatalf("Find(%s) error = %v, want a NoRepoError", dir, err)
	}
	if noRepo.Dir != dir {
		t.Errorf("NoRepoError.Dir = %s, want %s", noRepo.Dir, dir)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindNoRepo {
		t.Errorf("kind = %q, want %q", kind, errkind.KindNoRepo)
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
		{"the root", root, ".", "."},
		{"a folder", root, "acme-prod/production", "acme-prod/production"},
		{"from below", prod, "..", "acme-prod"},
		{"the root from below", prod, "../..", "."},
		{"absolute", base, prod, "acme-prod/production"},
		{"through a link from outside", base, "into-prod", "acme-prod/production"},
		{"not there yet", root, "acme-prod/staging", "acme-prod/staging"},
		{"dot-dot after a link", root, "escape/../infra/acme-prod", "acme-prod"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := r.Target(tt.cwd, tt.target)
			if err != nil || got != tt.want {
				t.Errorf("Target(%s, %s) = %q, %v, want %q", tt.cwd, tt.target, got, err, tt.want)
			}
		})
	}
}

func TestTargetOutsideRoot(t *testing.T) {
	base := tempDir(t)
	root := filepath.Join(base, "infra")
	mkdirs(t, root, filepath.Join(base, "elsewhere"), filepath.Join(base, "infra-other"))
	if err := os.Symlink(filepath.Join(base, "elsewhere"), filepath.Join(root, "escape")); err != nil {
		t.Fatal(err)
	}
	r := repo.Repo{Root: root}

	tests := []struct {
		name, cwd, target string
	}{
		{"above", root, ".."},
		{"a sibling", root, "../elsewhere"},
		{"a sibling sharing the name's start", root, "../infra-other"},
		{"absolute", root, "/"},
		{"through a link", root, "escape"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := r.Target(tt.cwd, tt.target)
			outside, ok := errors.AsType[*repo.OutsideRootError](err)
			if !ok {
				t.Fatalf("Target(%s, %s) = %q, %v, want an OutsideRootError", tt.cwd, tt.target, got, err)
			}
			if outside.Target != tt.target || outside.Root != root {
				t.Errorf("OutsideRootError = %+v, want target %s and root %s", outside, tt.target, root)
			}
			if kind, _ := errkind.Of(err); kind != errkind.KindUsage {
				t.Errorf("kind = %q, want %q", kind, errkind.KindUsage)
			}
		})
	}
}
