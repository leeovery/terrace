// Package terragrunt runs the terragrunt binary: the one place its command
// line, its environment and its output are known. It checks the tools'
// versions, discovers a run's units, plans them with each unit's plan saved
// to a file, applies those plans or applies with no plan phase, and reads
// what Terragrunt reports: its JSON log as events naming their units, and
// its report as a result per unit.
//
// Every run starts in the repo's root and names its units with a --filter
// each, so it runs exactly the units discovery found, and Terragrunt lays
// out the plans it saves by their paths from the root: with --out-dir, one
// file a unit, plans/<unit>/tfplan.tfplan, and with --json-out-dir its JSON
// beside it. Proven on Terragrunt 1.1.6, a run started elsewhere lays out a
// unit outside its folder by a path that climbs out of the plans' folder.
//
// Terragrunt 1.1.6 applies saved plans in dependency order whatever they
// hold, dependencies first, so a saved destroy plan across dependent units
// is applied in the opposite order to a destroy's.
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
//     with go: TF_WORKSPACE, TF_CLI_ARGS and every TF_CLI_ARGS_<command>
//   - the variables that point git at another repo go, since Terragrunt
//     reads the repo's root and its changes through git
//   - the proxy and CA variables stay, as everything else does: providers'
//     own credentials, TF_VAR_ inputs, and what a config reads with get_env
package terragrunt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/unit"
)

// binary is the name terrace runs Terragrunt by, found on the PATH.
const binary = "terragrunt"

// ErrNotInstalled is returned, wrapped, when terragrunt isn't on the PATH.
var ErrNotInstalled = errors.New("terragrunt isn't on the PATH")

// ErrToolNotFound is returned, wrapped, when Terragrunt can't find the
// OpenTofu or Terraform it runs.
var ErrToolNotFound = errors.New("terragrunt can't find the OpenTofu or Terraform it runs")

// Terragrunt is the narrow interface the engine drives Terragrunt through
// (spec 2.6.6): the tools' versions, the units a run takes, a plan, and an
// apply, each run's results in its Outcome. Client is the real one, and
// terragrunttest's Fake the one the engine's tests drive.
type Terragrunt interface {
	Versions(ctx context.Context, dir string) (Versions, error)
	Discover(ctx context.Context, in DiscoverInput) (Discovery, error)
	Plan(ctx context.Context, in PlanInput) (Outcome, error)
	Apply(ctx context.Context, in ApplyInput) (Outcome, error)
}

var _ Terragrunt = Client{}

// Runner runs a command, as runner.Exec does: whole, or streamed.
type Runner interface {
	Run(ctx context.Context, cmd runner.Command) (runner.Result, error)
	Stream(ctx context.Context, cmd runner.Command, out runner.Output) (runner.Ending, error)
}

// Boundaries places a unit's folder in a repo, refusing one across the
// repo's boundaries, as repo.Finder does a target.
type Boundaries interface {
	Target(ctx context.Context, r repo.Repo, in repo.TargetInput) (unit.Path, error)
}

// Client runs Terragrunt through Runner.
type Client struct {
	Runner Runner
	// Environ is terrace's own environment, as os.Environ gives it, which
	// each run's environment is cleaned from.
	Environ []string
	// Boundaries refuses a unit across the repo's boundaries.
	Boundaries Boundaries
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

// call is one whole Terragrunt call, in dir, with env.
type call struct {
	Dir  string
	Env  []string
	Args []string
}

// run is every whole Terragrunt call: it returns stdout, or the failure
// read.
func (c Client) run(ctx context.Context, in call) ([]byte, error) {
	res, err := c.Runner.Run(ctx, runner.Command{Dir: in.Dir, Env: in.Env, Name: binary, Args: in.Args})
	if err != nil {
		return nil, failed(in, res.Stderr, err)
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
