package terragrunt

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/unit"
)

// Output is one of a unit's outputs, as OpenTofu's output -json gives it.
// A sensitive output keeps no value: terrace never holds one (spec 3.4.15).
type Output struct {
	Name      string
	Sensitive bool
	// Value is the output's value as JSON, nil where it's sensitive.
	Value jsontext.Value
}

// OutputsInput is a read of units' outputs.
type OutputsInput struct {
	// Root is the repo's root, a physical path, which each read runs in.
	Root  string
	Units []unit.Path
	// Profile is the AWS profile the reads use, the plan's (spec 6.1.2);
	// the empty one keeps the credentials the environment holds.
	Profile config.ProfileName
	// Args are output's own arguments: the tiers' output_args (spec 2.3.9).
	Args []string
}

// ErrUnreadableOutputs is returned, wrapped, for output -json's JSON in a
// shape terrace doesn't know.
var ErrUnreadableOutputs error = unexpected("terragrunt output's JSON unreadable")

// Outputs are each of in's units' outputs, sorted by name, read one unit
// at a time, in in's order, under in's clean environment. Terragrunt passes
// output -json through raw, without its log's prefix, so a read of several
// units at once can't say which unit printed what: each unit is a call of
// its own. Its dependencies' outputs are unread, as for the tools' version
// check, so a unit reads whatever its dependencies' state. A unit whose
// read fails is an *Error in Terragrunt's and the tool's own words, of kind
// version where Terragrunt refuses the experiment it's read under, and the
// reads stop there.
func (c Client) Outputs(ctx context.Context, in OutputsInput) (map[unit.Path][]Output, error) {
	env := CleanEnvironment(c.Environ, in.Profile).Vars
	outputs := make(map[unit.Path][]Output, len(in.Units))
	for _, u := range in.Units {
		args := slices.Concat([]string{
			"run", "--no-filters-file", "--non-interactive", "--no-color", "--log-format", "json",
			"--working-dir", filepath.Join(in.Root, filepath.FromSlash(u.String())),
			"--experiment", "optional-dependency-outputs", "--no-dependency-outputs",
			"--", "output", "-json",
		}, in.Args)
		out, err := c.run(ctx, call{Dir: in.Root, Env: env, Args: args})
		if e, ok := errors.AsType[*Error](err); ok && e.class == nil {
			e.class = experimentRefused(e.Said)
		}
		if err != nil {
			return nil, fmt.Errorf("%s's outputs: %w", u, err)
		}
		if outputs[u], err = readOutputs(out); err != nil {
			return nil, fmt.Errorf("%s's outputs: %w", u, err)
		}
	}
	return outputs, nil
}

// readOutputs reads output -json's JSON, dropping every sensitive value as
// it reads. JSON's own error isn't kept: its words may quote the value.
func readOutputs(out []byte) ([]Output, error) {
	var wire map[string]struct {
		Sensitive bool           `json:"sensitive"`
		Value     jsontext.Value `json:"value"`
	}
	if json.Unmarshal(out, &wire) != nil || wire == nil {
		return nil, ErrUnreadableOutputs
	}
	outputs := make([]Output, 0, len(wire))
	for _, name := range slices.Sorted(maps.Keys(wire)) {
		o := Output{Name: name, Sensitive: wire[name].Sensitive}
		if !o.Sensitive {
			o.Value = wire[name].Value
		}
		outputs = append(outputs, o)
	}
	return outputs, nil
}
