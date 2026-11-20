package lists

import (
	"context"
	"fmt"
	"os"

	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
)

// Outputs reads each output of the units under in's folder (spec 3.1.7),
// once a plan's checks of them pass, in one Terragrunt call with the plan
// profile (6.1.2) and the tiers' output_args (2.3.9). It's a read, not a
// run: it gets no code and no record. Each unit's read says how it ended,
// Terragrunt's leaving it out with its reason, or its failure, among
// them: a unit whose read fails fails no other. A check that refuses the
// read is a *RefusedError.
func (l Lister) Outputs(ctx context.Context, in start.SurveyInput) ([]terragrunt.UnitOutputs, error) {
	r, err := l.Surveyor.Read(ctx, in)
	if err != nil {
		return nil, refused(err, r.Accounts)
	}
	dir, err := os.MkdirTemp("", "terrace-output-")
	if err != nil {
		return nil, fmt.Errorf("read the units' outputs: %w", &terragrunt.FolderError{Err: err})
	}
	defer func() { _ = os.RemoveAll(dir) }() // the read's report, read by then
	read := terragrunt.OutputsInput{RunInput: r.Input, Args: r.Policy.OutputArgs}
	read.Dir = dir
	return l.Terragrunt.Outputs(ctx, read)
}
