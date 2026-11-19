// Package runs reads and acts on a repo's kept runs, for the commands that
// take a run's code: it opens the records of the repo a folder is in, waits
// on a run (spec 9.2), cancels one and waits for its close (4.8.2), lists a
// day's runs (3.1.12), and finds a unit's changes or one resource in full
// in a run's record (7.6). The record settles what it reads: a run whose
// process has gone is closed as failed (4.6.6), and a question past its
// plan's expiry has expired (4.4.4), whoever looks first.
package runs

import (
	"context"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
)

// Opener opens the run records of the repo a folder is in.
type Opener struct {
	Finder repo.Finder
	// Records says where runs are recorded, and on what machine. Store fills
	// in what the repo gives: its Identity and its config's
	// LongestPlanExpiry.
	Records record.Config
}

// Store opens the run records of the repo cwd is in, refusing a folder in
// no repo with a *repo.NoRepoError and a terrace.hcl it can't read with a
// *hcldiag.Error.
func (o Opener) Store(ctx context.Context, cwd string) (*record.Store, error) {
	r, err := o.Finder.Find(ctx, cwd)
	if err != nil {
		return nil, err
	}
	conf, err := config.LoadOrZero(r.Config)
	if err != nil {
		return nil, err
	}
	id, err := o.Finder.Identity(ctx, r)
	if err != nil {
		return nil, err
	}
	cfg := o.Records
	cfg.Identity, cfg.LongestPlanExpiry = id, conf.LongestPlanExpiry()
	return record.Open(cfg)
}

// Run opens the kept run with code in the repo cwd is in: a
// *record.NotFoundError where no kept run has it.
func (o Opener) Run(ctx context.Context, cwd string, code seam.Code) (*record.Run, error) {
	s, err := o.Store(ctx, cwd)
	if err != nil {
		return nil, err
	}
	return s.Run(code)
}
