package start

import (
	"context"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// SurveyInput is a folder of the estate to survey, as the commands that
// read the estate without starting a run give it: output, ls and accounts.
type SurveyInput struct {
	Cwd string
	// Target is the folder, a path read from Cwd as a run's target is; empty,
	// the repo's root.
	Target string
}

// Survey is the units under a folder, as a run's start finds them, and what
// of their repo it read.
type Survey struct {
	// Root is the repo's root, a physical path.
	Root     string
	Identity repo.Identity
	Config   *config.Config
	// Units are the units under the folder, as the first find of a run's
	// start lists them, a stack's generated units among them, in its order.
	Units []terragrunt.Unit
	// Accounts are the accounts the units expect, as a run's Accounts are.
	Accounts map[unit.Path]account.Account
}

// Paths are the survey's units' paths, in its order.
func (s Survey) Paths() []unit.Path { return paths(s.Units) }

// Survey makes a run's first checks of in's folder, refusing it as a start
// would at the first that fails: Terragrunt's own version, the root, the
// folder and the config, and the units under the folder with their
// accounts. It runs no unit, and asks the cloud nothing.
func (s Starter) Survey(ctx context.Context, in SurveyInput) (Survey, error) {
	if _, err := s.Terragrunt.TerragruntVersion(ctx, in.Cwd); err != nil {
		return Survey{}, err
	}
	target := in.Target
	if target == "" {
		target = "."
	}
	w, err := s.locate(ctx, Input{Cwd: in.Cwd, Target: target})
	if err != nil {
		return Survey{}, err
	}
	if in.Target == "" {
		w.target = unit.Root()
	}
	f, err := s.discover(ctx, w, seam.Flags{})
	if err != nil {
		return Survey{}, err
	}
	return Survey{Root: w.repo.Root, Identity: w.identity, Config: w.conf, Units: f.units, Accounts: f.accounts}, nil
}

// Read is a survey of the folder output reads, and the policy it reads
// with: the plan profile (spec 6.1.2) and the tiers' output_args (2.3.9).
type Read struct {
	Survey
	Policy config.Policy
}

// Read surveys in's folder for output, then checks what a plan of it would
// check before its units run, refusing it at the first that fails: the
// units' profiles, which may differ, the plan profile's login, and with
// the account guard set, that it reaches each account its units expect
// (spec 2.5.3, 2.5.5, 6.3.2).
func (s Starter) Read(ctx context.Context, in SurveyInput) (Read, error) {
	sv, err := s.Survey(ctx, in)
	if err != nil {
		return Read{}, err
	}
	f := found{units: sv.Units, accounts: sv.Accounts}
	policy, err := sv.Config.Policy(config.VerbOutput, f.policyUnits())
	if err != nil {
		return Read{}, err
	}
	phases := []phase{{name: config.PhasePlan, profile: policy.Profiles[config.PhasePlan]}}
	if err := s.ensureLogins(ctx, phases, f.accountsOf(sv.Units)); err != nil {
		return Read{}, err
	}
	return Read{Survey: sv, Policy: policy}, nil
}
