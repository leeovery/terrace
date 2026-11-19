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
// logs for a mock read for such a dependency too. A dependency outside the
// root is matched by its folder, as the warning names it. A unit whose
// config can't be rendered keeps its reads whole, with the error.
func (c Client) unmocked(ctx context.Context, in RunInput, results []Result) ([]Result, error) {
	var errs []error
	for i, r := range results {
		if len(r.MockFrom) == 0 && len(r.MockOutside) == 0 {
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
		results[i].MockOutside = slices.DeleteFunc(slices.Clone(r.MockOutside), func(folder string) bool {
			return slices.Contains(read.skippedOutside, folder)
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

// outputs is what a unit's rendered config says of its dependencies'
// outputs.
type outputs struct {
	// skipped are its dependencies inside the root whose every dependency
	// block sets skip_outputs, and skippedOutside the folders of those
	// outside it.
	skipped        []unit.Path
	skippedOutside []string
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
	skips := map[string]bool{}
	for _, d := range config.Dependency {
		folder := dependencyFolder(dir, d.ConfigPath)
		skip := d.Skip != nil && *d.Skip
		if all, seen := skips[folder]; seen {
			skip = skip && all
		}
		skips[folder] = skip
	}
	var read outputs
	for folder, skip := range skips {
		p, inside := dependencyAt(in.Root, folder)
		switch {
		case !skip:
		case inside:
			read.skipped = append(read.skipped, p)
		default:
			read.skippedOutside = append(read.skippedOutside, folder)
		}
	}
	return read, nil
}

// dependencyFolder is the folder a dependency block of the unit in dir
// names by configPath, a folder or its config file.
func dependencyFolder(dir, configPath string) string {
	at := configPath
	if !filepath.IsAbs(at) {
		at = filepath.Join(dir, at)
	}
	if filepath.Ext(at) == ".hcl" {
		at = filepath.Dir(at)
	}
	return filepath.Clean(at)
}

// dependencyAt is the unit at folder, a dependency's, from root; false
// where it's outside root.
func dependencyAt(root, folder string) (unit.Path, bool) {
	rel, err := filepath.Rel(root, folder)
	if err != nil {
		return unit.Path{}, false
	}
	p, err := unit.ParsePath(filepath.ToSlash(rel))
	return p, err == nil
}
