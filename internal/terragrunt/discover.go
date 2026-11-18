package terragrunt

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/git"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/unit"
)

// Unit is a unit as Terragrunt found it.
type Unit struct {
	Path unit.Path
	// Dependencies are the units it reads outputs from, inside the root,
	// whether the run takes them or not.
	Dependencies []unit.Path
}

// DiscoverInput is a discovery of the units under Target.
type DiscoverInput struct {
	Repo   repo.Repo
	Target unit.Path
	Flags  Flags
}

// Discovery is what Discover found under a target.
type Discovery struct {
	// Units are the units the run takes.
	Units []Unit
	// Removed are the units --affected found removed on the branch:
	// Terragrunt lists them from its work tree of the default branch, but
	// the repo's holds no config of theirs, so nothing runs them.
	Removed []unit.Path
}

// NoUnitsError refuses a run whose target holds no unit (spec 2.6.5).
type NoUnitsError struct {
	Target unit.Path
	// Affected records whether the discovery was of --affected.
	Affected bool
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *NoUnitsError) Error() string {
	if e.Affected {
		return fmt.Sprintf("no unit changed under %s", e.Target)
	}
	return fmt.Sprintf("no unit under %s", e.Target)
}

// Kind is errkind.KindNoUnits.
func (e *NoUnitsError) Kind() errkind.Kind { return errkind.KindNoUnits }

// OutsideError refuses a run that takes a unit outside the repo's root, as
// a dependency --with-deps brings in can be.
type OutsideError struct {
	// Unit is the unit as Terragrunt lists it, from the folder find ran in.
	Unit string
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *OutsideError) Error() string {
	return fmt.Sprintf("unit %s is outside the repo's root", e.Unit)
}

// Kind is errkind.KindConfig.
func (e *OutsideError) Kind() errkind.Kind { return errkind.KindConfig }

// NamedAlikeError refuses a run holding the root's own unit and Unit, whose
// path is the root's folder name: Terragrunt's report names both by that
// name, so none of its rows could say which of the two it's about.
type NamedAlikeError struct {
	Unit unit.Path
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *NamedAlikeError) Error() string {
	return fmt.Sprintf("the root's unit and %s are named alike in terragrunt's report", e.Unit)
}

// Kind is errkind.KindConfig.
func (e *NamedAlikeError) Kind() errkind.Kind { return errkind.KindConfig }

// GitError is git failing to say what discovery asks of the repo: its
// checkouts, or its default branch.
type GitError struct {
	Err error
}

func (e *GitError) Error() string { return e.Err.Error() }

// Unwrap gives git's error.
func (e *GitError) Unwrap() error { return e.Err }

// Kind is errkind.KindVersion where git isn't there, else
// errkind.KindConfig: the repo is what git can't read.
func (e *GitError) Kind() errkind.Kind {
	if errors.Is(e.Err, git.ErrNotInstalled) {
		return errkind.KindVersion
	}
	return errkind.KindConfig
}

// ErrUnreadableFind is returned, wrapped, for find's output in a shape
// terrace doesn't know.
var ErrUnreadableFind error = unexpected("terragrunt find's output unreadable")

// Discover generates the stacks the run can reach, then asks Terragrunt for
// the units under in's target, as its flags narrow or widen them (spec
// 2.6): every unit, whatever its exclude block says, since Terragrunt's
// report says which it leaves out. A target with no unit, or none there,
// is a *NoUnitsError, with the Discovery of what --affected found removed,
// where it found any. A unit under a ConfigFile other than the root's is
// refused.
//
// find runs at the top of the root's git work tree: beside a git filter,
// Terragrunt 1.1.6 reads paths and lists units from there, wherever it
// runs. The git work trees and other repos within the target's reach are
// left out, as their units are another checkout's. find evaluates no
// config, so discovery needs no credentials: Validate and ToolVersions,
// which do, run under the run's own.
func (c Client) Discover(ctx context.Context, in DiscoverInput) (Discovery, error) {
	if _, err := os.Stat(in.targetDir()); errors.Is(err, fs.ErrNotExist) {
		return Discovery{}, &NoUnitsError{Target: in.Target, Affected: in.Flags.Affected}
	}
	env := CleanEnvironment(c.Environ, "").Vars
	units, err := c.list(ctx, in, env)
	if err != nil {
		return Discovery{}, err
	}
	d, err := c.inWorkTree(ctx, in, env, units)
	if err != nil {
		return Discovery{}, err
	}
	if err := in.refused(d.Units); err != nil {
		return Discovery{Removed: d.Removed}, err
	}
	return d, nil
}

// list generates the stacks the run can reach and lists its units.
func (c Client) list(ctx context.Context, in DiscoverInput, env []string) ([]Unit, error) {
	if err := c.generateStacks(ctx, in, env); err != nil {
		return nil, err
	}
	s := scopeOf(in.Repo)
	nested, err := c.nestedCheckouts(ctx, in.Repo, s)
	if err != nil {
		return nil, err
	}
	changed, err := c.changed(ctx, in)
	if err != nil {
		return nil, err
	}
	filters, err := s.filters(in.Target, in.Flags, changed, nested)
	if err != nil {
		return nil, err
	}
	return c.find(ctx, s.dir, env, filters, s.units)
}

// changed is the filter of the units changed since the repo's default
// branch, for --affected, and none without it. Outside a git work tree
// there's no repo to ask: the branch is main, git's last answer, and
// Terragrunt says why it can't read changes there.
func (c Client) changed(ctx context.Context, in DiscoverInput) (string, error) {
	if !in.Flags.Affected {
		return "", nil
	}
	branch := "main"
	if in.Repo.GitTop != "" {
		var err error
		if branch, err = c.Git.DefaultBranch(ctx, in.Repo.GitTop); err != nil {
			return "", fmt.Errorf("find the default branch: %w", &GitError{Err: err})
		}
	}
	return changedSince(branch)
}

// inWorkTree splits units, as --affected found them, into those the
// repo's work tree holds, as a find of them in the root lists them, and
// those removed on the branch, which it doesn't. --affected names a
// unit's dependencies in Terragrunt's own work tree of the default
// branch, no unit of the repo's: the find in the root names them in the
// repo's.
func (c Client) inWorkTree(ctx context.Context, in DiscoverInput, env []string, units []Unit) (Discovery, error) {
	if !in.Flags.Affected || len(units) == 0 {
		return Discovery{Units: units}, nil
	}
	filters, err := runFilters(paths(units))
	if err != nil {
		return Discovery{}, err
	}
	there, err := c.find(ctx, in.Repo.Root, env, filters, rootUnits)
	if err != nil {
		return Discovery{}, err
	}
	d := Discovery{Units: there}
	for _, u := range units {
		if !slices.Contains(paths(there), u.Path) {
			d.Removed = append(d.Removed, u.Path)
		}
	}
	return d, nil
}

// refused refuses units the run can't take: none at all, one under a
// ConfigFile other than the root's, or two Terragrunt's report names
// alike.
func (in DiscoverInput) refused(units []Unit) error {
	if len(units) == 0 {
		return &NoUnitsError{Target: in.Target, Affected: in.Flags.Affected}
	}
	for _, u := range units {
		if err := in.Repo.UnderOwnConfig(u.Path); err != nil {
			return err
		}
	}
	return namedApart(in.Repo.Root, units)
}

// namedApart refuses units holding both the root's own unit and the unit
// Terragrunt's report names alike.
func namedApart(root string, units []Unit) error {
	has := func(p unit.Path) bool { return slices.ContainsFunc(units, func(u Unit) bool { return u.Path == p }) }
	alike, err := unit.ParsePath(filepath.Base(root))
	if err == nil && has(unit.Root()) && has(alike) {
		return &NamedAlikeError{Unit: alike}
	}
	return nil
}

// targetDir is the folder of in's target.
func (in DiscoverInput) targetDir() string {
	return filepath.Join(in.Repo.Root, filepath.FromSlash(in.Target.String()))
}

// stackDir is the folder Terragrunt generates stacks into, under a stack's
// own folder.
const stackDir = ".terragrunt-stack"

// generateStacks generates the stacks under in's target, or under the
// root where its flags reach outside the target (spec 2.6.2). A target
// inside a stack's generated folder is generated from the folder holding
// the outermost one, the stack whose generation makes it. Under a target
// that holds other checkouts, Terragrunt generates their stacks too, as
// its own run --all does.
func (c Client) generateStacks(ctx context.Context, in DiscoverInput, env []string) error {
	dir := in.Repo.Root
	if !in.Flags.reachesOut() {
		names := strings.Split(in.Target.String(), "/")
		if i := slices.Index(names, stackDir); i >= 0 {
			names = names[:i]
		}
		dir = filepath.Join(dir, filepath.Join(names...))
	}
	args := []string{"stack", "generate", "--no-filters-file", "--non-interactive", "--no-color"}
	if _, err := c.run(ctx, call{Dir: dir, Env: env, Args: args}); err != nil {
		return fmt.Errorf("generate stacks: %w", err)
	}
	return nil
}

// nestedCheckouts are the git work trees and other repos below s's folder,
// other than the one holding r's root, by their paths from s's folder.
func (c Client) nestedCheckouts(ctx context.Context, r repo.Repo, s scope) ([]string, error) {
	if r.GitTop == "" {
		return nil, nil
	}
	trees, err := c.Git.WorkTrees(ctx, r.GitTop)
	if err != nil {
		return nil, fmt.Errorf("list git work trees: %w", &GitError{Err: err})
	}
	links, err := c.Git.Gitlinks(ctx, r.GitTop)
	if err != nil {
		return nil, fmt.Errorf("list the repos git's index holds: %w", &GitError{Err: err})
	}
	var nested []string
	for _, dir := range slices.Concat(trees, links) {
		rel, err := filepath.Rel(s.dir, dir)
		if err == nil && rel != "." && filepath.IsLocal(rel) {
			nested = append(nested, filepath.ToSlash(rel))
		}
	}
	return nested, nil
}

// find lists the units filters take, run in dir, read by fromFind.
func (c Client) find(ctx context.Context, dir string, env, filters []string, fromFind func([]found) ([]Unit, error)) ([]Unit, error) {
	// No --log-format json: on Terragrunt 1.1.6, given before --json, it
	// turns find's output to text.
	args := slices.Concat([]string{
		"find", "--no-filters-file", "--non-interactive", "--no-color", "--json", "--dependencies", "--dag",
	}, filters)
	out, err := c.run(ctx, call{Dir: dir, Env: env, Args: args})
	if err != nil {
		return nil, fmt.Errorf("find units: %w", err)
	}
	found, err := readFind(out)
	if err != nil {
		return nil, fmt.Errorf("find units in %s: %w", dir, err)
	}
	return fromFind(found)
}

// rootUnits are found's units, listed by a find run in the root.
func rootUnits(found []found) ([]Unit, error) {
	return scope{}.units(found)
}

// found is a unit as find lists it: its path and its dependencies' from
// the folder find ran in.
type found struct {
	path string
	deps []string
}

// findEntry is one entry of find's JSON: a unit or a stack.
type findEntry struct {
	Type         string   `json:"type"`
	Path         string   `json:"path"`
	Dependencies []string `json:"dependencies"`
}

// readFind reads find's JSON into its units, each once: find lists a unit
// as often as the filters it gives take it.
func readFind(out []byte) ([]found, error) {
	var entries []findEntry
	if err := json.Unmarshal(out, &entries); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreadableFind, err)
	}
	var units []found
	seen := map[string]bool{}
	for _, e := range entries {
		if e.Type != "unit" || seen[e.Path] {
			continue
		}
		if e.Path == "" {
			return nil, fmt.Errorf("%w: a unit with no path", ErrUnreadableFind)
		}
		seen[e.Path] = true
		units = append(units, found{path: e.Path, deps: e.Dependencies})
	}
	return units, nil
}
