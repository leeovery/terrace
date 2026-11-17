// Package repo finds the repo terrace works in: its root, the targets inside
// it, and the identity its clones and worktrees share.
package repo

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/regularfile"
	"github.com/leeovery/terrace/internal/unit"
)

// ConfigFile is the file whose folder is a repo's root.
const ConfigFile = "terrace.hcl"

// Repo is a repo terrace works in. Its paths are physical: every symlink
// resolved, and each name spelled as the disk lists it.
type Repo struct {
	// Root is the folder units are named from.
	Root string
	// GitTop is the top of the git work tree holding Root, empty where Root
	// isn't in one.
	GitTop string
}

// Git is what finding a repo asks of git.
type Git interface {
	TopLevel(ctx context.Context, dir string) (string, error)
	CommonDir(ctx context.Context, dir string) (string, error)
	Remotes(ctx context.Context, dir string) ([]git.Remote, error)
}

// Finder finds the repo a folder is in.
type Finder struct {
	Git Git
	// Stop is the highest folder the search for ConfigFile reads outside a
	// git work tree; "" reads up to the filesystem's root. Inside one, the
	// search stops at its top.
	Stop string
}

// NoRepoError is the error of a folder with neither ConfigFile nor a git
// work tree at or above it.
type NoRepoError struct {
	Dir string
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *NoRepoError) Error() string {
	return fmt.Sprintf("no %s or git work tree at or above %s", ConfigFile, e.Dir)
}

// Kind is errkind.KindNoRepo.
func (e *NoRepoError) Kind() errkind.Kind { return errkind.KindNoRepo }

// NestedConfigError is a ConfigFile with another above it in the same git
// work tree, which terrace refuses rather than pick one.
type NestedConfigError struct {
	Inner string
	Outer string
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *NestedConfigError) Error() string {
	return fmt.Sprintf("%s sits below %s in one git work tree", e.Inner, e.Outer)
}

// Kind is errkind.KindConfig.
func (e *NestedConfigError) Kind() errkind.Kind { return errkind.KindConfig }

// ConfigFileError is a ConfigFile that's there but can't be read: a link
// leading nowhere, a folder, or one terrace may not look at.
type ConfigFileError struct {
	Path string
	Err  error
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *ConfigFileError) Error() string {
	return fmt.Sprintf("read %s: %v", e.Path, e.Err)
}

// Unwrap gives why the file can't be read.
func (e *ConfigFileError) Unwrap() error { return e.Err }

// Kind is errkind.KindConfig.
func (e *ConfigFileError) Kind() errkind.Kind { return errkind.KindConfig }

// Find finds the repo holding dir. Its root is the nearest folder at or above
// dir that holds ConfigFile, looking no higher than the top of dir's git work
// tree, else that top. Outside git, the search goes up to the Finder's Stop.
// dir is absolute: a relative one is ErrRelative.
func (f Finder) Find(ctx context.Context, dir string) (Repo, error) {
	dir, err := physical(dir)
	if err != nil {
		return Repo{}, fmt.Errorf("find the repo: %w", err)
	}
	top, err := f.gitTop(ctx, dir)
	if err != nil {
		return Repo{}, err
	}
	if top == "" {
		return f.findOutsideGit(dir)
	}
	configs, err := configsAbove(dir, top, 2)
	if err != nil {
		return Repo{}, err
	}
	switch len(configs) {
	case 0:
		return Repo{Root: top, GitTop: top}, nil
	case 1:
		return Repo{Root: configs[0], GitTop: top}, nil
	}
	return Repo{}, &NestedConfigError{
		Inner: filepath.Join(configs[0], ConfigFile),
		Outer: filepath.Join(configs[1], ConfigFile),
	}
}

func (f Finder) findOutsideGit(dir string) (Repo, error) {
	stop := f.Stop
	if stop != "" {
		var err error
		if stop, err = physical(stop); err != nil {
			return Repo{}, fmt.Errorf("find the repo: %w", err)
		}
	}
	configs, err := configsAbove(dir, stop, 1)
	if err != nil {
		return Repo{}, err
	}
	if len(configs) == 0 {
		return Repo{}, &NoRepoError{Dir: dir}
	}
	return Repo{Root: configs[0]}, nil
}

// gitTop is the physical top of the git work tree holding dir, empty where
// git says there's none.
func (f Finder) gitTop(ctx context.Context, dir string) (string, error) {
	top, err := f.Git.TopLevel(ctx, dir)
	if errors.Is(err, git.ErrNotRepository) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("find the repo: %w", err)
	}
	top, err = physical(top)
	if err != nil {
		return "", fmt.Errorf("find the repo: %w", err)
	}
	return top, nil
}

// configsAbove are the folders holding ConfigFile at or above dir, nearest
// first, up to stop or the filesystem's root, and at most limit of them.
func configsAbove(dir, stop string, limit int) ([]string, error) {
	var found []string
	for d := dir; len(found) < limit; d = filepath.Dir(d) {
		path := filepath.Join(d, ConfigFile)
		ok, err := regularfile.Exists(regularfile.OS{}, path)
		if err != nil {
			return nil, &ConfigFileError{Path: path, Err: err}
		}
		if ok {
			found = append(found, d)
		}
		if d == stop || filepath.Dir(d) == d {
			break
		}
	}
	return found, nil
}

// ConfigPath is the path of the repo's ConfigFile, which may not exist.
func (r Repo) ConfigPath() string {
	return filepath.Join(r.Root, ConfigFile)
}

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

// TargetInput is a target as given: a path, read from Cwd, an absolute path,
// as any path is.
type TargetInput struct {
	Cwd    string
	Target string
}

// Target is the path from the root of in's target, which must be inside it:
// unit.Root() for the root itself.
func (r Repo) Target(in TargetInput) (unit.Path, error) {
	p := in.Target
	if !filepath.IsAbs(p) {
		// Joined without cleaning, so a ".." after a symlink leaves the
		// folder the link leads to, as the OS reads it.
		p = in.Cwd + string(filepath.Separator) + p
	}
	p, err := physical(p)
	if errors.Is(err, ErrClimbsFromMissing) {
		return unit.Path{}, &TargetError{Target: in.Target, Root: r.Root, Err: err}
	}
	if err != nil {
		return unit.Path{}, fmt.Errorf("target %s: %w", in.Target, err)
	}
	rel, err := filepath.Rel(r.Root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return unit.Path{}, &TargetError{Target: in.Target, Root: r.Root, Err: ErrOutsideRoot}
	}
	return unit.ParsePath(filepath.ToSlash(rel))
}
