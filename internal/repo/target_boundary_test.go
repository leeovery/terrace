package repo_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/repo"
)

// danglingLinks makes, at top, a root with a terrace.hcl, a sibling estate
// and a nested worktree, a folder outside it, and a link from the root to a
// folder not there yet in each.
func danglingLinks(t *testing.T, top string) {
	t.Helper()
	mkdirs(t, filepath.Join(top, "estates", "east"), filepath.Join(top, ".claude", "worktrees", "feature"), filepath.Join(filepath.Dir(top), "elsewhere"))
	touch(t, filepath.Join(top, repo.ConfigFile))
	touch(t, filepath.Join(top, "estates", "east", repo.ConfigFile))
	for link, dest := range danglingLinkDests() {
		if err := os.Symlink(dest, filepath.Join(top, link)); err != nil {
			t.Fatal(err)
		}
	}
}

func danglingLinkDests() map[string]string {
	return map[string]string{
		"to-east": "estates/east/new",
		"to-wt":   ".claude/worktrees/feature/new",
		"out":     "../elsewhere/new",
	}
}

// A link whose destination isn't there yet could lead anywhere once it is:
// a path through one is refused, naming the link.
func TestTargetRefusesALinkWithAMissingDestination(t *testing.T) {
	top := filepath.Join(tempDir(t), "infra")
	danglingLinks(t, top)
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"))
	g.workTree(filepath.Join(top, ".claude", "worktrees", "feature"), filepath.Join(top, ".git"))
	r := repo.Repo{Root: top, GitTop: top, Config: filepath.Join(top, repo.ConfigFile)}

	for link := range danglingLinkDests() {
		for _, target := range []string{link, link + "/app"} {
			t.Run(target, func(t *testing.T) {
				_, err := repo.Finder{Git: g}.Target(t.Context(), r, repo.TargetInput{Cwd: top, Target: target})

				checkDanglingLink(t, err, repo.TargetError{Target: target, Root: top}, filepath.Join(top, link))
			})
		}
	}
}

func checkDanglingLink(t *testing.T, err error, want repo.TargetError, link string) {
	t.Helper()
	targetErr, ok := errors.AsType[*repo.TargetError](err)
	dangling, isLink := errors.AsType[*repo.DanglingLinkError](err)
	if !ok || !isLink || !errors.Is(err, repo.ErrDanglingLink) {
		t.Fatalf("Target(%s) = %v, want a TargetError for a dangling link", want.Target, err)
	}
	if targetErr.Target != want.Target || targetErr.Root != want.Root || dangling.Link != link {
		t.Errorf("TargetError = %+v for link %s, want target %s, root %s, link %s", targetErr, dangling.Link, want.Target, want.Root, link)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindUsage {
		t.Errorf("kind = %q, want %q", kind, errkind.KindUsage)
	}
}

// A target is a folder: a file, or a path through one, is a usage error,
// never a config file terrace failed to read.
func TestTargetRefusesAFile(t *testing.T) {
	root := tempDir(t)
	file := filepath.Join(root, "acme-prod", "app", "terragrunt.hcl")
	touch(t, file)
	if err := os.Symlink(file, filepath.Join(root, "filelink")); err != nil {
		t.Fatal(err)
	}
	r := repo.Repo{Root: root}

	for _, target := range []string{
		"acme-prod/app/terragrunt.hcl",
		"acme-prod/app/terragrunt.hcl/inner",
		"acme-prod/app/terragrunt.hcl/..",
		"filelink/..",
	} {
		t.Run(target, func(t *testing.T) {
			_, err := repo.Finder{Git: newFakeGit()}.Target(t.Context(), r, repo.TargetInput{Cwd: root, Target: target})

			targetErr, ok := errors.AsType[*repo.TargetError](err)
			if !ok || !errors.Is(err, repo.ErrNotFolder) || targetErr.Target != target || targetErr.Root != root {
				t.Errorf("Target(%s) = %v, want a TargetError for %s matching ErrNotFolder", target, err, target)
			}
		})
	}
}

// A target outside the root, in a folder terrace may not read, is outside
// the root, not a config file it failed to read.
func TestTargetOutsideTheRootReadsNoConfig(t *testing.T) {
	base := tempDir(t)
	root := filepath.Join(base, "infra")
	locked := filepath.Join(base, "locked")
	mkdirs(t, root, locked)
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) }) // so the temporary folder can go

	_, err := repo.Finder{Git: newFakeGit()}.Target(t.Context(), repo.Repo{Root: root}, repo.TargetInput{Cwd: root, Target: "../locked"})

	if !errors.Is(err, repo.ErrOutsideRoot) {
		t.Errorf("Target(../locked) = %v, want ErrOutsideRoot", err)
	}
}

// A clone whose work tree is set to the root's gives the root's top, but a
// git folder of its own.
func TestTargetRefusesACloneWorkingInTheRootsTree(t *testing.T) {
	top := tempDir(t)
	clone := filepath.Join(top, "vendor", "modules")
	cloneGit := filepath.Join(clone, ".git")
	mkdirs(t, cloneGit)
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"), clone)
	g.gitDirs[clone] = cloneGit
	r := repo.Repo{Root: top, GitTop: top}

	_, err := repo.Finder{Git: g}.Target(t.Context(), r, repo.TargetInput{Cwd: top, Target: "vendor/modules"})

	checkBoundaryError(t, err, repo.BoundaryError{Target: "vendor/modules", Root: top, Other: cloneGit, Err: repo.ErrOtherWorkTree})
}

// A folder git finds a repo at but no work tree, or whose .git leads
// nowhere, is no part of the root's tree.
func TestTargetRefusesAFolderGitCantPlace(t *testing.T) {
	top := tempDir(t)
	tests := []struct {
		name, target string
		gitErr, want error
	}{
		{"a nested bare repo", "modules.git", git.ErrNoWorkTree, repo.ErrGitFolder},
		{"the git folder", ".git", git.ErrNoWorkTree, repo.ErrGitFolder},
		{"a folder in the git folder", ".git/objects", git.ErrNoWorkTree, repo.ErrGitFolder},
		{"a .git file leading nowhere", "broken", git.ErrBrokenRepository, repo.ErrBrokenWorkTree},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(top, tt.target)
			mkdirs(t, dir)
			g := newFakeGit()
			g.workTree(top, filepath.Join(top, ".git"))
			g.errs[dir] = tt.gitErr

			_, err := repo.Finder{Git: g}.Target(t.Context(), repo.Repo{Root: top, GitTop: top}, repo.TargetInput{Cwd: top, Target: tt.target})

			checkBoundaryError(t, err, repo.BoundaryError{Target: tt.target, Root: top, Other: dir, Err: tt.want})
		})
	}
}

// With core.worktree set, git gives the top for a folder in the root's own
// git folder: it's still no part of the work tree.
func TestTargetRefusesTheRootsGitFolderWhereGitGivesTheTop(t *testing.T) {
	top := tempDir(t)
	gitDir := filepath.Join(top, ".git")
	objects := filepath.Join(gitDir, "objects")
	mkdirs(t, objects)
	g := newFakeGit()
	g.workTree(top, gitDir, gitDir, objects)
	r := repo.Repo{Root: top, GitTop: top}

	for target, deepest := range map[string]string{".git": gitDir, ".git/objects": objects, ".git/new": gitDir} {
		t.Run(target, func(t *testing.T) {
			_, err := repo.Finder{Git: g}.Target(t.Context(), r, repo.TargetInput{Cwd: top, Target: target})

			checkBoundaryError(t, err, repo.BoundaryError{Target: target, Root: top, Other: deepest, Err: repo.ErrGitFolder})
		})
	}
}

// A link that loops leads nowhere, as one to a missing folder does.
func TestTargetRefusesALinkThatLoops(t *testing.T) {
	root := tempDir(t)
	for link, dest := range map[string]string{"loop": "loop", "a": "b", "b": "a"} {
		if err := os.Symlink(dest, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	r := repo.Repo{Root: root}

	for _, link := range []string{"loop", "a"} {
		t.Run(link, func(t *testing.T) {
			_, err := repo.Finder{Git: newFakeGit()}.Target(t.Context(), r, repo.TargetInput{Cwd: root, Target: link})

			checkDanglingLink(t, err, repo.TargetError{Target: link, Root: root}, filepath.Join(root, link))
		})
	}
}

// A link inside the root's own estate to a folder not there yet is refused
// too: once there, it could be anywhere.
func TestTargetRefusesALinkWithAMissingDestinationInTheEstate(t *testing.T) {
	root := tempDir(t)
	mkdirs(t, filepath.Join(root, "acme-prod"))
	if err := os.Symlink("../acme-staging/app", filepath.Join(root, "acme-prod", "new")); err != nil {
		t.Fatal(err)
	}

	_, err := repo.Finder{Git: newFakeGit()}.Target(t.Context(), repo.Repo{Root: root}, repo.TargetInput{Cwd: root, Target: "acme-prod/new"})

	checkDanglingLink(t, err, repo.TargetError{Target: "acme-prod/new", Root: root}, filepath.Join(root, "acme-prod", "new"))
}
