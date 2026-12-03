package lists

import (
	"context"
	"errors"
	"fmt"

	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/runner"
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
// read's own (record.Scratch), the log's name gone as soon as Terragrunt
// holds it open, and the folder as soon as the read ends. A check that
// refuses the read is a *RefusedError, a state folder it can't make its
// folder in record's error, as for a start, and Terragrunt failing the
// read a *ReadError.
func (l Lister) Outputs(ctx context.Context, in start.SurveyInput) (_ Listing[terragrunt.UnitOutputs], err error) {
	r, err := l.Surveyor.Read(ctx, in)
	if err != nil {
		return Listing[terragrunt.UnitOutputs]{}, refused(err, r.Accounts)
	}
	scratch, err := record.NewScratch(l.Records.Dir)
	if err != nil {
		return Listing[terragrunt.UnitOutputs]{}, fmt.Errorf("read the units' outputs: %w", err)
	}
	defer func() { err = errors.Join(err, scratch.Remove()) }()
	log, err := scratch.LogFile()
	if err != nil {
		return Listing[terragrunt.UnitOutputs]{}, fmt.Errorf("read the units' outputs: %w", err)
	}
	defer func() { _ = log.Close() }() // terrace writes nothing to it
	read := terragrunt.OutputsInput{RunInput: r.Input, Args: r.Policy.OutputArgs}
	read.Dir, read.LogFile = scratch.Dir(), log
	read.OnStart = func(runner.Started) {
		_ = scratch.ForgetLog() // where it can't, Remove takes it as the read ends, or the next read's sweep
	}
	reads, err := l.readOutputs(ctx, in.Tell, read)
	if err != nil {
		return Listing[terragrunt.UnitOutputs]{}, &ReadError{Err: err}
	}
	return Listing[terragrunt.UnitOutputs]{Target: r.Target, RootName: r.Identity.Name(), Units: reads}, nil
}

// readOutputs reads the outputs of in's units in one Terragrunt call, told
// as PartOutputs, counting the units.
func (l Lister) readOutputs(ctx context.Context, tell progress.Tell, in terragrunt.OutputsInput) ([]terragrunt.UnitOutputs, error) {
	defer tell.Start(PartOutputs, len(in.Units))()
	return l.Terragrunt.Outputs(ctx, in)
}
