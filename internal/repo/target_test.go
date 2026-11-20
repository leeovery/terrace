package repo_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/git/gittest"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/runner/runnertest"
	"github.com/leeovery/terrace/internal/unit"
)

func TestTarget(t *testing.T) {
	base := gittest.TempDir(t)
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
	lock(t, filepath.Join(root, "acme-prod", "search-only"), 0o111)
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
		{"reads a folder it may only search", root, "acme-prod/search-only", "acme-prod/search-only"},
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
	base := gittest.TempDir(t)
	root := filepath.Join(base, "infra")
	mkdirs(t, root, filepath.Join(base, "elsewhere"), filepath.Join(base, "infra-other"))
	file := filepath.Join(root, "acme-prod", "app", "terragrunt.hcl")
	touch(t, file)
	lock(t, filepath.Join(root, "locked"), 0)
	lock(t, filepath.Join(base, "locked"), 0)
	for link, dest := range map[string]string{
		"escape":   filepath.Join(base, "elsewhere"),
		"dangling": "acme-staging/app",
		"loop":     "loop",
		"a":        "b",
		"b":        "a",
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
		{"two links that loop", "a", repo.ErrNotFound},
		{"a file", "acme-prod/app/terragrunt.hcl", repo.ErrNotFolder},
		{"a path through a file", "acme-prod/app/terragrunt.hcl/inner", repo.ErrNotFolder},
		{"a .. after a file", "acme-prod/app/terragrunt.hcl/..", repo.ErrNotFolder},
		{"a .. after a link to a file", "filelink/..", repo.ErrNotFolder},
		{"a folder terrace may not read", "locked", repo.ErrUnreadable},
		{"a folder outside the root terrace may not read", "../locked", repo.ErrUnreadable},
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

// checkBoundaryError checks err is want, matching want.Err, of kind config.
func checkBoundaryError(t *testing.T, err error, want repo.BoundaryError) {
	t.Helper()
	boundary, ok := errors.AsType[*repo.BoundaryError](err)
	if !ok || !errors.Is(err, want.Err) {
		t.Fatalf("Target(%s) = %v, want a BoundaryError matching %v", want.Target, err, want.Err)
	}
	if boundary.Target != want.Target || boundary.Root != want.Root || boundary.Other != want.Other {
		t.Errorf("BoundaryError = %+v, want target %s, root %s and other %q", *boundary, want.Target, want.Root, want.Other)
	}
	if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
		t.Errorf("kind = %q, want %q", kind, errkind.KindConfig)
	}
}

func TestBoundaryErrorNamesTheOtherOnlyWhereThereIsOne(t *testing.T) {
	tests := []struct {
		name  string
		other string
		want  string
	}{
		{"with another", "/srv/infra/feature", "target feature in the repo at /srv/infra is in another git work tree: /srv/infra/feature"},
		{"with none", "", "target feature in the repo at /srv/infra is in another git work tree"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := &repo.BoundaryError{Target: "feature", Root: "/srv/infra", Other: tt.other, Err: repo.ErrOtherWorkTree}

			if got := e.Error(); got != tt.want {
				t.Errorf("BoundaryError{Other: %q}.Error() = %q, want %q", tt.other, got, tt.want)
			}
		})
	}
}

// A nested worktree, clone or submodule, targeted from the checkout around
// it, is another work tree: its own rules, never the outer config's.
func TestTargetRefusesAnotherWorkTree(t *testing.T) {
	top := gittest.TempDir(t)
	touch(t, filepath.Join(top, repo.ConfigFile))
	nested := filepath.Join(top, ".claude", "worktrees", "feature")
	app := filepath.Join(nested, "acme-prod", "app")
	loose := filepath.Join(top, "vendored")
	mkdirs(t, app, loose)
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"))
	g.workTree(nested, filepath.Join(top, ".git"), app)
	if err := os.Symlink(nested, filepath.Join(top, "into-feature")); err != nil {
		t.Fatal(err)
	}
	r := repo.Repo{Root: top, GitTop: top, Config: filepath.Join(top, repo.ConfigFile)}

	tests := []struct {
		name, target, other string
	}{
		{"the nested work tree's top", ".claude/worktrees/feature", nested},
		{"a folder in it", ".claude/worktrees/feature/acme-prod/app", nested},
		{"a link inside the root into it", "into-feature", nested},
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
		{"below the root's config, through a link inside the root into the inner one", true, "to-east"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			top := gittest.TempDir(t)
			east := filepath.Join(top, "estates", "east")
			app := filepath.Join(east, "acme-prod", "app")
			mkdirs(t, app)
			touch(t, filepath.Join(east, repo.ConfigFile))
			if err := os.Symlink(east, filepath.Join(top, "to-east")); err != nil {
				t.Fatal(err)
			}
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
	root := gittest.TempDir(t)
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

// A unit's folder is refused where it, or a folder between it and the root,
// holds a ConfigFile; the root's own, and one beside the unit's path, are
// no boundary.
func TestUnderOwnConfigRefusesAUnitUnderAnotherConfig(t *testing.T) {
	root := gittest.TempDir(t)
	touch(t, filepath.Join(root, repo.ConfigFile))
	east := filepath.Join(root, "estates", "east")
	touch(t, filepath.Join(east, repo.ConfigFile))
	touch(t, filepath.Join(root, "estates", "west", "app", "terragrunt.hcl"))
	r := repo.Repo{Root: root, Config: filepath.Join(root, repo.ConfigFile)}
	other := filepath.Join(east, repo.ConfigFile)
	tests := []struct {
		unit string
		want *repo.BoundaryError
	}{
		{".", nil},
		{"estates/west/app", nil},
		{"estates/east", &repo.BoundaryError{Target: "estates/east", Root: root, Other: other, Err: repo.ErrOtherConfig}},
		{"estates/east/app", &repo.BoundaryError{Target: "estates/east/app", Root: root, Other: other, Err: repo.ErrOtherConfig}},
	}
	for _, tt := range tests {
		t.Run(tt.unit, func(t *testing.T) {
			p, err := unit.ParsePath(tt.unit)
			if err != nil {
				t.Fatal(err)
			}

			err = r.UnderOwnConfig(p)

			if tt.want == nil {
				if err != nil {
					t.Errorf("UnderOwnConfig(%s) = %v, want nil", tt.unit, err)
				}
				return
			}
			checkBoundaryError(t, err, *tt.want)
		})
	}
}

// The root's own config, and the root's own work tree, are no boundary.
func TestTargetTakesTheRootsOwnWorkTreeAndConfig(t *testing.T) {
	top := gittest.TempDir(t)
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

// git exiting with a failure for a target, as inside a git folder or below
// a broken .git, is a boundary of the root's work tree, wrapping git's error.
func TestTargetRefusesAFolderGitCantPlace(t *testing.T) {
	top := gittest.TempDir(t)
	dotGit := filepath.Join(top, ".git")
	mkdirs(t, dotGit)
	fake := runnertest.New()
	fake.Seed(dotGit, "git rev-parse --show-toplevel", runner.Result{Stderr: []byte("fatal: this operation must be run in a work tree\n")}, runnertest.Exit(128))

	_, err := repo.Finder{Git: git.Client{Runner: fake}}.Target(t.Context(), repo.Repo{Root: top, GitTop: top}, repo.TargetInput{Cwd: top, Target: ".git"})

	checkBoundaryError(t, err, repo.BoundaryError{Target: ".git", Root: top, Err: repo.ErrNoWorkTree})
	if _, ok := errors.AsType[*git.Error](err); !ok {
		t.Errorf("Target(.git) = %v, want git's error wrapped", err)
	}
}

// git that never ran is no answer about the target: its error is returned,
// never a boundary.
func TestTargetReturnsAFailureToRunGit(t *testing.T) {
	top := gittest.TempDir(t)
	fake := runnertest.New()
	fake.Seed(top, "git rev-parse --show-toplevel", runner.Result{}, runner.ErrNotFound)

	_, err := repo.Finder{Git: git.Client{Runner: fake}}.Target(t.Context(), repo.Repo{Root: top, GitTop: top}, repo.TargetInput{Cwd: top, Target: "."})

	if _, crossed := errors.AsType[*repo.BoundaryError](err); crossed || !errors.Is(err, git.ErrNotInstalled) {
		t.Errorf("Target(.) without git = %v, want ErrNotInstalled, not a boundary", err)
	}
}

// A run that has ended isn't a boundary: its error is returned as it is.
func TestTargetReturnsAnEndedRunsError(t *testing.T) {
	top := gittest.TempDir(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	g := newFakeGit()
	g.err = ctx.Err()

	_, err := repo.Finder{Git: g}.Target(ctx, repo.Repo{Root: top, GitTop: top}, repo.TargetInput{Cwd: top, Target: "."})

	if _, crossed := errors.AsType[*repo.BoundaryError](err); crossed || !errors.Is(err, context.Canceled) {
		t.Errorf("Target(.) with an ended run = %v, want context.Canceled, not a boundary", err)
	}
}

// git's answer, given though the run has since ended, still holds.
func TestTargetHoldsGitsAnswerWhenTheRunEnds(t *testing.T) {
	top := gittest.TempDir(t)
	nested := filepath.Join(top, "feature")
	mkdirs(t, nested)
	g := newFakeGit()
	g.workTree(top, filepath.Join(top, ".git"))
	g.workTree(nested, filepath.Join(top, ".git"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := repo.Finder{Git: g}.Target(ctx, repo.Repo{Root: top, GitTop: top}, repo.TargetInput{Cwd: top, Target: "feature"})

	checkBoundaryError(t, err, repo.BoundaryError{Target: "feature", Root: top, Other: nested, Err: repo.ErrOtherWorkTree})
}
