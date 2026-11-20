package terragrunt

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"slices"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/unit"
)

// ExcludedInput asks which of units their exclude blocks leave out of a
// command.
type ExcludedInput struct {
	// Root is the repo's root, a physical path, which the finds run in.
	Root  string
	Units []unit.Path
	// Profile is the AWS profile the finds run under, as find evaluates
	// the units' config; the empty one keeps the environment's credentials.
	Profile config.ProfileName
	// Command is the OpenTofu or Terraform command a run would run, as plan
	// or output.
	Command string
}

// Excluded are those of in's units whose exclude blocks leave them out of a
// run of in's command, in in's order, as Terragrunt's own finds say: one
// gives each unit's exclude block, its if evaluated, and one builds the
// queue as if the command ran. Terragrunt 1.1.6's queue leaves out every
// unit whose block's actions take the command, whatever its if says, where
// a run leaves out only those whose if holds too: so a unit is excluded
// where its if holds and the queue leaves it out.
func (c Client) Excluded(ctx context.Context, in ExcludedInput) ([]unit.Path, error) {
	env := CleanEnvironment(c.Environ, in.Profile).Vars
	listed, err := c.findBlocks(ctx, in, env, in.Units, "--exclude")
	if err != nil {
		return nil, err
	}
	blocked := slices.DeleteFunc(slices.Clone(in.Units), func(u unit.Path) bool {
		return !slices.ContainsFunc(listed, func(l listedUnit) bool { return l.path == u && l.blocked })
	})
	if len(blocked) == 0 {
		return nil, nil
	}
	queued, err := c.findBlocks(ctx, in, env, blocked, "--queue-construct-as", in.Command)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(blocked, func(u unit.Path) bool {
		return slices.ContainsFunc(queued, func(l listedUnit) bool { return l.path == u })
	}), nil
}

// listedUnit is a unit a find lists, and whether its exclude block's if
// holds.
type listedUnit struct {
	path    unit.Path
	blocked bool
}

// findBlocks is a find of units in in's root, with flags.
func (c Client) findBlocks(ctx context.Context, in ExcludedInput, env []string, units []unit.Path, flags ...string) ([]listedUnit, error) {
	filters, err := runFilters(units)
	if err != nil {
		return nil, err
	}
	// No --log-format json: on Terragrunt 1.1.6, given before --json, it
	// turns find's output to text.
	args := slices.Concat([]string{"find", "--no-filters-file", "--non-interactive", "--no-color", "--json"}, flags, filters)
	out, err := c.run(ctx, call{Dir: in.Root, Env: env, Args: args})
	if err != nil {
		return nil, fmt.Errorf("find the units excluded from %s: %w", in.Command, err)
	}
	listed, err := readBlocks(out)
	if err != nil {
		return nil, fmt.Errorf("find the units excluded from %s in %s: %w", in.Command, in.Root, err)
	}
	return listed, nil
}

// readBlocks reads the units of find's JSON, a find run in the root, each
// with whether its exclude block's if holds: a block with no if holds, as
// Terragrunt's queue takes it.
func readBlocks(out []byte) ([]listedUnit, error) {
	var entries []struct {
		Type    string `json:"type"`
		Path    string `json:"path"`
		Exclude *struct {
			If *bool `json:"if"`
		} `json:"exclude"`
	}
	if err := json.Unmarshal(out, &entries); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreadableFind, err)
	}
	var listed []listedUnit
	for _, e := range entries {
		if e.Type != "unit" {
			continue
		}
		p, ok := scope{}.fromRoot(e.Path)
		if !ok {
			return nil, &OutsideError{Unit: e.Path}
		}
		listed = append(listed, listedUnit{path: p, blocked: e.Exclude != nil && (e.Exclude.If == nil || *e.Exclude.If)})
	}
	return listed, nil
}
