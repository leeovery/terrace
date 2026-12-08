// Package terragrunt runs the terragrunt binary: the one place its command
// line, its environment and its output are known. It checks the tools'
// versions, discovers a run's units, validates their config, plans them
// with each unit's plan saved to a file, applies those plans or applies
// with no plan phase, reads the units' outputs, and reads what Terragrunt
// reports: its JSON log as events naming their units, and its report as a
// result per unit.
//
// Outputs are one run of output over the units, which Terragrunt orders
// and leaves units out of as it does any run. -json reaches the tool
// through TF_CLI_ARGS_output, set by terrace for its own call alone, which
// the clean environment takes out of the user's: so given, the tool's JSON
// comes through the log in lines naming its unit, where given among the
// arguments, Terragrunt passes it through raw, naming none. Terragrunt
// logs a tool's output in messages of at most 32 KiB, cut anywhere, so a
// unit's JSON is joined from them as written; a character cut between two
// comes through as U+FFFD at each side, its bytes gone, so a unit whose
// output holds one at a cut reads none (ErrCutOutputs). It holds secrets
// in clear, so it reaches no event, and streams through a file as a plan's
// output does, where a pipe would splice the log's lines with a hook's
// writes. Raw output that ends without a newline, as a hook's printf, has
// the log's next line glued on, which is parted from it where it begins.
//
// Terragrunt's version is checked before it runs anything else. find, as
// it reads the units' dependencies, evaluates their config, which may read
// credentials or run commands. Discovery runs it under no profile of the
// run's, and the run's tiers are settled on the units it finds;
// Rediscover runs it again under the run's own environment, as a plan
// does, its units and their dependencies the run's, and refuses units
// other than those the tiers were settled on. So do hcl validate, which
// refuses a config Terragrunt can't read before any unit runs, with HCL's
// own diagnostics, and the check of each unit's OpenTofu or Terraform, by
// running each unit's version command alone, its dependencies' outputs
// unread, which rests on Terragrunt 1.1.6's optional-dependency-outputs
// experiment, its report saying which units it excluded.
//
// Discovery is Terragrunt's own: its find lists the units, with the
// checkouts git knows of within the target's reach left out by a negated
// filter each: linked work trees, the repos git's index records, and the
// folders git lists untracked that hold a .git, as a clone of the estate
// inside itself, each spelled as the disk holds it. git lists a repo
// untracked however deep in untracked folders, but a folder wholly
// ignored as one, without looking inside it, so git places each unit find
// lists inside such a folder, and one in another work tree is left out:
// no filter names an ignored folder. --affected is read from git by
// --filter-affected's own filter, the changes between the repo's default
// branch and HEAD, the branch found as Terragrunt finds it. A second
// find, of the units --affected found, in the work tree, tells those
// there from those removed on the branch.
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
// approves, its JSON kept and its plan files gone, and once approved
// Terragrunt's destroy runs with no plan phase, dependents first. A plan's
// folder holds the plans of the units it reviewed and no others, and an
// apply or a destroy from it refuses a unit with none there: Terragrunt
// would run one an exclude block leaves out of plans alone, or one whose
// plan failed.
//
// A plan, an apply or a read of outputs has Terragrunt write its output to
// a log, a file read as it grows, never a pipe: should terrace die, a pipe would
// end Terragrunt at its next line, and OpenTofu, whose output goes through
// Terragrunt, at its own, mid-apply, its state's lock held. A file never
// loses its reader, so both run on whatever happens to terrace. The checks
// before a run, which print no unit's output, read Terragrunt through
// pipes.
//
// A run's reading of its units follows how it ended. One that ended
// cleanly, Terragrunt exiting by itself with a report and nothing left
// running, reads a unit its report leaves out as not run. Terragrunt exits
// with the status of the child that failed, a hook's or OpenTofu's, so any
// exit status is its own; a signal ends it, or it crashes, as Go's words
// where it wrote no report, or Terragrunt's banner for a crash it
// recovered, say. A run that didn't end cleanly may have run such a unit,
// which reads unknown, as does every unit of a run whose report is
// missing or can't be read.
//
// A run is interrupted where the runner signalled Terragrunt. Terragrunt
// waits for OpenTofu, forwarding the interrupt to its child after 15
// seconds, then reports a unit still running failed, or in a down run an
// early exit, often saying nothing of it. So in an interrupted run a unit
// that didn't succeed failed only where its words give a reason before
// any says the interrupt reached it: OpenTofu's stderr, Terragrunt's
// error lines about it, its row's cause, but for a child's failure, whose
// words the log holds, and the entries of Terragrunt's failure of the run
// that name a unit it misnames. Terragrunt logs a failure before what
// follows from it, so words after the interrupt are what it stopped. Else
// the unit reads unknown where its OpenTofu ran the run's command, as it
// may have applied, and cancelled where it never did, as do the early
// exits that waited on it. A real failure nothing said reads so too:
// either way, it changed nothing. An estate whose extra_arguments add
// -json to its apply or destroy has Terragrunt pass OpenTofu's output
// through raw, so a unit's OpenTofu reads as never having run, and its
// stderr is lost: a limit of the reading.
//
// A unit waits on its dependencies, or in a destroy and a destroy's plan,
// which run dependents first, on its dependents. Terragrunt 1.1.6's report
// of such a down run gives the unit it ran and failed as an early exit,
// with the reason and cause of one of its dependencies. Terragrunt runs a
// unit of a down run only once every unit it waits on has succeeded, and
// early-exits only those that wait on a unit that stopped, so an early
// exit none of whose units it waits on stopped failed, whether OpenTofu
// ran or a hook or init failed before it. Such a unit with no words of
// its own, as one that couldn't read a dependency's outputs, takes the
// entries of Terragrunt's failure of the whole run that name its folder
// (RunFailure), which the outcome keeps whole. A run Terragrunt fails by
// itself whose report gives no unit failed is an error. Where Terragrunt
// retries a unit's command, as its errors block says, what OpenTofu or
// Terragrunt said of an attempt that's over says nothing of how the unit
// ended.
//
// A unit's mock outputs are read from the warning Terragrunt logs as it
// returns them, a dependency outside the root named by its folder, as no
// unit names it. A dependency set to skip_outputs logs the same warning,
// so a unit that warns has its config rendered, and a dependency every
// block of which skips its outputs is dropped. A dependency whose
// mock_outputs_merge_strategy_with_state merges mock outputs into real
// ones logs nothing at all, so that read goes unseen: a plan can show a
// mock value as the dependency's own, with no word of it.
//
// A run's environment is terrace's own, cleaned (spec 6.2):
//   - where the tier names a profile, the stray credential variables
//     (childenv.IsStrayCredentialVariable) go and AWS_PROFILE names it; where
//     it names none, the AWS ones are the run's credentials and stay
//   - Terragrunt's variables, TG_ and TERRAGRUNT_, pass only where
//     passedTerragrunt names them, whether or not the tier names a profile
//     (spec 6.2.6), so none can change which units run or how: filters,
//     queue settings, out dirs, auto-approve and the like, or the account,
//     as its IAM role and auth provider variables would (spec 6.2.2)
//   - the variables that break parallel runs go: the provider cache's
//     TF_PLUGIN_CACHE_DIR and TF_PLUGIN_CACHE_MAY_BREAK_DEPENDENCY_LOCK_FILE,
//     and TF_DATA_DIR, which would put every unit's working data in one
//     folder
//   - the variables that change what OpenTofu or Terraform runs against or
//     with go: TF_WORKSPACE, TF_CLI_ARGS and every TF_CLI_ARGS_<command>,
//     TF_REATTACH_PROVIDERS, TF_CLI_CONFIG_FILE and its older
//     TERRAFORM_CONFIG; the state's: TF_CLOUD_ORGANIZATION,
//     TF_CLOUD_HOSTNAME, TF_CLOUD_PROJECT and TOFU_X_EXPERIMENTAL_RUNTIME;
//     and every TF_LOG variable, whose debugging would read as the tool's
//     diagnostics. TF_ENCRYPTION, the state's encryption keys, stays
//   - every TF_VAR_ input goes: Terragrunt never sets a TF_VAR_ already
//     set, so a stray one would win over the estate's inputs, its account
//     among them (decision 46). An estate that reads a variable of its own
//     reads it in its config, with get_env
//   - since Terragrunt reads the repo's root and its changes through git,
//     the variables that point git at another repo, its files or its
//     folders go (removedGit), as does config given as variables:
//     GIT_CONFIG_PARAMETERS, GIT_CONFIG_COUNT and every GIT_CONFIG_KEY_<n>
//     and GIT_CONFIG_VALUE_<n>; the person's own config files, named by
//     GIT_CONFIG_GLOBAL, GIT_CONFIG_SYSTEM and GIT_CONFIG_NOSYSTEM, stay
//   - the proxy and CA variables stay, as everything else does: providers'
//     own credentials, and what a config reads with get_env
package terragrunt

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/unit"
)

// binary is the name terrace runs Terragrunt by, found on the PATH.
const binary = "terragrunt"

// ErrNotInstalled is returned, wrapped, when terragrunt isn't on the PATH.
var ErrNotInstalled = errors.New("terragrunt isn't on the PATH")

// ErrToolNotFound is returned, wrapped, when Terragrunt can't find the
// OpenTofu or Terraform a unit runs.
var ErrToolNotFound = errors.New("terragrunt can't find the OpenTofu or Terraform it runs")

// ErrRefusedExperiment is returned, wrapped, when Terragrunt refuses the
// experiment the units' tools' versions are read under, or its flag: a
// Terragrunt that has dropped or changed it.
var ErrRefusedExperiment = errors.New("terragrunt refuses the optional-dependency-outputs experiment")

// ErrVersionConstraint is returned, wrapped, when a unit's
// terraform_version_constraint or terragrunt_version_constraint refuses
// the tool it runs, or Terragrunt.
var ErrVersionConstraint = errors.New("a unit's version constraint refuses its tool or terragrunt")

// ErrNoVersion is returned, wrapped, when terragrunt --version fails.
var ErrNoVersion = errors.New("terragrunt can't say its version")

// Runner runs a command, as runner.Exec does: whole, or streamed through a
// pipe or a file.
type Runner interface {
	Run(ctx context.Context, cmd runner.Command) (runner.Result, error)
	Stream(ctx context.Context, cmd runner.Command, out runner.Output) (runner.Ending, error)
	StreamFile(ctx context.Context, cmd runner.Command, out runner.FileOutput) (runner.Ending, error)
}

// Git asks git about a repo, as git.Client does: its work trees, the other
// repos its index records, and the folders it doesn't track or ignores,
// by their absolute paths, and the top of the work tree a folder is in.
type Git interface {
	WorkTrees(ctx context.Context, dir string) ([]string, error)
	Gitlinks(ctx context.Context, dir string) ([]string, error)
	UntrackedFolders(ctx context.Context, dir string) ([]string, error)
	IgnoredFolders(ctx context.Context, dir string) ([]string, error)
	TopLevel(ctx context.Context, dir string) (string, error)
}

// Client runs Terragrunt through Runner.
type Client struct {
	Runner Runner
	// Environ is terrace's own environment, as os.Environ gives it, which
	// each run's environment is cleaned from.
	Environ []string
	// Git names the checkouts nested in a repo, whose units discovery
	// leaves out.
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

// Error names the call, the folder it ran in, and what Terragrunt says
// of its failure.
func (e *Error) Error() string {
	return fmt.Sprintf("terragrunt %s in %s: %s", strings.Join(e.Args, " "), e.Dir, e.Says())
}

// Says is what Terragrunt said of its failure, then each error joined in
// the run's error, a line apiece, but the runner's exit where Terragrunt
// exited by itself, which its words explain: a signal terrace didn't send
// is kept. Where it said nothing, the run's error is given whole. What it
// said is kept as it wrote it, but for the blank lines at either end and
// each line's carriage return.
func (e *Error) Says() string {
	lines := strings.Split(e.Said, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(l, "\r")
	}
	blank := func(l string) bool { return strings.TrimSpace(l) == "" }
	for len(lines) > 0 && blank(lines[0]) {
		lines = lines[1:]
	}
	for len(lines) > 0 && blank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	if len(lines) == 0 {
		return e.Err.Error()
	}
	return strings.Join(append(lines, runner.BesideExit(e.Err)...), "\n")
}

// withStdout is what a call said on stdout, then on stderr, said, the two
// on lines of their own.
func withStdout(stdout []byte, said string) string {
	out := string(stdout)
	if out != "" && !strings.HasSuffix(out, "\n") {
		out += "\n"
	}
	return out + said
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
// there, can't say its version, or a unit's version constraint refuses
// it, where Terragrunt refuses the experiment it's run under, where its
// report gives no unit failed of a run it failed, or where it crashed or
// a signal terrace didn't send ended it: faults of Terragrunt's, not the
// estate's. It's errkind.KindState where the run's log couldn't be read
// whole, a file in terrace's state folder. Else it's errkind.KindConfig,
// since what Terragrunt fails on, as a find or a stack's generation that
// fails, is the estate's config.
func (e *Error) Kind() errkind.Kind {
	versions := []error{ErrNotInstalled, ErrToolNotFound, ErrRefusedExperiment, ErrVersionConstraint, ErrNoVersion, ErrUnreportedFailure, ErrCrashed, ErrKilled}
	switch {
	case slices.ContainsFunc(versions, func(class error) bool { return errors.Is(e.class, class) }):
		return errkind.KindVersion
	case errors.Is(e.class, ErrLogReadShort):
		return errkind.KindState
	}
	return errkind.KindConfig
}

// FolderError is a run's folder, or a file in it, that couldn't be made,
// read or removed.
type FolderError struct {
	Err error
}

func (e *FolderError) Error() string { return e.Err.Error() }

// Unwrap gives the file's error.
func (e *FolderError) Unwrap() error { return e.Err }

// Kind is errkind.KindState: a run's folder is in terrace's state folder.
func (e *FolderError) Kind() errkind.Kind { return errkind.KindState }

// Step is what terrace asked of Terragrunt before a run.
type Step string

// The steps, each worded as what terrace couldn't do.
const (
	StepVersion      Step = "check Terragrunt's version"
	StepToolVersions Step = "check the units' tools' versions"
	StepStacks       Step = "generate the stacks"
	StepFind         Step = "find the units"
	StepValidate     Step = "check the units' config"
	StepOutputs      Step = "read the units' outputs"
)

// StepError is a step that failed: Err says how, an *Error, or several
// joined, where Terragrunt failed. Units are the units it asked about,
// where the step names them.
type StepError struct {
	Step  Step
	Units []unit.Path
	Err   error
}

func (e *StepError) Error() string { return fmt.Sprintf("couldn't %s: %v", e.Step, e.Err) }

// Unwrap gives how it failed.
func (e *StepError) Unwrap() error { return e.Err }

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
// read where it fails. A call cut short as ctx ended failed for no fault
// of Terragrunt's, so its error is ctx's, never an *Error.
func (c Client) run(ctx context.Context, in call) ([]byte, error) {
	res, err := c.Runner.Run(ctx, runner.Command{Dir: in.Dir, Env: in.Env, Name: binary, Args: in.Args})
	switch {
	case err != nil && ctx.Err() != nil:
		return res.Stdout, fmt.Errorf("terragrunt %s in %s: %w", strings.Join(in.Args, " "), in.Dir, errors.Join(ctx.Err(), err))
	case err != nil:
		return res.Stdout, &Error{Dir: in.Dir, Args: in.Args, Said: string(res.Stderr), Err: err, class: classOf(err)}
	}
	return res.Stdout, nil
}

// classOf is the class of the error of a Terragrunt that failed to run.
func classOf(err error) error {
	if errors.Is(err, runner.ErrNotFound) {
		return ErrNotInstalled
	}
	return nil
}
