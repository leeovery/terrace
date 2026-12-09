// Package start starts a run: from the command's verb, target and flags to
// a run with its code and record, ready for its process to be detached,
// refusing it at the first pre-flight check that fails (spec 4.1, as
// decision 55 orders it). A refused run gets no code and no record.
//
// Every fact is asked of the tool or package that owns it: Terragrunt's
// version, the units and their dependencies, their config and their tools'
// versions of Terragrunt; the root and target of repo; the tiers and
// profiles of config; each unit's account of account; whose credentials
// a profile holds of the cloud; and overlap, code and record of record.
//
// For the commands that read the estate without starting a run, Survey
// makes a start's first checks, for ls and accounts, and Read every check a
// plan makes before it plans, for output: each through the code Start runs
// them by, so a check Start gains reaches them.
package start

import (
	"context"
	"fmt"
	"os"
	"slices"

	"github.com/leeovery/terrace/internal/account"
	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/progress"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// Terragrunt is what a start asks of Terragrunt, as terragrunt.Client
// answers it.
type Terragrunt interface {
	TerragruntVersion(ctx context.Context, dir string) (terragrunt.Version, error)
	Discover(ctx context.Context, in terragrunt.DiscoverInput) (terragrunt.Discovery, error)
	Validate(ctx context.Context, in terragrunt.RunInput) error
	ToolVersions(ctx context.Context, in terragrunt.RunInput) (map[unit.Path]terragrunt.ToolVersion, error)
	Rediscover(ctx context.Context, in terragrunt.RediscoverInput) ([]terragrunt.Unit, error)
}

// Cloud is what a start asks of the cloud: whose credentials the run holds.
type Cloud interface {
	Identity(ctx context.Context, c cloud.Credentials) (cloud.Identity, error)
}

// Starter starts runs.
type Starter struct {
	Finder     repo.Finder
	Terragrunt Terragrunt
	Cloud      Cloud
	// Environ is terrace's own environment, as the Terragrunt client's
	// Environ is, which each run's is cleaned from.
	Environ []string
	// Records says where and how runs are recorded. Start fills in what the
	// repo gives: its Identity and its config's LongestPlanExpiry.
	Records record.Config
	// Input encodes what the run's process runs with, from the run as its
	// checks leave it, its Run and Lease yet to come: the record keeps it
	// from the run's first event, so no reader sees the run without it
	// (spec 4.1.9). Nil keeps none.
	Input func(ctx context.Context, s Started) ([]byte, error)
}

// Input is a run as its command gives it.
type Input struct {
	Verb config.Verb
	// Target is the target as given: a path read from Cwd, an absolute
	// path, as any path is. Empty, it's ErrNoTarget.
	Target string
	Cwd    string
	Flags  seam.Flags
	// By is who starts the run, as the caller tells it (spec 4.1.7).
	By seam.By
	// Tell is told each part of the checks as it starts and lands (Parts);
	// nil tells nothing.
	Tell progress.Tell
	// whole is a survey of the whole repo, from its root, whatever Target
	// says (SurveyInput.Whole).
	whole bool
}

// Started is a run started, and what its process needs to run it.
type Started struct {
	Run *record.Run
	// Lease is the run's, held, for its process to take up.
	Lease *record.Lease
	// Root is the repo's root, a physical path.
	Root string
	// Records are the run's records as Start opened them, the repo's
	// Identity and LongestPlanExpiry filled in: what opens them again.
	Records record.Config
	// Units are the run's units in run order, with their dependencies, as
	// Terragrunt found them under the run's own environment.
	Units []terragrunt.Unit
	// Removed are the units --affected found removed on the branch, which
	// nothing runs (spec 4.1.12).
	Removed []unit.Path
	// Accounts are the accounts the units expect, as account.Find gives
	// them: a unit with no guard file above it has none, nor has any unit
	// without the account guard (spec 2.5.4).
	Accounts map[unit.Path]account.Account
	// Policy is what the run of its verb needs: its level, expiry, plan
	// arguments and a profile per phase.
	Policy config.Policy
	// Offer is what a plan's offer needs, the apply's policy over the same
	// units (spec 4.7.3), zero for an apply or a destroy. A plan runs
	// whatever the apply's tiers say (spec 2.3.8, 2.5.5); OfferRefused is
	// why its offer can't be taken where the apply would be refused, and
	// Offer is then the zero Policy, which reads as refused.
	Offer        config.Policy
	OfferRefused error
	Parallelism  int
	// SourceMap is the mapping --local takes modules by, nil without it.
	SourceMap   map[string]string
	DataHolding []string
}

// ErrNotARun is returned, wrapped, for a verb that starts no run: output,
// or one terrace doesn't know.
var ErrNotARun error = notARunError{}

type notARunError struct{}

func (notARunError) Error() string { return "not a verb that starts a run" }

// Kind is errkind.KindUsage.
func (notARunError) Kind() errkind.Kind { return errkind.KindUsage }

// ErrNoTarget is returned for a run or a read given an empty target: the
// repo's root is named by a path, as any folder is, never by nothing.
var ErrNoTarget error = noTargetError{}

type noTargetError struct{}

func (noTargetError) Error() string { return "an empty target" }

// Kind is errkind.KindUsage.
func (noTargetError) Kind() errkind.Kind { return errkind.KindUsage }

// Start starts in's run, checking in this order and refusing it at the
// first check that fails, before anything later runs: Terragrunt's own
// version; the root, the target and the config; the units under the
// target; the tiers and the plan arguments they give; the logins of the
// profiles the run uses and the account guard, which ask the cloud alone;
// under the plan profile's clean environment, the units' config, their
// tools' versions and the units found again; and overlapping runs, as the
// run is given its code and record.
//
// A refusal is the error of the package that owns its check, each knowing
// its kind: a *terragrunt.VersionError; repo's and config's; a
// *terragrunt.NoUnitsError; a *config.NeverError, *config.NoAccountError or
// *config.ProfilesError; a *terragrunt.PlanArgsError or
// *terragrunt.NarrowedDestroyError; a *cloud.SignedOutError or
// *cloud.AccountMismatchError; a *terragrunt.Error or
// *terragrunt.ChangedUnitsError; or a *record.OverlapError. Where Input
// fails, its error is the run's, and the run gets no code.
func (s Starter) Start(ctx context.Context, in Input) (Started, error) {
	if err := ensureRun(in.Verb); err != nil {
		return Started{}, err
	}
	p, err := s.preflight(ctx, in)
	if err != nil {
		return Started{}, err
	}
	w := p.where
	started := Started{
		Root:         w.repo.Root,
		Records:      s.records(w),
		Units:        p.input.Units,
		Removed:      p.found.removed,
		Accounts:     p.found.accounts,
		Policy:       p.tiers.policy,
		Offer:        p.tiers.offer,
		OfferRefused: p.tiers.offerRefused,
		Parallelism:  p.input.Parallelism,
		SourceMap:    p.input.SourceMap,
		DataHolding:  w.conf.DataHolding(),
	}
	input, err := s.input(ctx, started)
	if err != nil {
		return Started{}, err
	}
	started.Run, started.Lease, err = recordRun(ctx, started.Records, startedEvent(w, in, p.tiers, p.input.Units),
		s.facts(w, p.version, p.tools, p.phases, p.logins), input)
	if err != nil {
		return Started{}, err
	}
	return started, nil
}

// surveyed is what a start's first checks found: Terragrunt's own version,
// where the run is, and the units its first find gives.
type surveyed struct {
	version terragrunt.Version
	where   where
	found   found
}

// survey makes a start's first checks of in, in order, refusing it at the
// first that fails: a target given; Terragrunt's own version; the root,
// the target and the config; and the units under the target, with their
// accounts.
func (s Starter) survey(ctx context.Context, in Input) (surveyed, error) {
	if in.Target == "" && !in.whole {
		return surveyed{}, ErrNoTarget
	}
	version, err := s.version(ctx, in)
	if err != nil {
		return surveyed{}, err
	}
	w, found, err := s.units(ctx, in)
	if err != nil {
		return surveyed{}, err
	}
	return surveyed{version: version, where: w, found: found}, nil
}

// version is Terragrunt's own version, told as PartTerragrunt.
func (s Starter) version(ctx context.Context, in Input) (terragrunt.Version, error) {
	defer in.Tell.Start(PartTerragrunt, 0)()
	return s.Terragrunt.TerragruntVersion(ctx, in.Cwd)
}

// units is where in's run is and the units under its target, told as
// PartUnits.
func (s Starter) units(ctx context.Context, in Input) (where, found, error) {
	defer in.Tell.Start(PartUnits, 0)()
	w, err := s.locate(ctx, in)
	if err != nil {
		return where{}, found{}, err
	}
	f, err := s.discover(ctx, w, in.Flags)
	return w, f, err
}

// preflighted is a run of in's verb whose checks before any plan passed:
// its tiers settled, its phases, what its login check found, and what the
// run runs with, the units its own environment found among it, each with
// the tool it runs.
type preflighted struct {
	surveyed
	tiers  tiers
	phases []phase
	logins loginCheck
	input  terragrunt.RunInput
	tools  map[unit.Path]terragrunt.ToolVersion
}

// preflight makes every check before a run of in's verb plans, as Start
// orders them, refusing it at the first that fails: the survey; the tiers
// and the plan arguments they give; the logins of the profiles the run
// uses and the account guard; and under the plan profile's clean
// environment, the units' config, their tools' versions and the units
// found again (4.1.10). Refused once the survey passed, it's what the
// survey found beside the refusal.
func (s Starter) preflight(ctx context.Context, in Input) (preflighted, error) {
	sv, err := s.survey(ctx, in)
	if err != nil {
		return preflighted{}, err
	}
	w, found := sv.where, sv.found
	t, err := settle(w.conf, in.Verb, found.policyUnits())
	if err != nil {
		return preflighted{surveyed: sv}, err
	}
	phases := phasesOf(in.Verb, t.policy)
	logins, err := s.ensureLogins(ctx, in.Tell, phases, w.conf.Guard(), found.accountsOf(found.units))
	if err != nil {
		return preflighted{surveyed: sv}, err
	}
	input := runInput(w, found.units, t.policy.Profiles[config.PhasePlan], in.Flags)
	checked, err := s.check(ctx, in.Tell, input, w.discoverInput(in.Flags))
	if err != nil {
		return preflighted{surveyed: sv}, err
	}
	input.Units = checked.units
	return preflighted{surveyed: sv, tiers: t, phases: phases, logins: logins, input: input, tools: checked.tools}, nil
}

// input is what the run's process runs with, encoded, nil where the
// Starter encodes none.
func (s Starter) input(ctx context.Context, started Started) ([]byte, error) {
	if s.Input == nil {
		return nil, nil
	}
	input, err := s.Input(ctx, started)
	if err != nil {
		return nil, fmt.Errorf("encode the run's input: %w", err)
	}
	return input, nil
}

func ensureRun(v config.Verb) error {
	if !slices.Contains([]config.Verb{config.VerbPlan, config.VerbApply, config.VerbDestroy}, v) {
		return fmt.Errorf("%q: %w", v, ErrNotARun)
	}
	return nil
}

// where is the repo a run is in, and what of it a start reads.
type where struct {
	repo     repo.Repo
	identity repo.Identity
	conf     *config.Config
	target   unit.Path
}

func (w where) discoverInput(flags seam.Flags) terragrunt.DiscoverInput {
	return terragrunt.DiscoverInput{
		Repo:   w.repo,
		Target: w.target,
		Flags:  terragrunt.Flags{WithDeps: flags.WithDeps, Affected: flags.Affected},
	}
}

// locate finds in's repo, its identity and config, and in's target in it.
func (s Starter) locate(ctx context.Context, in Input) (where, error) {
	r, err := s.Finder.Find(ctx, in.Cwd)
	if err != nil {
		return where{}, err
	}
	conf, err := config.LoadOrZero(r.Config)
	if err != nil {
		return where{}, err
	}
	target := unit.Root()
	if !in.whole {
		if target, err = s.Finder.Target(ctx, r, repo.TargetInput{Cwd: in.Cwd, Target: in.Target}); err != nil {
			return where{}, err
		}
	}
	id, err := s.Finder.Identity(ctx, r)
	if err != nil {
		return where{}, err
	}
	return where{repo: r, identity: id, conf: conf, target: target}, nil
}

// found are the units a first find gives, each one's account, and those
// --affected found removed.
type found struct {
	units    []terragrunt.Unit
	accounts map[unit.Path]account.Account
	removed  []unit.Path
}

// policyUnits are the units as policy sees them, every one of them, any
// its exclude block leaves out included (decision 50).
func (f found) policyUnits() []config.Unit {
	units := make([]config.Unit, len(f.units))
	for i, u := range f.units {
		units[i] = config.Unit{Path: u.Path, Account: f.accounts[u.Path].Name}
	}
	return units
}

// accountsOf are the accounts units reach, each with the first of units in
// it, in the order units come.
func (f found) accountsOf(units []terragrunt.Unit) []reached {
	var out []reached
	seen := map[unit.Path]bool{}
	for _, u := range units {
		a, ok := f.accounts[u.Path]
		if !ok || seen[a.Dir] {
			continue
		}
		seen[a.Dir] = true
		out = append(out, reached{account: a, unit: u.Path})
	}
	return out
}

// discover finds the units under w's target, and each one's account.
func (s Starter) discover(ctx context.Context, w where, flags seam.Flags) (found, error) {
	d, err := s.Terragrunt.Discover(ctx, w.discoverInput(flags))
	if err != nil {
		return found{}, err
	}
	root, err := os.OpenRoot(w.repo.Root)
	if err != nil {
		return found{}, fmt.Errorf("couldn't read the account files: %w", err)
	}
	defer func() { _ = root.Close() }() // read only
	accounts, err := account.Find(account.Input{
		Root:     root,
		RootName: account.Name(w.identity.Name()),
		Guard:    w.conf.Guard(),
		Units:    paths(d.Units),
	})
	if err != nil {
		return found{}, err
	}
	return found{units: d.Units, accounts: accounts, removed: d.Removed}, nil
}

// runInput is what the checks before any plan run with: the first find's
// units under the plan's profile.
func runInput(w where, units []terragrunt.Unit, profile config.ProfileName, flags seam.Flags) terragrunt.RunInput {
	in := terragrunt.RunInput{Root: w.repo.Root, Units: units, Profile: profile, Parallelism: w.conf.Parallelism()}
	if flags.Local {
		in.SourceMap = w.conf.SourceMap()
	}
	return in
}

// checked are the run's units, as its own environment finds them, and the
// tool each runs.
type checked struct {
	units []terragrunt.Unit
	tools map[unit.Path]terragrunt.ToolVersion
}

// check runs, under the plan profile's clean environment and before any
// plan, Terragrunt's validation of the units' config, their tools' version
// check, and the units' find again, whose units and dependencies are the
// run's (decision 55), told as PartConfig.
func (s Starter) check(ctx context.Context, tell progress.Tell, in terragrunt.RunInput, discover terragrunt.DiscoverInput) (checked, error) {
	defer tell.Start(PartConfig, 0)()
	if err := s.Terragrunt.Validate(ctx, in); err != nil {
		return checked{}, err
	}
	dir, err := os.MkdirTemp("", "terrace-start-")
	if err != nil {
		return checked{}, fmt.Errorf("couldn't check the units' tools: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }() // the version check's report, read by then
	in.Dir = dir
	tools, err := s.Terragrunt.ToolVersions(ctx, in)
	if err != nil {
		return checked{}, err
	}
	units, err := s.Terragrunt.Rediscover(ctx, terragrunt.RediscoverInput{DiscoverInput: discover, Profile: in.Profile, Found: paths(in.Units)})
	if err != nil {
		return checked{}, err
	}
	return checked{units: units, tools: tools}, nil
}

// records are the repo's run records: the Starter's, with what w gives.
func (s Starter) records(w where) record.Config {
	return s.Records.For(w.identity, w.conf)
}

// recordRun opens the run records cfg says and starts the run in them,
// refused where another run is in its way.
func recordRun(ctx context.Context, cfg record.Config, started seam.RunStarted, facts record.Facts, input []byte) (*record.Run, *record.Lease, error) {
	store, err := record.Open(cfg)
	if err != nil {
		return nil, nil, err
	}
	return store.Start(ctx, started, facts, input)
}

func paths(units []terragrunt.Unit) []unit.Path {
	out := make([]unit.Path, len(units))
	for i, u := range units {
		out[i] = u.Path
	}
	return out
}
