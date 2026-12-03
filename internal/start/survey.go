package start

import (
	"context"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// SurveyInput is a folder of the estate to read, as the commands that read
// the estate without starting a run give it: output, ls and accounts.
type SurveyInput struct {
	Cwd string
	// Target is the folder, a path read from Cwd as a run's target is.
	// Empty, it's ErrNoTarget, but where Whole is set.
	Target string
	// Whole reads the whole repo, from its root, as accounts does, and is
	// for a survey alone: Target is unread.
	Whole bool
	// Tell is told each part of the checks as it starts and lands, as a
	// start's Tell is; nil tells nothing.
	Tell progress.Tell
}

func (in SurveyInput) input(verb config.Verb) Input {
	return Input{Verb: verb, Cwd: in.Cwd, Target: in.Target, Tell: in.Tell}
}

// Survey is the units under a folder, as a run's start finds them, and what
// of their repo it read.
type Survey struct {
	// Root is the repo's root, a physical path.
	Root     string
	Identity repo.Identity
	Config   *config.Config
	// Target is the folder surveyed, as a path from the root, as a run's
	// target is found.
	Target unit.Path
	// Units are the units under the folder, as the first find of a run's
	// start lists them, a stack's generated units among them, in its order.
	Units []terragrunt.Unit
	// Accounts are the accounts the units expect, as a run's Accounts are.
	Accounts map[unit.Path]account.Account
}

// Paths are the survey's units' paths, in its order.
func (s Survey) Paths() []unit.Path { return paths(s.Units) }

// Survey makes a start's first checks of in's folder, as Start makes them
// and refusing it as Start would: Terragrunt's own version, the root, the
// folder and the config, and the units under the folder with their
// accounts. It evaluates none of the estate's config, and asks the cloud
// nothing.
func (s Starter) Survey(ctx context.Context, in SurveyInput) (Survey, error) {
	i := in.input("")
	i.whole = in.Whole
	sv, err := s.survey(ctx, i)
	if err != nil {
		return Survey{}, err
	}
	w := sv.where
	return Survey{Root: w.repo.Root, Identity: w.identity, Config: w.conf, Target: w.target, Units: sv.found.units, Accounts: sv.found.accounts}, nil
}

// Read is what output reads a folder with, once a plan's checks of it pass.
type Read struct {
	// Input is what the read runs with: the units under the folder in run
	// order, with their dependencies, as the plan profile's environment
	// finds them, and the plan profile (spec 6.1.2).
	Input terragrunt.RunInput
	// Policy is the read's, its output_args (2.3.9) among it.
	Policy config.Policy
	// Accounts are the accounts the units expect, as a run's Accounts are.
	Accounts map[unit.Path]account.Account
	// Identity is the repo's, and Target the folder read, as a path from
	// the root, as a run's target is found.
	Identity repo.Identity
	Target   unit.Path
}

// Read makes, for output, every check a plan of in's folder makes before
// it plans, as Start makes them, refusing it as Start would: its units
// share one plan profile, as one Terragrunt call's do (2.4.5). It starts no
// run, and keeps no record. Refused once its units are found, it gives
// their Accounts beside the refusal.
func (s Starter) Read(ctx context.Context, in SurveyInput) (Read, error) {
	p, err := s.preflight(ctx, in.input(config.VerbOutput))
	if err != nil {
		return Read{Accounts: p.found.accounts}, err
	}
	return Read{Input: p.input, Policy: p.tiers.policy, Accounts: p.found.accounts, Identity: p.where.identity, Target: p.where.target}, nil
}
