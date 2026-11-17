// Package repo finds the repo terrace works in: its root, the targets inside
// it, and the identity its clones and worktrees share.
package repo

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/leeovery/terrace/internal/errkind"
)

// ConfigFile is the file whose folder is a repo's root.
const ConfigFile = "terrace.hcl"

// Repo is a repo terrace works in. Its paths are physical, every symlink
// resolved.
type Repo struct {
	// Root is the folder units are named from.
	Root string
	// GitTop is the top of the git work tree holding Root, empty where Root
	// isn't in one.
	GitTop string
}

// NoRepoError is the error of a folder with neither ConfigFile nor a git
// work tree at or above it.
type NoRepoError struct {
	Dir string
}

func (e *NoRepoError) Error() string {
	return fmt.Sprintf("no %s or git work tree at or above %s", ConfigFile, e.Dir)
}

// Kind is errkind.KindNoRepo.
func (e *NoRepoError) Kind() errkind.Kind { return errkind.KindNoRepo }

// OutsideRootError is the error of a target outside the repo's root.
type OutsideRootError struct {
	Target string
	Root   string
}

func (e *OutsideRootError) Error() string {
	return fmt.Sprintf("%s is outside the repo at %s", e.Target, e.Root)
}

// Kind is errkind.KindUsage.
func (e *OutsideRootError) Kind() errkind.Kind { return errkind.KindUsage }

// Find finds the repo holding dir: the nearest folder at or above it that
// holds ConfigFile, else the top of its git work tree.
func Find(dir string) (Repo, error) {
	dir, err := physical(dir)
	if err != nil {
		return Repo{}, fmt.Errorf("finding the repo: %w", err)
	}
	if root := configRoot(dir); root != "" {
		top, err := gitTop(root)
		if err != nil {
			return Repo{}, err
		}
		return Repo{Root: root, GitTop: top}, nil
	}
	top, err := gitTop(dir)
	if err != nil {
		return Repo{}, err
	}
	if top == "" {
		return Repo{}, &NoRepoError{Dir: dir}
	}
	return Repo{Root: top, GitTop: top}, nil
}

// ConfigPath is the path of the repo's ConfigFile, which may not exist.
func (r Repo) ConfigPath() string {
	return filepath.Join(r.Root, ConfigFile)
}

// Target is the slash path from the root of target, a path read from cwd as
// any path is: "." for the root itself.
func (r Repo) Target(cwd, target string) (string, error) {
	p := target
	if !filepath.IsAbs(p) {
		// Joined without cleaning, so a ".." after a symlink leaves the
		// folder the link leads to, as the OS reads it.
		p = cwd + string(filepath.Separator) + p
	}
	p, err := physical(p)
	if err != nil {
		return "", fmt.Errorf("resolving %s: %w", target, err)
	}
	rel, err := filepath.Rel(r.Root, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", &OutsideRootError{Target: target, Root: r.Root}
	}
	return filepath.ToSlash(rel), nil
}

// configRoot is the nearest folder at or above dir that holds ConfigFile,
// empty where none does.
func configRoot(dir string) string {
	for d := dir; ; d = filepath.Dir(d) {
		if holdsConfig(d) {
			return d
		}
		if filepath.Dir(d) == d {
			return ""
		}
	}
}

func holdsConfig(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ConfigFile))
	return err == nil && !info.IsDir()
}

// physical is p, made absolute, with every symlink in it resolved. Where p
// doesn't exist, its deepest existing folder is resolved and the rest kept.
func physical(p string) (string, error) {
	if !filepath.IsAbs(p) {
		abs, err := filepath.Abs(p)
		if err != nil {
			return "", err
		}
		p = abs
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err == nil {
		return resolved, nil
	}
	parent := filepath.Dir(p)
	if !errors.Is(err, fs.ErrNotExist) || parent == p {
		return "", err
	}
	resolvedParent, err := physical(parent)
	if err != nil {
		return "", err
	}
	return filepath.Join(resolvedParent, filepath.Base(p)), nil
}
