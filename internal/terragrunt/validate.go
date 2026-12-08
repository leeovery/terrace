package terragrunt

import (
	"context"
	"errors"
	"slices"
)

// Validate refuses units whose config Terragrunt can't read, before any of
// them runs: hcl validate parses and evaluates each one's config under
// in's environment, the plan's, as a plan of them would, fetching no
// dependency's outputs, and prints HCL's own diagnostics. A failure is an
// *Error saying them. It refuses no units, which hcl validate would take
// as all.
func (c Client) Validate(ctx context.Context, in RunInput) error {
	if len(in.Units) == 0 {
		return ErrNothingToRun
	}
	filters, err := runFilters(paths(in.Units))
	if err != nil {
		return err
	}
	out, err := c.run(ctx, call{Dir: in.Root, Env: CleanEnvironment(c.Environ, in.Profile).Vars, Args: slices.Concat(
		[]string{"hcl", "validate", "--no-filters-file", "--non-interactive", "--no-color", "--no-tips"}, filters)})
	if e, ok := errors.AsType[*Error](err); ok {
		// hcl validate writes the diagnostics to stdout, its count of them
		// to stderr.
		e.Said = withStdout(out, e.Said)
	}
	if err != nil {
		return &StepError{Step: StepValidate, Units: paths(in.Units), Err: err}
	}
	return nil
}
