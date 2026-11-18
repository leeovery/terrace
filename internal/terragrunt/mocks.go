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

// unmocked drops from each result's mock reads the dependencies its unit
// reads no outputs of, as Terragrunt renders the unit's config: one whose
// every dependency block sets skip_outputs. Terragrunt logs the warning it
// logs for a mock read for such a dependency too. A read outside the root,
// which the warning names no dependency of, goes where the unit has a
// dependency outside the root and each skips its outputs. A unit whose
// config can't be rendered keeps its reads whole, with the error.
func (c Client) unmocked(ctx context.Context, in RunInput, results []Result) ([]Result, error) {
	var errs []error
	for i, r := range results {
		if len(r.MockFrom) == 0 && !r.MockOutside {
			continue
		}
		read, err := c.outputsRead(ctx, in, r.Unit)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		results[i].MockFrom = slices.DeleteFunc(slices.Clone(r.MockFrom), func(p unit.Path) bool {
			return slices.Contains(read.skipped, p)
		})
		results[i].MockOutside = r.MockOutside && (read.outside || !read.outsideAny)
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

// outputs is what a unit's rendered config says of its dependencies'
// outputs.
type outputs struct {
	// skipped are its dependencies inside the root whose every dependency
	// block sets skip_outputs.
	skipped []unit.Path
	// outsideAny reports whether it has a dependency outside the root, and
	// outside whether one of those is read: a dependency block of one
	// doesn't set skip_outputs.
	outsideAny, outside bool
}

// outputsRead is what Terragrunt renders of u's config of its
// dependencies' outputs, under in's environment, the plan's, reading no
// dependency's outputs.
func (c Client) outputsRead(ctx context.Context, in RunInput, u unit.Path) (outputs, error) {
	dir := filepath.Join(in.Root, filepath.FromSlash(u.String()))
	out, err := c.run(ctx, call{Dir: dir, Env: CleanEnvironment(c.Environ, in.Profile).Vars, Args: []string{
		"render", "--json", "--non-interactive", "--no-color",
		"--experiment", "optional-dependency-outputs", "--no-dependency-outputs",
	}})
	if e, ok := errors.AsType[*Error](err); ok && e.class == nil {
		e.class = experimentRefused(e.Said)
	}
	if err != nil {
		return outputs{}, fmt.Errorf("render %s's config: %w", u, err)
	}
	var config renderedConfig
	if err := json.Unmarshal(out, &config); err != nil {
		return outputs{}, fmt.Errorf("render %s's config: %w: %w", u, ErrUnreadableRender, err)
	}
	var read outputs
	skips := map[unit.Path]bool{}
	for _, d := range config.Dependency {
		skip := d.Skip != nil && *d.Skip
		p, ok := dependencyAt(in.Root, dir, d.ConfigPath)
		if !ok {
			read.outsideAny = true
			read.outside = read.outside || !skip
			continue
		}
		if all, seen := skips[p]; seen {
			skip = skip && all
		}
		skips[p] = skip
	}
	for p, skip := range skips {
		if skip {
			read.skipped = append(read.skipped, p)
		}
	}
	return read, nil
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
