package terragrunt

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/config"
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
	// Removed are the units --affected found removed on the branch, where
	// those are all it found (spec 4.1.12).
	Removed []unit.Path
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

// GitError is git failing to say what discovery asks of the repo: the
// checkouts it holds, the folders it doesn't track or ignores, or the work
// tree a unit is in.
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
// is a *NoUnitsError naming what --affected found removed, as the
// Discovery beside it does, where it found any. A unit under a ConfigFile
// other than the root's is refused.
//
// find runs at the top of the root's git work tree: beside a git filter,
// Terragrunt 1.1.6 reads paths and lists units from there, wherever it
// runs. The units of the checkouts nested in the repo are left out, as
// they're another checkout's (spec 2.6.9). find evaluates the units'
// config, as their dependencies need, here under no profile of the run's:
// what it finds is what the run's tiers are settled from, and Rediscover
// finds it again under the run's own.
func (c Client) Discover(ctx context.Context, in DiscoverInput) (Discovery, error) {
	if _, err := os.Stat(in.targetDir()); errors.Is(err, fs.ErrNotExist) {
		return Discovery{}, &NoUnitsError{Target: in.Target, Affected: in.Flags.Affected}
	}
	env := CleanEnvironment(c.Environ, "").Vars
	if err := c.generateStacks(ctx, in, env); err != nil {
		return Discovery{}, err
	}
	d, err := c.listed(ctx, in, env)
	if err != nil {
		return Discovery{}, err
	}
	if err := in.refused(d); err != nil {
		return Discovery{Removed: d.Removed}, err
	}
	return d, nil
}

// RediscoverInput is a discovery made again under a run's own
// environment.
type RediscoverInput struct {
	DiscoverInput
	// Profile names the AWS profile the run uses, as RunInput's does.
	Profile config.ProfileName
	// Found are the units Discover found, which the run's tiers were
	// settled on.
	Found []unit.Path
}

// ChangedUnitsError refuses a run whose units, found under its own
// environment, aren't those its tiers were settled on: a config that
// reads its units, or a dependency's config_path, through credentials.
type ChangedUnitsError struct {
	// Added are the units found under the run's environment alone, Gone
	// those found under it no more.
	Added, Gone []unit.Path
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *ChangedUnitsError) Error() string {
	return fmt.Sprintf("the run's own environment finds %v more and %v fewer units than its tiers were settled on", e.Added, e.Gone)
}

// Kind is errkind.KindConfig.
func (e *ChangedUnitsError) Kind() errkind.Kind { return errkind.KindConfig }

// Rediscover finds in's units again as Discover found them, but under
// in's profile, as a plan of them runs, since find evaluates their config:
// the units it finds, and their dependencies, are the run's. Units other
// than in.Found are a *ChangedUnitsError. Stacks aren't generated again.
func (c Client) Rediscover(ctx context.Context, in RediscoverInput) ([]Unit, error) {
	d, err := c.listed(ctx, in.DiscoverInput, CleanEnvironment(c.Environ, in.Profile).Vars)
	if err != nil {
		return nil, err
	}
	if err := ChangedUnits(in.Found, paths(d.Units)); err != nil {
		return nil, err
	}
	return d.Units, nil
}

// ChangedUnits is a *ChangedUnitsError where found, the units a run's own
// environment finds, aren't settled, those its tiers were settled on;
// else nil.
func ChangedUnits(settled, found []unit.Path) error {
	added := slices.DeleteFunc(slices.Clone(found), func(u unit.Path) bool { return slices.Contains(settled, u) })
	gone := slices.DeleteFunc(slices.Clone(settled), func(u unit.Path) bool { return slices.Contains(found, u) })
	if len(added) > 0 || len(gone) > 0 {
		return &ChangedUnitsError{Added: added, Gone: gone}
	}
	return nil
}

// listed are the units find lists under in's target, its stacks
// generated, under env, less those of the checkouts nested in the repo.
func (c Client) listed(ctx context.Context, in DiscoverInput, env []string) (Discovery, error) {
	s := scopeOf(in.Repo)
	nested, err := c.nestedCheckouts(ctx, in.Repo, s)
	if err != nil {
		return Discovery{}, err
	}
	var d Discovery
	if in.Flags.Affected {
		d, err = c.affected(ctx, in, env, s, nested)
	} else {
		d.Units, err = c.targets(ctx, in, env, s, nested)
	}
	if err != nil {
		return Discovery{}, err
	}
	d.Units, err = c.own(ctx, in.Repo, d.Units)
	if err != nil {
		return Discovery{}, err
	}
	return d, nil
}

// targets are the units under in's target, as its flags widen them, less
// those under the folders nested.
func (c Client) targets(ctx context.Context, in DiscoverInput, env []string, s scope, nested []string) ([]Unit, error) {
	filters, err := s.filters(in.Target, in.Flags, nested)
	if err != nil {
		return nil, err
	}
	return c.find(ctx, s.dir, env, filters, s.units)
}

// affected are the units under in's target that Terragrunt's
// --filter-affected finds changed since the repo's default branch, which
// Terragrunt names, and with --with-deps their dependencies (spec 3.2.1,
// 3.2.3), less the units under the folders nested.
//
// Terragrunt 1.1.6 takes the union of --filter-affected and a path filter
// beside it, so its find runs alone, and the units under the target are
// kept by their paths. It names a unit's dependencies in its own work tree
// of the default branch, no unit of the repo's, and lists the units
// removed on the branch too: a second find, of the units it kept, names
// those the repo's work tree holds, with their dependencies in it. The
// rest were removed on the branch, and nothing runs them.
func (c Client) affected(ctx context.Context, in DiscoverInput, env []string, s scope, nested []string) (Discovery, error) {
	if err := s.rootFilterable(); err != nil {
		return Discovery{}, err
	}
	exclusions, err := s.exclusions(path.Join(s.prefix, in.Target.String()), in.Flags, nested)
	if err != nil {
		return Discovery{}, err
	}
	changed, err := c.find(ctx, s.dir, env, append([]string{"--filter-affected"}, exclusions...), s.changedUnder(in.Target))
	if err != nil || len(changed) == 0 {
		return Discovery{}, err
	}
	filters, err := s.unitFilters(paths(changed), in.Flags)
	if err != nil {
		return Discovery{}, err
	}
	there, err := c.find(ctx, s.dir, env, append(filters, exclusions...), s.units)
	if err != nil {
		return Discovery{}, err
	}
	d := Discovery{Units: there}
	for _, u := range changed {
		if !slices.Contains(paths(there), u.Path) {
			d.Removed = append(d.Removed, u.Path)
		}
	}
	return d, nil
}

// refused refuses d's units where the run can't take them: none at all,
// one under a ConfigFile other than the root's, or two Terragrunt's report
// names alike.
func (in DiscoverInput) refused(d Discovery) error {
	if len(d.Units) == 0 {
		return &NoUnitsError{Target: in.Target, Affected: in.Flags.Affected, Removed: d.Removed}
	}
	for _, u := range d.Units {
		if err := in.Repo.UnderOwnConfig(u.Path); err != nil {
			return err
		}
	}
	return namedApart(in.Repo.Root, d.Units)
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
// own folder. Terragrunt's output names no stack's generated folder: find
// lists a stack by its own folder and each unit by its path, and stack
// generate writes no listing at all. So the name is written here, as
// Terragrunt 1.1.6 writes it.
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
		return &StepError{Step: StepStacks, Err: err}
	}
	return nil
}

// nestedCheckouts are the checkouts below s's folder other than the one
// holding r's root, by their paths from s's folder: the git work trees,
// the repos git's index records, and the untracked repos git stops at.
// Each is spelled as the disk holds it, as find spells what it lists, not
// as git keeps it typed. A checkout in a folder git ignores, which git
// lists as the folder alone, is found apart, unit by unit (own).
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
	untracked, err := c.Git.UntrackedFolders(ctx, r.GitTop)
	if err != nil {
		return nil, fmt.Errorf("list the folders git doesn't track: %w", &GitError{Err: err})
	}
	var nested []string
	for _, dir := range slices.Concat(trees, links, slices.DeleteFunc(untracked, notARepo)) {
		p, err := repo.Physical(dir)
		if err != nil {
			continue // a checkout that isn't there, or can't be read, holds nothing find lists
		}
		rel, err := filepath.Rel(s.dir, p)
		if err == nil && rel != "." && filepath.IsLocal(rel) && !slices.Contains(nested, filepath.ToSlash(rel)) {
			nested = append(nested, filepath.ToSlash(rel))
		}
	}
	return nested, nil
}

// notARepo reports whether dir holds no .git, a repo's folder or the file
// a work tree's or a submodule's is.
func notARepo(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err != nil
}

// own are units less those of a checkout nested in a folder git ignores,
// which git lists as the folder alone, so no filter left them out (spec
// 2.6.9). Every other unit there is the repo's, as a stack's generated
// units, a local unit, or a root in an outer repo's ignored folder are.
func (c Client) own(ctx context.Context, r repo.Repo, units []Unit) ([]Unit, error) {
	if r.GitTop == "" || len(units) == 0 {
		return units, nil
	}
	ignored, err := c.Git.IgnoredFolders(ctx, r.GitTop)
	if err != nil {
		return nil, fmt.Errorf("list the folders git ignores: %w", &GitError{Err: err})
	}
	p := placer{git: c.Git, top: r.GitTop}
	for _, folder := range ignored {
		p.ignored = append(p.ignored, physicalOr(folder))
	}
	var kept []Unit
	for _, u := range units {
		ours, err := p.ours(ctx, filepath.Join(r.Root, filepath.FromSlash(u.Path.String())))
		if err != nil {
			return nil, fmt.Errorf("find the git work tree of %s: %w", u.Path, err)
		}
		if ours {
			kept = append(kept, u)
		}
	}
	return kept, nil
}

// placer tells the units of the repo whose work tree's top is top from
// those of the checkouts nested in the folders git ignores.
type placer struct {
	git     Git
	top     string
	ignored []string
	// others are the tops of the other work trees git has placed a unit
	// in, whose units need no asking again.
	others []string
}

// ours reports whether the unit in dir is the repo's. One outside the
// folders git ignores is, and so is one with no .git between it and the
// ignored folder holding it, which git listed from the repo's top. Where
// there is a .git, git places the unit: in another work tree, or in a
// checkout git ran and couldn't read, it's that checkout's. Only git
// failing to run at all is an error, a *GitError.
func (p *placer) ours(ctx context.Context, dir string) (bool, error) {
	i := slices.IndexFunc(p.ignored, func(folder string) bool { return inside(folder, dir) })
	switch {
	case i < 0:
		return true, nil
	case slices.ContainsFunc(p.others, func(top string) bool { return inside(top, dir) }):
		return false, nil
	case !checkoutBetween(dir, p.ignored[i]):
		return true, nil
	}
	top, err := p.git.TopLevel(ctx, dir)
	switch {
	case err != nil && ctx.Err() == nil && exited(err):
		return false, nil
	case err != nil:
		return false, &GitError{Err: err}
	}
	top = physicalOr(top)
	if top == p.top {
		return true, nil
	}
	p.others = append(p.others, top)
	return false, nil
}

// checkoutBetween reports whether a folder from dir up to folder, both
// included, holds a .git, a repo's folder or the file a work tree's or a
// submodule's is. dir is folder or below it.
func checkoutBetween(dir, folder string) bool {
	for {
		if !notARepo(dir) {
			return true
		}
		if dir == folder || filepath.Dir(dir) == dir {
			return false
		}
		dir = filepath.Dir(dir)
	}
}

// exited reports whether err is git's own refusal, from a run that exited.
func exited(err error) bool {
	gitErr, ok := errors.AsType[*git.Error](err)
	return ok && gitErr.Exited()
}

// physicalOr is dir as the disk holds it, or as given where it can't be
// read.
func physicalOr(dir string) string {
	if p, err := repo.Physical(dir); err == nil {
		return p
	}
	return dir
}

// inside reports whether dir is folder or below it.
func inside(folder, dir string) bool {
	rel, err := filepath.Rel(folder, dir)
	return err == nil && filepath.IsLocal(rel)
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
		return nil, &StepError{Step: StepFind, Err: err}
	}
	found, err := readFind(out)
	if err != nil {
		return nil, fmt.Errorf("find units in %s: %w", dir, err)
	}
	return fromFind(found)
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
