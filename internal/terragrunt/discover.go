package terragrunt

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"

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
func (c Client) Discover(ctx context.Context, in DiscoverInput) (Discovery, error) {
	env := CleanEnvironment(c.Environ, "").Vars
	if err := c.generateStacks(ctx, in, env); err != nil {
		return Discovery{}, err
	}
	found, err := c.find(ctx, in, env)
	if err != nil {
		return Discovery{}, err
	}
	if err := c.place(ctx, in, found); err != nil {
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

// find lists the units under in's target, as its flags narrow or widen
// them (spec 2.6.1, 2.6.3).
func (c Client) find(ctx context.Context, in DiscoverInput, env []string) ([]found, error) {
	// No --log-format json: on Terragrunt 1.1.6, given before --json, it
	// turns find's output to text.
	args := slices.Concat([]string{
		"find", "--no-filters-file", "--non-interactive", "--no-color",
		"--json", "--dependencies", "--dag", "--exclude",
	}, in.Flags.filters())
	out, err := c.run(ctx, call{Dir: in.targetDir(), Env: env, Args: args})
	if err != nil {
		return nil, fmt.Errorf("find units: %w", err)
	}
	found, err := readFind(out, in.Target)
	if err != nil {
		return nil, fmt.Errorf("find units in %s: %w", in.targetDir(), err)
	}
	return found, nil
}

// place names each unit found by its path from the root, refusing one
// across the repo's boundaries as a target there is refused.
func (c Client) place(ctx context.Context, in DiscoverInput, found []found) error {
	for i, f := range found {
		placed, err := c.Boundaries.Target(ctx, in.Repo, repo.TargetInput{Cwd: in.targetDir(), Target: filepath.FromSlash(f.listed)})
		if err != nil {
			return fmt.Errorf("unit %s: %w", f.listed, err)
		}
		found[i].Path = placed
	}
	return nil
}

// found is a unit find listed: its path as listed, from the folder find
// ran in, and its dependencies from the repo's root. Its Path is set once
// it's placed in the repo.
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

// readFind reads find's JSON, run in the folder target, into its units. A
// dependency outside the root is no unit terrace can name, so it's left
// out; a unit there is refused as it's placed.
func readFind(out []byte, target unit.Path) ([]found, error) {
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
			if d, err := fromTarget(target, dep); err == nil {
				f.Dependencies = append(f.Dependencies, d)
			}
		}
		units = append(units, f)
	}
	return units, nil
}

// fromTarget is the path from the root of rel, a path from target.
func fromTarget(target unit.Path, rel string) (unit.Path, error) {
	if path.IsAbs(rel) {
		return unit.Path{}, fmt.Errorf("%q: %w", rel, unit.ErrInvalidPath)
	}
	return unit.ParsePath(path.Join(target.String(), rel))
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
