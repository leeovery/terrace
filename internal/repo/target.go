package repo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/unit"
)

// ErrOutsideRoot is returned, wrapped, for a target outside the repo's root.
var ErrOutsideRoot = errors.New("outside the repo")

// TargetError is a target terrace can't take: outside the root, or a path
// the OS can't read.
type TargetError struct {
	Target string
	Root   string
	Err    error
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *TargetError) Error() string {
	return fmt.Sprintf("target %s in the repo at %s: %v", e.Target, e.Root, e.Err)
}

// Unwrap gives why the target is refused: ErrOutsideRoot or ErrClimbsFromMissing.
func (e *TargetError) Unwrap() error { return e.Err }

// Kind is errkind.KindUsage.
func (e *TargetError) Kind() errkind.Kind { return errkind.KindUsage }

var (
	// ErrOtherConfig is returned, wrapped, for a target under a ConfigFile
	// other than its root's, which sets another estate's rules.
	ErrOtherConfig = errors.New("under another " + ConfigFile)
	// ErrOtherWorkTree is returned, wrapped, for a target in a git work tree
	// other than its root's: a nested worktree, clone or submodule.
	ErrOtherWorkTree = errors.New("in another git work tree")
)

// BoundaryError is a target inside the root's folder that another estate
// holds: under another ConfigFile, or in another git work tree.
type BoundaryError struct {
	Target string
	Root   string
	// Other is the other ConfigFile, or the other work tree's top, empty for
	// a folder git places in no work tree.
	Other string
	Err   error
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *BoundaryError) Error() string {
	return fmt.Sprintf("target %s in the repo at %s is %v: %s", e.Target, e.Root, e.Err, e.Other)
}

// Unwrap gives why the target is refused: ErrOtherConfig or ErrOtherWorkTree.
func (e *BoundaryError) Unwrap() error { return e.Err }

// Kind is errkind.KindConfig.
func (e *BoundaryError) Kind() errkind.Kind { return errkind.KindConfig }

// TargetInput is a target as given: a path, read from Cwd, an absolute path,
// as any path is.
type TargetInput struct {
	Cwd    string
	Target string
}

// Target is the path from r's root of in's target: unit.Root() for the root
// itself. The target must be at or below the root, by file identity, with
// no ConfigFile but the root's own between them, and, where the root is in
// git, in the root's own work tree.
func (f Finder) Target(ctx context.Context, r Repo, in TargetInput) (unit.Path, error) {
	p, err := targetPath(in)
	if errors.Is(err, ErrClimbsFromMissing) {
		return unit.Path{}, &TargetError{Target: in.Target, Root: r.Root, Err: err}
	}
	if err != nil {
		return unit.Path{}, fmt.Errorf("target %s: %w", in.Target, err)
	}
	root, err := os.Lstat(r.Root)
	if err != nil {
		return unit.Path{}, fmt.Errorf("target %s: %w", in.Target, err)
	}
	w, err := configsAbove(walk{From: p, Stop: root})
	if err != nil {
		return unit.Path{}, err
	}
	if w.Reached == "" {
		return unit.Path{}, &TargetError{Target: in.Target, Root: r.Root, Err: ErrOutsideRoot}
	}
	if len(w.Configs) > 0 && w.Configs[0] != w.Reached {
		return unit.Path{}, &BoundaryError{Target: in.Target, Root: r.Root, Other: filepath.Join(w.Configs[0], ConfigFile), Err: ErrOtherConfig}
	}
	top, other, err := f.otherWorkTree(ctx, r, p)
	if err != nil {
		return unit.Path{}, fmt.Errorf("target %s: %w", in.Target, err)
	}
	if other {
		return unit.Path{}, &BoundaryError{Target: in.Target, Root: r.Root, Other: top, Err: ErrOtherWorkTree}
	}
	rel, err := filepath.Rel(w.Reached, p)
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

// otherWorkTree is the top of the work tree git places p's deepest folder
// that exists in, and whether that's a work tree other than r's: other,
// with an empty top, where git places it in none. Outside git there's
// nothing to compare.
func (f Finder) otherWorkTree(ctx context.Context, r Repo, p string) (top string, other bool, err error) {
	if r.GitTop == "" {
		return "", false, nil
	}
	top, err = f.Git.TopLevel(ctx, deepestFolder(p))
	if errors.Is(err, git.ErrNotRepository) {
		return "", true, nil
	}
	if err != nil {
		return "", false, err
	}
	return top, !sameFolder(top, r.GitTop), nil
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
