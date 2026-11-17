// Package repo finds the repo terrace works in: its root, the targets inside
// it, and the identity its clones and worktrees share. A run's root and every
// target sit in one git work tree and under one ConfigFile; anything else is
// refused. Folders are compared by file identity, never by spelling.
package repo

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/regularfile"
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
	// Config is the path of Root's ConfigFile, empty where Root has none and
	// the repo takes the zero config.
	Config string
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

// ErrOutsideGitTop is returned, wrapped, for a folder git places in a work
// tree whose top isn't one of the folders above it.
var ErrOutsideGitTop = errors.New("not inside the top of its own git work tree")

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
	return findInGit(dir, top)
}

// findInGit finds the repo holding dir, in the work tree whose top is top.
func findInGit(dir, top string) (Repo, error) {
	if climbs(top, dir) {
		return Repo{}, fmt.Errorf("find the repo: %s below %s: %w", dir, top, ErrOutsideGitTop)
	}
	stop, err := os.Lstat(top)
	if err != nil {
		return Repo{}, fmt.Errorf("find the repo: %w", err)
	}
	w, err := configsAbove(walk{From: dir, Stop: stop, Limit: 2})
	switch {
	case err != nil:
		return Repo{}, err
	case len(w.Configs) == 2:
		return Repo{}, &NestedConfigError{
			Inner: filepath.Join(w.Configs[0], ConfigFile),
			Outer: filepath.Join(w.Configs[1], ConfigFile),
		}
	case w.Reached == "":
		return Repo{}, fmt.Errorf("find the repo: %s below %s: %w", dir, top, ErrOutsideGitTop)
	case len(w.Configs) == 1:
		return Repo{Root: w.Configs[0], GitTop: w.Reached, Config: filepath.Join(w.Configs[0], ConfigFile)}, nil
	}
	return Repo{Root: w.Reached, GitTop: w.Reached}, nil
}

func (f Finder) findOutsideGit(dir string) (Repo, error) {
	var stop os.FileInfo
	if f.Stop != "" {
		var err error
		if stop, err = os.Stat(f.Stop); err != nil {
			return Repo{}, fmt.Errorf("find the repo: %w", err)
		}
	}
	w, err := configsAbove(walk{From: dir, Stop: stop, Limit: 1})
	if err != nil {
		return Repo{}, err
	}
	if len(w.Configs) == 0 {
		return Repo{}, &NoRepoError{Dir: dir}
	}
	return Repo{Root: w.Configs[0], Config: filepath.Join(w.Configs[0], ConfigFile)}, nil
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

// walk is a search up the folders for ConfigFile.
type walk struct {
	// From is the physical folder it starts at.
	From string
	// Stop is the folder it ends at, matched by identity; nil goes on to
	// the filesystem's root.
	Stop os.FileInfo
	// Limit is how many ConfigFiles it finds before it ends; 0 has none.
	Limit int
}

// walked is what a walk found.
type walked struct {
	// Configs are the folders holding ConfigFile, nearest first.
	Configs []string
	// Reached is the folder the walk found to be Stop, as From spells it,
	// empty where it ended before Stop, or never met it.
	Reached string
}

// configsAbove walks up from w.From, a folder at a time, reading each for
// ConfigFile.
func configsAbove(w walk) (walked, error) {
	var found walked
	for d := w.From; ; d = filepath.Dir(d) {
		path := filepath.Join(d, ConfigFile)
		ok, err := regularfile.Exists(regularfile.OS{}, path)
		if err != nil {
			return walked{}, &ConfigFileError{Path: path, Err: err}
		}
		if ok {
			found.Configs = append(found.Configs, d)
		}
		if isFolder(d, w.Stop) {
			found.Reached = d
			return found, nil
		}
		if w.Limit > 0 && len(found.Configs) == w.Limit || filepath.Dir(d) == d {
			return found, nil
		}
	}
}

// isFolder reports whether d is the folder stop describes.
func isFolder(d string, stop os.FileInfo) bool {
	if stop == nil {
		return false
	}
	info, err := os.Lstat(d)
	return err == nil && os.SameFile(info, stop)
}

// climbs reports whether dir, read from base, climbs out of it.
func climbs(base, dir string) bool {
	rel, err := filepath.Rel(base, dir)
	return err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
