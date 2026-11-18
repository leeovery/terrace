package repo_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/repo"
)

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
		{"leaves a link's folder on a ..", root, "escape/../infra/acme-prod", "acme-prod"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := repo.Finder{Git: newFakeGit()}.Target(t.Context(), r, repo.TargetInput{Cwd: tt.cwd, Target: tt.target})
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
	file := filepath.Join(root, "acme-prod", "app", "terragrunt.hcl")
	touch(t, file)
	locked := filepath.Join(root, "locked")
	mkdirs(t, locked)
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) }) // so the temporary folder can go
	for link, dest := range map[string]string{
		"escape":   filepath.Join(base, "elsewhere"),
		"dangling": "acme-staging/app",
		"loop":     "loop",
		"filelink": file,
	} {
		if err := os.Symlink(dest, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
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
		{"a folder not there", "acme-staging", repo.ErrNotFound},
		{"a .. after a folder not there", "ghost/../acme-prod", repo.ErrNotFound},
		{"a link leading nowhere", "dangling", repo.ErrNotFound},
		{"a path through a link leading nowhere", "dangling/app", repo.ErrNotFound},
		{"a link that loops", "loop", repo.ErrNotFound},
		{"a file", "acme-prod/app/terragrunt.hcl", repo.ErrNotFolder},
		{"a path through a file", "acme-prod/app/terragrunt.hcl/inner", repo.ErrNotFolder},
		{"a .. after a file", "acme-prod/app/terragrunt.hcl/..", repo.ErrNotFolder},
		{"a .. after a link to a file", "filelink/..", repo.ErrNotFolder},
		{"a folder terrace may not read", "locked", repo.ErrUnreadable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := repo.Finder{Git: newFakeGit()}.Target(t.Context(), r, repo.TargetInput{Cwd: root, Target: tt.target})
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

// checkBoundaryError checks err is want, of kind config.
func checkBoundaryError(t *testing.T, err error, want repo.BoundaryError) {
	t.Helper()
	boundary, ok := errors.AsType[*repo.BoundaryError](err)
	if !ok || !errors.Is(err, want.Err) {
		t.Fatalf("Target(%s) = %v, want a BoundaryError matching %v", want.Target, err, want.Err)
	}
	if *boundary != want {
		t.Errorf("BoundaryError = %+v, want %+v", *boundary, want)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
		t.Errorf("kind = %q, want %q", kind, errkind.KindConfig)
	}
}

// A nested worktree, clone or submodule, targeted from the checkout around
// it, is another work tree: its own rules, never the outer config's.
func TestTargetRefusesAnotherWorkTree(t *testing.T) {
	top := tempDir(t)
	touch(t, filepath.Join(top, repo.ConfigFile))
	nested := filepath.Join(top, ".claude", "worktrees", "feature")
	app := filepath.Join(nested, "acme-prod", "app")
	loose := filepath.Join(top, "vendored")
	mkdirs(t, app, loose)
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"))
	g.workTree(nested, filepath.Join(top, ".git"), app)
	r := repo.Repo{Root: top, GitTop: top, Config: filepath.Join(top, repo.ConfigFile)}

	tests := []struct {
		name, target, other string
	}{
		{"the nested work tree's top", ".claude/worktrees/feature", nested},
		{"a folder in it", ".claude/worktrees/feature/acme-prod/app", nested},
		{"a folder git places in no work tree", "vendored", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := repo.Finder{Git: g}.Target(t.Context(), r, repo.TargetInput{Cwd: top, Target: tt.target})

			checkBoundaryError(t, err, repo.BoundaryError{Target: tt.target, Root: top, Other: tt.other, Err: repo.ErrOtherWorkTree})
		})
	}
}

// A terrace.hcl between the root and the target sets another estate's rules,
// whether the root has a config of its own or not.
func TestTargetRefusesAnotherConfig(t *testing.T) {
	tests := []struct {
		name       string
		rootConfig bool
		target     string
	}{
		{"below the root's config, at the inner one", true, "estates/east"},
		{"below the root's config, under the inner one", true, "estates/east/acme-prod/app"},
		{"at a git top with no config, a sibling estate's", false, "estates/east"},
		{"at a git top with no config, under a sibling estate's", false, "estates/east/acme-prod/app"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			top := tempDir(t)
			east := filepath.Join(top, "estates", "east")
			app := filepath.Join(east, "acme-prod", "app")
			mkdirs(t, app)
			touch(t, filepath.Join(east, repo.ConfigFile))
			r := repo.Repo{Root: top, GitTop: top}
			if tt.rootConfig {
				r.Config = filepath.Join(top, repo.ConfigFile)
				touch(t, r.Config)
			}
			g := newFakeGit()
			g.workTree(top, filepath.Join(top, ".git"), east, app)

			_, err := repo.Finder{Git: g}.Target(t.Context(), r, repo.TargetInput{Cwd: top, Target: tt.target})

			checkBoundaryError(t, err, repo.BoundaryError{Target: tt.target, Root: top, Other: filepath.Join(east, repo.ConfigFile), Err: repo.ErrOtherConfig})
		})
	}
}

// Outside git, the terrace.hcl rule stands alone: git isn't asked.
func TestTargetOutsideGitAsksOnlyForConfigs(t *testing.T) {
	root := tempDir(t)
	touch(t, filepath.Join(root, repo.ConfigFile))
	east := filepath.Join(root, "estates", "east")
	touch(t, filepath.Join(east, repo.ConfigFile))
	mkdirs(t, filepath.Join(root, "acme-prod", "app"))
	g := newFakeGit()
	g.err = errors.New("git was asked")
	r := repo.Repo{Root: root, Config: filepath.Join(root, repo.ConfigFile)}
	f := repo.Finder{Git: g}

	if got, err := f.Target(t.Context(), r, repo.TargetInput{Cwd: root, Target: "acme-prod/app"}); err != nil || got.String() != "acme-prod/app" {
		t.Errorf("Target(acme-prod/app) = %q, %v, want acme-prod/app", got, err)
	}
	_, err := f.Target(t.Context(), r, repo.TargetInput{Cwd: root, Target: "estates/east"})
	checkBoundaryError(t, err, repo.BoundaryError{Target: "estates/east", Root: root, Other: filepath.Join(east, repo.ConfigFile), Err: repo.ErrOtherConfig})
}

// The root's own config, and the root's own work tree, are no boundary.
func TestTargetTakesTheRootsOwnWorkTreeAndConfig(t *testing.T) {
	top := tempDir(t)
	root := filepath.Join(top, "estate")
	app := filepath.Join(root, "acme-prod", "app")
	mkdirs(t, app)
	touch(t, filepath.Join(root, repo.ConfigFile))
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"), root, app)
	r := repo.Repo{Root: root, GitTop: top, Config: filepath.Join(root, repo.ConfigFile)}

	for _, target := range []string{".", "acme-prod/app"} {
		t.Run(target, func(t *testing.T) {
			got, err := repo.Finder{Git: g}.Target(t.Context(), r, repo.TargetInput{Cwd: root, Target: target})
			if err != nil || got.String() != target {
				t.Errorf("Target(%s) = %q, %v, want %s", target, got, err, target)
			}
		})
	}
}

// Any failure git gives for a target, as inside a git folder or below a
// broken .git, is a boundary of the root's work tree, wrapping git's error.
func TestTargetRefusesAFolderGitCantPlace(t *testing.T) {
	top := tempDir(t)
	mkdirs(t, filepath.Join(top, ".git"))
	noWorkTree := errors.New("fatal: this operation must be run in a work tree")
	g := newFakeGit()
	g.err = noWorkTree

	_, err := repo.Finder{Git: g}.Target(t.Context(), repo.Repo{Root: top, GitTop: top}, repo.TargetInput{Cwd: top, Target: ".git"})

	boundary, ok := errors.AsType[*repo.BoundaryError](err)
	if !ok || !errors.Is(err, repo.ErrNoWorkTree) || !errors.Is(err, noWorkTree) {
		t.Fatalf("Target(.git) = %v, want a BoundaryError matching ErrNoWorkTree and git's error", err)
	}
	if boundary.Target != ".git" || boundary.Root != top || boundary.Other != "" {
		t.Errorf("BoundaryError = %+v, want target .git, root %s and no other", boundary, top)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
		t.Errorf("kind = %q, want %q", kind, errkind.KindConfig)
	}
}

// A run that has ended isn't a boundary: its error is returned as it is.
func TestTargetReturnsAnEndedRunsError(t *testing.T) {
	top := tempDir(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	g := newFakeGit()
	g.err = ctx.Err()

	_, err := repo.Finder{Git: g}.Target(ctx, repo.Repo{Root: top, GitTop: top}, repo.TargetInput{Cwd: top, Target: "."})

	if _, crossed := errors.AsType[*repo.BoundaryError](err); crossed || !errors.Is(err, context.Canceled) {
		t.Errorf("Target(.) with an ended run = %v, want context.Canceled, not a boundary", err)
	}
}
