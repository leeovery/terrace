package repo

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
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
	// ErrNotFound is returned, wrapped, for a target that isn't there, or
	// that runs through a symlink leading nowhere or round in a loop.
	ErrNotFound = errors.New("not there")
	// ErrUnreadable is returned, wrapped with the OS's error, for a target
	// terrace can't open, as one it has no permission to read.
	ErrUnreadable = errors.New("can't be read")
)

// TargetError is a target terrace can't take: outside the root, not a
// folder, not there, or one it can't read.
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
// ErrNotFound or ErrUnreadable.
func (e *TargetError) Unwrap() error { return e.Err }

// Kind is errkind.KindUsage.
func (e *TargetError) Kind() errkind.Kind { return errkind.KindUsage }

var (
	// ErrOtherConfig is returned, wrapped, for a target under a ConfigFile
	// other than its root's, which sets another estate's rules.
	ErrOtherConfig = errors.New("under another " + ConfigFile)
	// ErrOtherWorkTree is returned, wrapped, for a target git places in a
	// work tree other than its root's, as a nested worktree, clone or
	// submodule is, or in none.
	ErrOtherWorkTree = errors.New("in another git work tree")
	// ErrNoWorkTree is returned, wrapped with git's error, for a target git
	// places in no work tree it can read: inside a git folder or a bare
	// repo, or below a broken .git.
	ErrNoWorkTree = errors.New("in no git work tree git can read")
)

// BoundaryError is a target inside the root's folder that the root's rules
// don't hold: under another ConfigFile, or in another git work tree, or in
// none git can read.
type BoundaryError struct {
	Target string
	Root   string
	// Other is the other ConfigFile, or the other work tree's top. It's
	// empty for a folder git places in no work tree.
	Other string
	Err   error
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *BoundaryError) Error() string {
	msg := fmt.Sprintf("target %s in the repo at %s is %v", e.Target, e.Root, e.Err)
	if e.Other == "" {
		return msg
	}
	return msg + ": " + e.Other
}

// Unwrap gives why the target is refused: ErrOtherConfig, ErrOtherWorkTree
// or ErrNoWorkTree.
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
// itself. The target must be a folder that's there, at or below the root
// by file identity, with no ConfigFile but the root's own between them,
// and, where the root is in git, in the root's own work tree.
func (f Finder) Target(ctx context.Context, r Repo, in TargetInput) (unit.Path, error) {
	refuse := func(err error) (unit.Path, error) {
		return unit.Path{}, &TargetError{Target: in.Target, Root: r.Root, Err: err}
	}
	cross := func(c crossing) (unit.Path, error) {
		return unit.Path{}, &BoundaryError{Target: in.Target, Root: r.Root, Other: c.Other, Err: c.Err}
	}
	p, err := targetPath(in)
	if err != nil {
		return refuse(unopened(err))
	}
	root, err := os.Lstat(r.Root)
	if err != nil {
		return unit.Path{}, fmt.Errorf("target %s: %w", in.Target, err)
	}
	reached := above(p, root)
	if reached == "" {
		return refuse(ErrOutsideRoot)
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

// targetPath is in's target as realpath spells it.
func targetPath(in TargetInput) (string, error) {
	p := in.Target
	if !filepath.IsAbs(p) {
		// Joined without cleaning, so a ".." after a symlink leaves the
		// folder the link leads to, as the OS reads it.
		p = in.Cwd + string(filepath.Separator) + p
	}
	return realpath(p)
}

// unopened is why targetPath's err refuses the target.
func unopened(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ELOOP):
		return ErrNotFound
	case errors.Is(err, syscall.ENOTDIR):
		return ErrNotFolder
	}
	return fmt.Errorf("%w: %w", ErrUnreadable, err)
}

// crossing is a boundary a target crosses: why, and what's across it. The
// zero crossing is none.
type crossing struct {
	Other string
	Err   error
}

// workTreeCrossing is the boundary between r's work tree and the one git
// places p in. Outside git there's nothing to compare. git exiting with a
// failure is a boundary too; git never running, or the run ending, isn't.
func (f Finder) workTreeCrossing(ctx context.Context, r Repo, p string) (crossing, error) {
	if r.GitTop == "" {
		return crossing{}, nil
	}
	top, err := f.Git.TopLevel(ctx, p)
	switch {
	case err != nil && ctx.Err() != nil:
		return crossing{}, err
	case errors.Is(err, git.ErrNotRepository):
		return crossing{Err: ErrOtherWorkTree}, nil
	case exited(err):
		return crossing{Err: fmt.Errorf("%w: %w", ErrNoWorkTree, err)}, nil
	case err != nil:
		return crossing{}, err
	case !sameFolder(top, r.GitTop):
		return crossing{Other: top, Err: ErrOtherWorkTree}, nil
	}
	return crossing{}, nil
}

// exited reports whether err is git's own failure, from a run that exited.
func exited(err error) bool {
	gitErr, ok := errors.AsType[*git.Error](err)
	return ok && gitErr.Exited()
}

// sameFolder reports whether a and b name one folder.
func sameFolder(a, b string) bool {
	ai, errA := os.Stat(a)
	bi, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(ai, bi)
}
