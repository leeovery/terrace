package lists

import (
	"context"
	"errors"
	"fmt"

	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/terragrunt"
)

// Outputs reads each output of the units under in's folder (spec 3.1.7),
// once a plan's checks of them pass, in one Terragrunt call with the plan
// profile (6.1.2) and the tiers' output_args (2.3.9). It's a read, not a
// run: it gets no code and no record. Each unit's read says how it ended,
// Terragrunt's leaving it out with its reason, or its failure, among
// them: a unit whose read fails fails no other. Terragrunt's output, which
// holds the outputs in clear, streams through a log in a folder of the
// read's own (record.Scratch), removed as soon as the read ends. A check
// that refuses the read is a *RefusedError, and a read that fails once the
// checks pass a *ReadError.
func (l Lister) Outputs(ctx context.Context, in start.SurveyInput) ([]terragrunt.UnitOutputs, error) {
	r, err := l.Surveyor.Read(ctx, in)
	if err != nil {
		return nil, refused(err, r.Accounts)
	}
	reads, err := l.read(ctx, r)
	if err != nil {
		return nil, &ReadError{Err: err}
	}
	return reads, nil
}

// read reads the outputs r says to, Terragrunt's output streaming through
// a log in a folder of the read's own, removed once the read ends.
func (l Lister) read(ctx context.Context, r start.Read) (_ []terragrunt.UnitOutputs, err error) {
	scratch, err := record.NewScratch(l.Records.Dir)
	if err != nil {
		return nil, fmt.Errorf("read the units' outputs: %w", err)
	}
	defer func() { err = errors.Join(err, scratch.Remove()) }()
	log, err := scratch.LogFile()
	if err != nil {
		return nil, fmt.Errorf("read the units' outputs: %w", err)
	}
	defer func() { _ = log.Close() }() // terrace writes nothing to it
	read := terragrunt.OutputsInput{RunInput: r.Input, Args: r.Policy.OutputArgs}
	read.Dir, read.LogFile = scratch.Dir(), log
	return l.Terragrunt.Outputs(ctx, read)
}
