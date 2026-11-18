package terragrunt

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/leeovery/terrace/internal/unit"
)

// ErrUnreadableRender is returned, wrapped, for a unit's rendered config in
// a shape terrace doesn't know.
var ErrUnreadableRender error = unexpected("terragrunt render's output unreadable")

// unmocked drops from each result's MockFrom the dependencies its unit
// reads no outputs of, as Terragrunt renders the unit's config: one whose
// every dependency block sets skip_outputs. Terragrunt logs the warning it
// logs for a mock read for such a dependency too. A unit whose config
// can't be rendered keeps its MockFrom whole, with the error.
func (c Client) unmocked(ctx context.Context, in RunInput, results []Result) ([]Result, error) {
	var errs []error
	for i, r := range results {
		if len(r.MockFrom) == 0 {
			continue
		}
		skipped, err := c.skippedOutputs(ctx, in, r.Unit)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		results[i].MockFrom = slices.DeleteFunc(slices.Clone(r.MockFrom), func(p unit.Path) bool {
			return slices.Contains(skipped, p)
		})
	}
	return results, errors.Join(errs...)
}

// renderedConfig is what terrace reads of a unit's config, as render --json
// gives it.
type renderedConfig struct {
	Dependency map[string]struct {
		ConfigPath string `json:"config_path"`
		// Skip is skip_outputs, as render names it.
		Skip *bool `json:"skip"`
	} `json:"dependency"`
}

// skippedOutputs are the dependencies of u, inside the root, whose every
// dependency block sets skip_outputs, as Terragrunt renders u's config
// under in's environment, the plan's, reading no dependency's outputs.
func (c Client) skippedOutputs(ctx context.Context, in RunInput, u unit.Path) ([]unit.Path, error) {
	dir := filepath.Join(in.Root, filepath.FromSlash(u.String()))
	out, err := c.run(ctx, call{Dir: dir, Env: CleanEnvironment(c.Environ, in.Profile).Vars, Args: []string{
		"render", "--json", "--non-interactive", "--no-color",
		"--experiment", "optional-dependency-outputs", "--no-dependency-outputs",
	}})
	if e, ok := errors.AsType[*Error](err); ok && e.class == nil {
		e.class = experimentRefused(e.Said)
	}
	if err != nil {
		return nil, fmt.Errorf("render %s's config: %w", u, err)
	}
	var config renderedConfig
	if err := json.Unmarshal(out, &config); err != nil {
		return nil, fmt.Errorf("render %s's config: %w: %w", u, ErrUnreadableRender, err)
	}
	skips := map[unit.Path]bool{}
	for _, d := range config.Dependency {
		p, ok := dependencyAt(in.Root, dir, d.ConfigPath)
		if !ok {
			continue
		}
		skip := d.Skip != nil && *d.Skip
		if all, seen := skips[p]; seen {
			skip = skip && all
		}
		skips[p] = skip
	}
	var skipped []unit.Path
	for p, skip := range skips {
		if skip {
			skipped = append(skipped, p)
		}
	}
	return skipped, nil
}

// dependencyAt is the unit a dependency block of the unit in dir names by
// configPath, a folder or its config file, from root; false where it's
// outside root.
func dependencyAt(root, dir, configPath string) (unit.Path, bool) {
	at := configPath
	if !filepath.IsAbs(at) {
		at = filepath.Join(dir, at)
	}
	if filepath.Ext(at) == ".hcl" {
		at = filepath.Dir(at)
	}
	rel, err := filepath.Rel(root, at)
	if err != nil {
		return unit.Path{}, false
	}
	p, err := unit.ParsePath(filepath.ToSlash(rel))
	return p, err == nil
}
