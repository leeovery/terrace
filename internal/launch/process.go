package launch

import (
	"context"
	"fmt"
	"time"

	"github.com/leeovery/terrace/internal/engine"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/start"
	"github.com/leeovery/terrace/internal/unit"
)

// ProcessCommand is terrace's hidden command that runs a run in its own
// process, its Opening's arguments after it.
const ProcessCommand = "__run"

// LeaseFD is the file the run's process finds the run's lease on: the
// first after stderr.
const LeaseFD = 3

// Opening is what the run's process opens its run with: its code, and what
// opens the records it's kept in.
type Opening struct {
	Code seam.Code
	// Dir, Identity and LongestPlanExpiry open the run's records, as
	// record.Config holds them.
	Dir               string
	Identity          repo.Identity
	LongestPlanExpiry time.Duration
}

// openingOf is what s's process opens s's run with.
func openingOf(s start.Started) Opening {
	return Opening{
		Code:              s.Run.Code(),
		Dir:               s.Records.Dir,
		Identity:          s.Records.Identity,
		LongestPlanExpiry: s.Records.LongestPlanExpiry,
	}
}

// args are o as the process's arguments: its code, the state folder, the
// repo's identity, and the longest plan expiry.
func (o Opening) args() []string {
	return []string{string(o.Code), o.Dir, o.Identity.Origin, o.Identity.Sub.String(), o.LongestPlanExpiry.String()}
}

// ParseOpening reads an Opening from the arguments the run's process is
// started with, after ProcessCommand.
func ParseOpening(args []string) (Opening, error) {
	if len(args) != 5 {
		return Opening{}, fmt.Errorf("a run's process takes its code, state folder, origin, sub-path and longest plan expiry, not %d arguments", len(args))
	}
	code, err := seam.ParseCode(args[0])
	if err != nil {
		return Opening{}, err
	}
	sub, err := unit.ParsePath(args[3])
	if err != nil {
		return Opening{}, fmt.Errorf("the repo's sub-path: %w", err)
	}
	longest, err := time.ParseDuration(args[4])
	if err != nil {
		return Opening{}, fmt.Errorf("the longest plan expiry: %w", err)
	}
	return Opening{Code: code, Dir: args[1], Identity: repo.Identity{Origin: args[2], Sub: sub}, LongestPlanExpiry: longest}, nil
}

// Process runs a run in the process launched for it.
type Process struct {
	Engine engine.Engine
	// Host is this machine, as machine.This gives it, which the records
	// judge runs' liveness by.
	Host seam.Host
}

// Run takes up the run o opens, its lease handed to this process on the
// file lease, LeaseFD in a process Launch started, reads what it runs with,
// and has the engine take it to its close, returning once it has, as
// engine.Engine.Run does.
func (p Process) Run(ctx context.Context, o Opening, lease uintptr) error {
	store, err := record.Open(record.Config{Dir: o.Dir, Identity: o.Identity, Host: p.Host, LongestPlanExpiry: o.LongestPlanExpiry})
	if err != nil {
		return err
	}
	run, err := store.Adopt(o.Code, lease)
	if err != nil {
		return err
	}
	input, err := run.Input()
	if err != nil {
		return err
	}
	spec, err := decodeSpec(input)
	if err != nil {
		return fmt.Errorf("run %s: %w", o.Code, err)
	}
	return p.Engine.Run(ctx, run, spec)
}
