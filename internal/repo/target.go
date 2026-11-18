package repo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/unit"
)

var (
	// ErrOutsideRoot is returned, wrapped, for a target outside the repo's
	// root.
	ErrOutsideRoot = errors.New("outside the repo")
	// ErrNotFolder is returned, wrapped, for a target that's there but isn't
	// a folder, or that runs through a file.
	ErrNotFolder = errors.New("not a folder")
)

// TargetError is a target terrace can't take: outside the root, not a
// folder, or a path that can't be read for certain.
type TargetError struct {
	Target string
	Root   string
	Err    error
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *TargetError) Error() string {
	return fmt.Sprintf("target %s in the repo at %s: %v", e.Target, e.Root, e.Err)
}

// Unwrap gives why the target is refused: ErrOutsideRoot, ErrNotFolder,
// ErrClimbsFromMissing, or a *DanglingLinkError.
func (e *TargetError) Unwrap() error { return e.Err }

// Kind is errkind.KindUsage.
func (e *TargetError) Kind() errkind.Kind { return errkind.KindUsage }

var (
	// ErrOtherConfig is returned, wrapped, for a target under a ConfigFile
	// other than its root's, which sets another estate's rules.
	ErrOtherConfig = errors.New("under another " + ConfigFile)
	// ErrOtherWorkTree is returned, wrapped, for a target in a git work tree
	// other than its root's: a nested worktree, clone or submodule, or a
	// clone whose work tree is set to the root's.
	ErrOtherWorkTree = errors.New("in another git work tree")
	// ErrGitFolder is returned, wrapped, for a target git places in a repo
	// but no work tree: a nested bare repo, or a git folder.
	ErrGitFolder = errors.New("in a git folder, not a work tree")
	// ErrBrokenWorkTree is returned, wrapped, for a target below a .git file
	// that points at no repo.
	ErrBrokenWorkTree = errors.New("below a .git that points at no repo")
)

// BoundaryError is a target inside the root's folder that the root's rules
// don't hold: under another ConfigFile, in another git work tree, or in
// none git can name.
type BoundaryError struct {
	Target string
	Root   string
	// Other is the other ConfigFile; the other work tree's top, or its git
	// folder where only that differs; or the folder git can't place. It's
	// empty for a folder git places in no repo.
	Other string
	Err   error
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *BoundaryError) Error() string {
	return fmt.Sprintf("target %s in the repo at %s is %v: %s", e.Target, e.Root, e.Err, e.Other)
}

// Unwrap gives why the target is refused: ErrOtherConfig, ErrOtherWorkTree,
// ErrGitFolder or ErrBrokenWorkTree.
func (e *BoundaryError) Unwrap() error { return e.Err }

// Kind is errkind.KindConfig.
func (e *BoundaryError) Kind() errkind.Kind { return errkind.KindConfig }

// UnderOwnConfig refuses a folder below r's root, by its path from the root,
// that's under a ConfigFile other than the root's: in the folder itself, or
// in one between it and the root. It asks git nothing, and reads nothing
// above the root.
func (r Repo) UnderOwnConfig(p unit.Path) error {
	if p.IsRoot() {
		return nil
	}
	dir := filepath.Join(r.Root, filepath.FromSlash(p.String()))
	configs, err := configsIn(span{From: dir, To: r.Root, Limit: 1})
	if err != nil {
		return err
	}
	if len(configs) > 0 {
		return &BoundaryError{Target: p.String(), Root: r.Root, Other: filepath.Join(configs[0], ConfigFile), Err: ErrOtherConfig}
	}
	return nil
}

// TargetInput is a target as given: a path, read from Cwd, an absolute path,
// as any path is.
type TargetInput struct {
	Cwd    string
	Target string
}

// Target is the path from r's root of in's target: unit.Root() for the root
// itself. The target must be a folder, or not there yet, at or below the
// root by file identity, with no ConfigFile but the root's own between
// them, and, where the root is in git, in the root's own work tree.
func (f Finder) Target(ctx context.Context, r Repo, in TargetInput) (unit.Path, error) {
	refuse := func(err error) (unit.Path, error) {
		return unit.Path{}, &TargetError{Target: in.Target, Root: r.Root, Err: err}
	}
	cross := func(c crossing) (unit.Path, error) {
		return unit.Path{}, &BoundaryError{Target: in.Target, Root: r.Root, Other: c.Other, Err: c.Err}
	}
	p, err := targetPath(in)
	if cause := unreadable(err); cause != nil {
		return refuse(cause)
	}
	if err != nil {
		return unit.Path{}, fmt.Errorf("target %s: %w", in.Target, err)
	}
	root, err := os.Lstat(r.Root)
	if err != nil {
		return unit.Path{}, fmt.Errorf("target %s: %w", in.Target, err)
	}
	reached := above(p, root)
	if reached == "" {
		return refuse(ErrOutsideRoot)
	}
	if info, err := os.Lstat(p); err == nil && !info.IsDir() {
		return refuse(ErrNotFolder)
	}
	configs, err := configsIn(span{From: p, To: reached, Limit: 1})
	if err != nil {
		return unit.Path{}, err
	}
	if len(configs) > 0 {
		return cross(crossing{Other: filepath.Join(configs[0], ConfigFile), Err: ErrOtherConfig})
	}
	c, err := f.workTreeCrossing(ctx, r, p)
	if err != nil {
		return unit.Path{}, fmt.Errorf("target %s: %w", in.Target, err)
	}
	if c.Err != nil {
		return cross(c)
	}
	rel, err := filepath.Rel(reached, p)
	if err != nil {
		return unit.Path{}, fmt.Errorf("target %s: %w", in.Target, err)
	}
	return unit.ParsePath(filepath.ToSlash(rel))
}

// targetPath is in's target as a physical path.
func targetPath(in TargetInput) (string, error) {
	p := in.Target
	if !filepath.IsAbs(p) {
		// Joined without cleaning, so a ".." after a symlink leaves the
		// folder the link leads to, as the OS reads it.
		p = in.Cwd + string(filepath.Separator) + p
	}
	return physical(p)
}

// unreadable is why targetPath's err refuses the target, where the target
// is a path terrace can't read for certain: nil for any other error.
func unreadable(err error) error {
	switch {
	case errors.Is(err, ErrClimbsFromMissing), errors.Is(err, ErrDanglingLink):
		return err
	case errors.Is(err, syscall.ENOTDIR):
		return ErrNotFolder
	}
	return nil
}

// crossing is a boundary a target crosses: why, and what's across it. The
// zero crossing is none.
type crossing struct {
	Other string
	Err   error
}

// workTreeCrossing is the boundary between r's work tree and the one git
// places p's deepest folder that exists in. Where the tops are one folder,
// the git folders must be too, or a clone whose work tree is set to the
// root's would pass. Outside git there's nothing to compare.
func (f Finder) workTreeCrossing(ctx context.Context, r Repo, p string) (crossing, error) {
	if r.GitTop == "" {
		return crossing{}, nil
	}
	deepest := deepestFolder(p)
	top, err := f.Git.TopLevel(ctx, deepest)
	switch {
	case errors.Is(err, git.ErrNotRepository):
		return crossing{Err: ErrOtherWorkTree}, nil
	case errors.Is(err, git.ErrNoWorkTree):
		return crossing{Other: deepest, Err: ErrGitFolder}, nil
	case errors.Is(err, git.ErrBrokenRepository):
		return crossing{Other: deepest, Err: ErrBrokenWorkTree}, nil
	case err != nil:
		return crossing{}, err
	case !sameFolder(top, r.GitTop):
		return crossing{Other: top, Err: ErrOtherWorkTree}, nil
	}
	gitDir, err := f.Git.GitDir(ctx, deepest)
	if err != nil {
		return crossing{}, err
	}
	rootGitDir, err := f.Git.GitDir(ctx, r.GitTop)
	if err != nil {
		return crossing{}, err
	}
	if !sameFolder(gitDir, rootGitDir) {
		return crossing{Other: gitDir, Err: ErrOtherWorkTree}, nil
	}
	return f.gitFolderCrossing(ctx, r, crossingInput{Deepest: deepest, GitDir: rootGitDir})
}

// crossingInput is a folder to place against r's git folders.
type crossingInput struct {
	// Deepest is the target's deepest folder that exists.
	Deepest string
	// GitDir is r's own git folder.
	GitDir string
}

// gitFolderCrossing refuses a folder at or below r's git folder or common
// git folder, by identity. git places one there in no work tree, but for a
// repo whose core.worktree is set, where it gives the top.
func (f Finder) gitFolderCrossing(ctx context.Context, r Repo, in crossingInput) (crossing, error) {
	common, err := f.Git.CommonDir(ctx, r.GitTop)
	if err != nil {
		return crossing{}, err
	}
	for _, dir := range []string{in.GitDir, common} {
		info, err := os.Stat(dir)
		if err != nil {
			return crossing{}, err
		}
		if above(in.Deepest, info) != "" {
			return crossing{Other: in.Deepest, Err: ErrGitFolder}, nil
		}
	}
	return crossing{}, nil
}

// deepestFolder is the deepest folder at or above p that exists.
func deepestFolder(p string) string {
	for d := p; ; d = filepath.Dir(d) {
		info, err := os.Stat(d)
		if err == nil && info.IsDir() || filepath.Dir(d) == d {
			return d
		}
	}
}

// sameFolder reports whether a and b name one folder.
func sameFolder(a, b string) bool {
	ai, errA := os.Stat(a)
	bi, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ai, bi)
}
