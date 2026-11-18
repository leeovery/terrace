// Package terragrunt runs the terragrunt binary: the one place its command
// line, its environment and its output are known. It checks the tools'
// versions, discovers a run's units, plans them with each unit's plan saved
// to a file, applies those plans or applies with no plan phase, and reads
// what Terragrunt reports: its JSON log as events naming their units, and
// its report as a result per unit.
//
// Terragrunt's version is checked before it runs anything else; each
// unit's OpenTofu or Terraform once discovery has found the units, by
// running each unit's version command alone, its dependencies' outputs
// unread, which rests on Terragrunt 1.1.6's optional-dependency-outputs
// experiment.
//
// Discovery is Terragrunt's own: its find lists the units, with the
// checkouts git knows of below the root, linked worktrees and submodules,
// left out by a negated filter each, and --affected read from git by
// --filter-affected's own filter, the changes between the repo's default
// branch and HEAD, the branch found as Terragrunt finds it. Its hcl
// validate then refuses a config it can't read before any unit runs, with
// HCL's own diagnostics, for some 100ms a discovery.
//
// Every run starts in the repo's root and names its units with a --filter
// each, so it runs exactly the units discovery found, and Terragrunt lays
// out the plans it saves by their paths from the root: with --out-dir, one
// file a unit, plans/<unit>/tfplan.tfplan, and with --json-out-dir its JSON
// beside it. Proven on Terragrunt 1.1.6, a run started elsewhere lays out a
// unit outside its folder by a path that climbs out of the plans' folder.
//
// Terragrunt 1.1.6 applies saved plans in dependency order whatever they
// hold, dependencies first, so a destroy never applies saved plans
// (decision 49): its plan, run with -destroy, is the summary a person
// approves, its JSON kept and its plan files gone, and once approved the
// destroy runs with no plan phase, dependents first.
//
// A unit's mock outputs are read from the warning Terragrunt logs as it
// returns them. A dependency set to skip_outputs logs the same warning, so
// it reads as a mock read too. A dependency whose
// mock_outputs_merge_strategy_with_state merges mock outputs into real
// ones logs nothing at all, so that read goes unseen.
//
// A run's environment is terrace's own, cleaned (spec 6.2):
//   - where the tier names a profile, the stray credential variables
//     (cloud.IsStrayCredentialVariable) go and AWS_PROFILE names it; where
//     it names none, they are the run's credentials and stay
//   - Terragrunt's variables, TG_ and TERRAGRUNT_, pass only where
//     passedTerragrunt names them, so none can change which units run or
//     how: filters, queue settings, out dirs, auto-approve and the like
//   - the variables that break parallel runs go: the provider cache's
//     TF_PLUGIN_CACHE_DIR and TF_PLUGIN_CACHE_MAY_BREAK_DEPENDENCY_LOCK_FILE,
//     and TF_DATA_DIR, which would put every unit's working data in one
//     folder
//   - the variables that change what OpenTofu or Terraform runs against or
//     with go: TF_WORKSPACE, TF_CLI_ARGS and every TF_CLI_ARGS_<command>,
//     TF_REATTACH_PROVIDERS and TF_CLI_CONFIG_FILE; and every TF_LOG
//     variable, whose debugging would read as the tool's diagnostics
//   - the variables that point git at another repo or give it config go,
//     since Terragrunt reads the repo's root and its changes through git
//   - the proxy and CA variables stay, as everything else does: providers'
//     own credentials, TF_VAR_ inputs, and what a config reads with get_env
package terragrunt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/runner"
)

// binary is the name terrace runs Terragrunt by, found on the PATH.
const binary = "terragrunt"

// ErrNotInstalled is returned, wrapped, when terragrunt isn't on the PATH.
var ErrNotInstalled = errors.New("terragrunt isn't on the PATH")

// ErrToolNotFound is returned, wrapped, when Terragrunt can't find the
// OpenTofu or Terraform it runs.
var ErrToolNotFound = errors.New("terragrunt can't find the OpenTofu or Terraform it runs")

// Runner runs a command, as runner.Exec does: whole, or streamed.
type Runner interface {
	Run(ctx context.Context, cmd runner.Command) (runner.Result, error)
	Stream(ctx context.Context, cmd runner.Command, out runner.Output) (runner.Ending, error)
}

// Git asks git about a repo, as git.Client does: the checkouts it holds,
// its work trees and its submodules, by their absolute paths, and its
// default branch.
type Git interface {
	WorkTrees(ctx context.Context, dir string) ([]string, error)
	Submodules(ctx context.Context, dir string) ([]string, error)
	DefaultBranch(ctx context.Context, dir string) (string, error)
}

// Client runs Terragrunt through Runner.
type Client struct {
	Runner Runner
	// Environ is terrace's own environment, as os.Environ gives it, which
	// each run's environment is cleaned from.
	Environ []string
	// Git names the checkouts below a repo's root that discovery leaves
	// out, and the branch --affected compares the current one with.
	Git Git
}

// Error is a Terragrunt call that failed: where it ran, what it said, and
// the run's error.
type Error struct {
	Dir  string
	Args []string
	// Said is what Terragrunt wrote of its failure: its stderr, or the
	// messages of a streamed run's error lines.
	Said  string
	Err   error
	class error
}

// Error names the call, the folder it ran in, and what Terragrunt said.
func (e *Error) Error() string {
	said := strings.TrimSpace(e.Said)
	if said == "" {
		said = e.Err.Error()
	}
	return fmt.Sprintf("terragrunt %s in %s: %s", strings.Join(e.Args, " "), e.Dir, said)
}

// Unwrap gives the class what Terragrunt said was read as, where there is
// one, and the run's own error.
func (e *Error) Unwrap() []error {
	if e.class == nil {
		return []error{e.Err}
	}
	return []error{e.class, e.Err}
}

// Kind is errkind.KindVersion where Terragrunt, or the tool it runs, isn't
// there; else errkind.KindConfig, since what Terragrunt fails on, as a find
// or a stack's generation that fails, is the estate's config.
func (e *Error) Kind() errkind.Kind {
	if errors.Is(e.class, ErrNotInstalled) || errors.Is(e.class, ErrToolNotFound) {
		return errkind.KindVersion
	}
	return errkind.KindConfig
}

// unexpected is a sentinel of Terragrunt's saying what terrace doesn't
// know: output in a shape it can't read, or a run that leaves out a unit.
// It's of errkind.KindVersion, since a Terragrunt other than the one
// terrace is built against wrote it.
type unexpected string

func (e unexpected) Error() string { return string(e) }

// Kind is errkind.KindVersion.
func (e unexpected) Kind() errkind.Kind { return errkind.KindVersion }

// call is one whole Terragrunt call, in dir, with env.
type call struct {
	Dir  string
	Env  []string
	Args []string
}

// run is every whole Terragrunt call: it returns stdout, and the failure
// read where it fails.
func (c Client) run(ctx context.Context, in call) ([]byte, error) {
	res, err := c.Runner.Run(ctx, runner.Command{Dir: in.Dir, Env: in.Env, Name: binary, Args: in.Args})
	if err != nil {
		return res.Stdout, failed(in, res.Stderr, err)
	}
	return res.Stdout, nil
}

// failed reads what Terragrunt said into the class a caller branches on.
func failed(in call, stderr []byte, err error) *Error {
	e := &Error{Dir: in.Dir, Args: in.Args, Said: string(stderr), Err: err}
	switch {
	case errors.Is(err, runner.ErrNotFound):
		e.class = ErrNotInstalled
	case bytes.Contains(stderr, []byte("executable file not found")):
		e.class = ErrToolNotFound
	}
	return e
}
