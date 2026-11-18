package terragrunt

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/unit"
)

// Unit is a unit as Terragrunt found it.
type Unit struct {
	Path unit.Path
	// Dependencies are the units it reads outputs from, inside the repo.
	Dependencies []unit.Path
}

// Excluded is a unit an exclude block leaves out of a run (spec 2.6.4).
type Excluded struct {
	Unit   unit.Path
	Reason Reason
	// By is the unit whose exclude block leaves it out: itself, or a unit
	// that depends on it and excludes its dependencies.
	By unit.Path
}

// Discovery is what a run's discovery found under its target.
type Discovery struct {
	// Units are the units the run runs, in the order Terragrunt runs them.
	Units []Unit
	// Excluded are the units under the target that the run leaves out.
	Excluded []Excluded
}

// DiscoverInput is a discovery of the units a run of Verb over Target
// takes.
type DiscoverInput struct {
	Repo   repo.Repo
	Target unit.Path
	Verb   config.Verb
	Flags  Flags
}

// NoUnitsError refuses a run whose target holds no unit it can run (spec
// 2.6.5).
type NoUnitsError struct {
	Target unit.Path
	// Excluded are the units under the target its exclude blocks leave out,
	// where there are any.
	Excluded []Excluded
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *NoUnitsError) Error() string {
	return fmt.Sprintf("no unit to run under %s, %d excluded", e.Target, len(e.Excluded))
}

// Kind is errkind.KindNoUnits.
func (e *NoUnitsError) Kind() errkind.Kind { return errkind.KindNoUnits }

// ErrUnreadableFind is returned, wrapped, for find's output in a shape
// terrace doesn't know.
var ErrUnreadableFind = errors.New("terragrunt find's output unreadable")

// Discover generates the stacks the run can reach, then asks Terragrunt for
// the units under in's target, as its flags narrow or widen them (spec
// 2.6). A unit across the repo's boundaries is refused, as a target there
// is, and a target with no unit to run is a *NoUnitsError.
//
// find runs in the root, from which Terragrunt 1.1.6 lists the units a
// path filter takes. Beside a git filter it reads paths, and lists units,
// from the top of the git work tree, wherever it runs, and the
// dependencies of a unit it takes without them point into a checkout of
// its own. So --affected asks it only which units changed, with the git
// filter alone, and keeps those of the target's units, with their
// dependencies where --with-deps asks, from the first find, whose
// dependencies are the repo's own.
func (c Client) Discover(ctx context.Context, in DiscoverInput) (Discovery, error) {
	env := CleanEnvironment(c.Environ, "").Vars
	if err := c.generateStacks(ctx, in, env); err != nil {
		return Discovery{}, err
	}
	found, err := c.units(ctx, in, env)
	if err != nil {
		return Discovery{}, err
	}
	if err := c.place(ctx, in.Repo, found); err != nil {
		return Discovery{}, err
	}
	d, err := exclude(found, in.Verb)
	if err != nil {
		return Discovery{}, err
	}
	if len(d.Units) == 0 {
		return Discovery{}, &NoUnitsError{Target: in.Target, Excluded: d.Excluded}
	}
	return d, nil
}

// targetDir is the folder of in's target.
func (in DiscoverInput) targetDir() string {
	return filepath.Join(in.Repo.Root, filepath.FromSlash(in.Target.String()))
}

// generateStacks generates the stacks under in's target, or under the
// root where its flags reach outside the target (spec 2.6.2).
func (c Client) generateStacks(ctx context.Context, in DiscoverInput, env []string) error {
	dir := in.targetDir()
	if in.Flags.reachesOut() {
		dir = in.Repo.Root
	}
	args := []string{"stack", "generate", "--no-filters-file", "--non-interactive", "--no-color"}
	if _, err := c.run(ctx, call{Dir: dir, Env: env, Args: args}); err != nil {
		return fmt.Errorf("generate stacks: %w", err)
	}
	return nil
}

// units are the units of in's target, as its flags narrow or widen them
// (spec 2.6.1, 2.6.3).
func (c Client) units(ctx context.Context, in DiscoverInput, env []string) ([]found, error) {
	filters, err := in.Flags.unitFilters(in.Target)
	if err != nil {
		return nil, err
	}
	units, err := c.find(ctx, in.Repo.Root, env, filters)
	if err != nil || !in.Flags.Affected {
		return units, err
	}
	changed, err := c.find(ctx, in.Repo.Root, env, affectedFilter())
	if err != nil {
		return nil, err
	}
	return affectedOf(units, changedPaths(changed, in.Repo), in), nil
}

// find lists the units filters take, running in root.
func (c Client) find(ctx context.Context, root string, env, filters []string) ([]found, error) {
	// No --log-format json: on Terragrunt 1.1.6, given before --json, it
	// turns find's output to text.
	args := slices.Concat([]string{
		"find", "--no-filters-file", "--non-interactive", "--no-color",
		"--json", "--dependencies", "--dag", "--exclude",
	}, filters)
	out, err := c.run(ctx, call{Dir: root, Env: env, Args: args})
	if err != nil {
		return nil, fmt.Errorf("find units: %w", err)
	}
	found, err := readFind(out)
	if err != nil {
		return nil, fmt.Errorf("find units in %s: %w", root, err)
	}
	return found, nil
}

// changedPaths are the paths from r's root of the units changed lists, a
// find of the git filter, which lists them from the top of r's git work
// tree.
func changedPaths(changed []found, r repo.Repo) map[string]bool {
	top := r.GitTop
	if top == "" {
		top = r.Root
	}
	paths := map[string]bool{}
	for _, c := range changed {
		if rel, err := filepath.Rel(r.Root, filepath.Join(top, filepath.FromSlash(c.listed))); err == nil {
			paths[filepath.ToSlash(rel)] = true
		}
	}
	return paths
}

// affectedOf are the units of in's target whose paths changed holds, with
// the units they depend on where in's flags take dependencies, in the
// order units lists them.
func affectedOf(units []found, changed map[string]bool, in DiscoverInput) []found {
	deps := map[string][]unit.Path{}
	var next []string
	for _, u := range units {
		p := path.Clean(u.listed)
		deps[p] = u.Dependencies
		if changed[p] && within(in.Target, p) {
			next = append(next, p)
		}
	}
	keep := map[string]bool{}
	for len(next) > 0 {
		p := next[0]
		next = next[1:]
		if keep[p] {
			continue
		}
		keep[p] = true
		if in.Flags.WithDeps {
			for _, d := range deps[p] {
				next = append(next, d.String())
			}
		}
	}
	return slices.DeleteFunc(units, func(u found) bool { return !keep[path.Clean(u.listed)] })
}

// within reports whether p, a slash path from the root, is target or
// below it.
func within(target unit.Path, p string) bool {
	return target.IsRoot() || p == target.String() || strings.HasPrefix(p, target.String()+"/")
}

// place names each unit found by its path from r's root, refusing one
// across the repo's boundaries as a target there is refused.
func (c Client) place(ctx context.Context, r repo.Repo, found []found) error {
	for i, f := range found {
		placed, err := c.Boundaries.Target(ctx, r, repo.TargetInput{Cwd: r.Root, Target: filepath.FromSlash(f.listed)})
		if err != nil {
			return fmt.Errorf("unit %s: %w", f.listed, err)
		}
		found[i].Path = placed
	}
	return nil
}

// found is a unit find listed: its path as listed, from the root, which
// find runs in, and its dependencies. Its Path is set once it's placed in
// the repo.
type found struct {
	Unit
	listed  string
	exclude *excludeBlock
}

// excludeBlock is a unit's exclude block, as find shows it.
type excludeBlock struct {
	If                  *bool    `json:"if"`
	Actions             []string `json:"actions"`
	ExcludeDependencies *bool    `json:"exclude_dependencies"`
}

// findEntry is one entry of find's JSON: a unit or a stack, its paths
// from the folder find ran in.
type findEntry struct {
	Type         string        `json:"type"`
	Path         string        `json:"path"`
	Dependencies []string      `json:"dependencies"`
	Exclude      *excludeBlock `json:"exclude"`
}

// readFind reads find's JSON, run in the root, into its units. A
// dependency outside the root is no unit terrace can name, so it's left
// out; a unit there is refused as it's placed.
func readFind(out []byte) ([]found, error) {
	var entries []findEntry
	if err := json.Unmarshal(out, &entries); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreadableFind, err)
	}
	var units []found
	for _, e := range entries {
		if e.Type != "unit" {
			continue
		}
		if e.Path == "" {
			return nil, fmt.Errorf("%w: a unit with no path", ErrUnreadableFind)
		}
		f := found{listed: e.Path, exclude: e.Exclude}
		for _, dep := range e.Dependencies {
			if d, err := unit.ParsePath(dep); err == nil {
				f.Dependencies = append(f.Dependencies, d)
			}
		}
		units = append(units, f)
	}
	return units, nil
}

// ErrUnreadableExclude is returned, wrapped, for an exclude block that
// doesn't say whether it applies, which terrace won't guess.
var ErrUnreadableExclude = errors.New("an exclude block with no if")

// exclude parts found into the units a run of v runs and those it leaves
// out, as Terragrunt's run of v's own command would: a unit whose exclude
// block covers the command, and, where the block excludes its
// dependencies, the units it depends on.
func exclude(units []found, v config.Verb) (Discovery, error) {
	by := map[unit.Path]unit.Path{}
	for _, u := range units {
		covers, err := u.exclude.covers(string(v))
		if err != nil {
			return Discovery{}, fmt.Errorf("unit %s: %w", u.Path, err)
		}
		if !covers {
			continue
		}
		by[u.Path] = u.Path
		if b := u.exclude.ExcludeDependencies; b != nil && *b {
			for _, dep := range u.Dependencies {
				if _, ok := by[dep]; !ok {
					by[dep] = u.Path
				}
			}
		}
	}
	var d Discovery
	for _, u := range units {
		if b, ok := by[u.Path]; ok {
			d.Excluded = append(d.Excluded, Excluded{Unit: u.Path, Reason: ReasonExcludeBlock, By: b})
			continue
		}
		d.Units = append(d.Units, u.Unit)
	}
	return d, nil
}

// covers reports whether the block leaves a unit out of command: it
// applies, and its actions name the command, all commands, or all but
// output where the command isn't output.
func (e *excludeBlock) covers(command string) (bool, error) {
	if e == nil {
		return false, nil
	}
	if e.If == nil {
		return false, ErrUnreadableExclude
	}
	if !*e.If {
		return false, nil
	}
	return slices.ContainsFunc(e.Actions, func(a string) bool {
		return a == command || a == "all" || a == "all_except_output" && command != string(config.VerbOutput)
	}), nil
}
