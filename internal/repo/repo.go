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
	// isn't in one, and Main the root of its repo's main worktree, which
	// every linked worktree shares.
	GitTop, Main string
	// Config is the path of Root's ConfigFile, empty where Root has none and
	// the repo takes the zero config.
	Config string
}

// Git is what finding a repo asks of git.
type Git interface {
	TopLevel(ctx context.Context, dir string) (string, error)
	Tops(ctx context.Context, dir string) (top, common string, err error)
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
	return fmt.Sprintf("no %s or git repository at or above %s", ConfigFile, e.Dir)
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
	return fmt.Sprintf("%s sits below %s in one git repository", e.Inner, e.Outer)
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
var ErrOutsideGitTop = errors.New("not inside the top of its own git repository")

// Find finds the repo holding dir. Its root is the nearest folder at or above
// dir that holds ConfigFile, looking no higher than the top of dir's git work
// tree, else that top. Outside git, the search goes up to the Finder's Stop.
// dir is absolute: a relative one is ErrRelative.
func (f Finder) Find(ctx context.Context, dir string) (Repo, error) {
	dir, err := realpath(dir)
	if err != nil {
		return Repo{}, fmt.Errorf("couldn't find the repo: %w", err)
	}
	top, main, err := f.gitTop(ctx, dir)
	if err != nil {
		return Repo{}, err
	}
	if top == "" {
		return f.findOutsideGit(dir)
	}
	r, err := findInGit(dir, top)
	r.Main = main
	return r, err
}

// findInGit finds the repo holding dir, in the work tree whose top is top.
func findInGit(dir, top string) (Repo, error) {
	stop, err := os.Lstat(top)
	if err != nil {
		return Repo{}, fmt.Errorf("couldn't find the repo: %w", err)
	}
	reached := above(dir, stop)
	if reached == "" {
		return Repo{}, fmt.Errorf("couldn't find the repo: %s below %s: %w", dir, top, ErrOutsideGitTop)
	}
	configs, err := configsIn(span{From: dir, To: reached, WithTo: true, Limit: 2})
	switch {
	case err != nil:
		return Repo{}, err
	case len(configs) == 2:
		return Repo{}, &NestedConfigError{
			Inner: filepath.Join(configs[0], ConfigFile),
			Outer: filepath.Join(configs[1], ConfigFile),
		}
	case len(configs) == 1:
		return Repo{Root: configs[0], GitTop: reached, Config: filepath.Join(configs[0], ConfigFile)}, nil
	}
	return Repo{Root: reached, GitTop: reached}, nil
}

func (f Finder) findOutsideGit(dir string) (Repo, error) {
	to := filepath.VolumeName(dir) + string(filepath.Separator)
	if f.Stop != "" {
		stop, err := os.Stat(f.Stop)
		if err != nil {
			return Repo{}, fmt.Errorf("couldn't find the repo: %w", err)
		}
		if reached := above(dir, stop); reached != "" {
			to = reached
		}
	}
	configs, err := configsIn(span{From: dir, To: to, WithTo: true, Limit: 1})
	if err != nil {
		return Repo{}, err
	}
	if len(configs) == 0 {
		return Repo{}, &NoRepoError{Dir: dir}
	}
	return Repo{Root: configs[0], Config: filepath.Join(configs[0], ConfigFile)}, nil
}

// gitTop is the physical top of the git work tree holding dir, and the
// root of its repo's main worktree, empty where git says there's none.
func (f Finder) gitTop(ctx context.Context, dir string) (top, main string, err error) {
	top, common, err := f.Git.Tops(ctx, dir)
	if errors.Is(err, git.ErrNotRepository) {
		return "", "", nil
	}
	if err != nil {
		return "", "", fmt.Errorf("couldn't find the repo: %w", err)
	}
	if top, err = realpath(top); err != nil {
		return "", "", fmt.Errorf("couldn't find the repo: %w", err)
	}
	if main, err = mainOf(common); err != nil {
		return "", "", fmt.Errorf("couldn't find the repo: %w", err)
	}
	return top, main, nil
}

// above is the folder at or above from that is stop, matched by identity
// and spelled as from spells it, or "" where none is. It reads no file.
func above(from string, stop os.FileInfo) string {
	for d := from; ; d = filepath.Dir(d) {
		if info, err := os.Lstat(d); err == nil && os.SameFile(info, stop) {
			return d
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
}

// span is the folders from From up to To, a folder above From as From
// spells it.
type span struct {
	From string
	To   string
	// WithTo takes To itself in the span.
	WithTo bool
	// Limit is how many ConfigFiles to find before stopping; 0 has none.
	Limit int
}

// configsIn are the folders of s holding ConfigFile, nearest first.
func configsIn(s span) ([]string, error) {
	var found []string
	for d := s.From; d != s.To || s.WithTo; d = filepath.Dir(d) {
		path := filepath.Join(d, ConfigFile)
		ok, err := regularfile.Exists(regularfile.OS{}, path)
		if err != nil {
			return nil, &ConfigFileError{Path: path, Err: err}
		}
		if ok {
			found = append(found, d)
		}
		if d == s.To || s.Limit > 0 && len(found) == s.Limit || filepath.Dir(d) == d {
			break
		}
	}
	return found, nil
}
