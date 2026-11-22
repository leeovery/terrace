package terragrunt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/leeovery/terrace/internal/cloud"
	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/unit"
)

// RunInput is what every run of units takes.
type RunInput struct {
	// Root is the repo's root, a physical path, which the run starts in.
	Root string
	// Units are the units to run, as Discover found them.
	Units []Unit
	// Profile is the AWS profile the run uses; the empty one keeps the
	// credentials the environment holds.
	Profile config.ProfileName
	// Keys, where they're set, are the run's credentials in Profile's
	// place: the delete sign-in's, which an apply its approval needed the
	// sign-in for uses (spec 6.1.1).
	Keys *cloud.Keys
	// SourceMap maps module sources to local checkouts, for --local.
	SourceMap map[string]string
	// Parallelism caps how many units run at once; 0 leaves Terragrunt's
	// own default.
	Parallelism int
	// Dir is the folder the run writes its files to, made readable by its
	// user alone: its report, and a plan's saved plans under Dir/plans.
	Dir string
	// Events gets each event of the log as Terragrunt writes it; nil
	// drops them. It's called on the goroutine the run's output is read
	// on, and must not block: what follows in the log waits on it.
	Events func(Event)
	// LogFile is the run's raw log, a regular file open to append, as a
	// run's record opens it (spec 10.2.4). A plan, an apply and a read of
	// outputs need it: Terragrunt writes its output there, which is read
	// as the file grows, so the log holds its bytes as written, each
	// write whole, where a pipe splices writes above PIPE_BUF. The checks
	// before a run, which print no output of a unit's, read Terragrunt
	// through a pipe, and write nothing here.
	LogFile *os.File
	// OnStart, where it's set, gets Terragrunt's process ids as soon as it
	// starts, before it runs a unit: the group to end should terrace die
	// before the run does, which Terragrunt outlives. It may be called
	// alongside Events, and must not block: the run is already going, and
	// ending ctx doesn't wait on it.
	OnStart func(runner.Started)
	// OnInterrupt, where it's set, is called as ctx's end has Terragrunt
	// interrupted, just before its interrupt is sent, as the runner's
	// OnInterrupt is: what records that it's sent, so that nothing sends it
	// a second (spec 4.8.9).
	OnInterrupt func()
}

// environment is the run's environment, cleaned from environ, with its
// keys where it has them, else its profile.
func (in RunInput) environment(environ []string) Environment {
	if in.Keys != nil {
		return KeyedEnvironment(environ, *in.Keys)
	}
	return CleanEnvironment(environ, in.Profile)
}

// PlanInput is a plan of units, each saving its plan to a file.
type PlanInput struct {
	RunInput
	// Destroy plans the units' destruction, for the summary a person
	// approves before a destroy (spec 4.3.2). A destroy never applies its
	// plan, so each unit's plan file goes once its JSON is written, the
	// JSON alone kept (decision 49). Its Args narrow no resources: its
	// destroy, which runs with no plan, wouldn't narrow the same way.
	Destroy bool
	// Args are the plan's own arguments: the tiers' plan_args (spec 2.4.4).
	Args []string
}

// ApplyInput is an apply or a destroy of units.
type ApplyInput struct {
	RunInput
	// Verb is apply or destroy.
	Verb config.Verb
	// Plans is the folder of the plan the run was reviewed from, a plan's
	// Outcome.PlanDir, which holds the plans of the units it reviewed and
	// no others: Units are those units. An apply applies the saved plans
	// there. A destroy applies none (decision 49), but destroys only units
	// whose plan JSON is there, and no plan file, as a destroy's plan
	// keeps. Either refuses a unit with none there before anything runs.
	// Empty, the verb runs with no plan phase, Terragrunt planning as it
	// goes (spec 4.3.3).
	Plans string
}

// SavedPlan is a unit's saved plan: the plan file, and its JSON as
// OpenTofu's show -json gives it. A destroy's keeps no plan file.
type SavedPlan struct {
	File, JSON string
}

// Outcome is how a run ended.
type Outcome struct {
	// Results are each unit's: the report's, in its order, then those of
	// the units it gives no row.
	Results []Result
	// PlanDir is the folder of a plan's saved plans, and Plans each
	// unit's that saved one: a unit whose plan succeeded.
	PlanDir string
	Plans   map[unit.Path]SavedPlan
	// Removed are the names of terrace's own variables the run didn't
	// get, sorted, for its record (spec 6.2.1, 10.2.3).
	Removed []string
	// Signalled reports whether the run's context ended, before it
	// started or as it ran: such a run is never a success, whatever
	// Terragrunt reports.
	Signalled bool
	// Killed reports whether the run, signalled, was killed once its grace
	// was over, with no chance to say how its units ended (spec 4.8.11).
	Killed bool
	// Left reports whether Terragrunt left processes running once it had
	// exited, which were ended.
	Left bool
	// Said is what Terragrunt's own error lines said of the run as a
	// whole, in its words, whatever the run's error: its failure of the
	// run, which may say why a unit failed where nothing else does.
	Said string
	// stdout is, in a secret run, each unit's stdout of the run's command
	// in its last attempt, as the log holds it.
	stdout map[unit.Path]printed
}

// printed is a unit's stdout as the log holds it, and whether the log cut
// a character in it, which it writes as U+FFFD at each side of the cut
// between two of its messages: a character's bytes, gone.
type printed struct {
	text string
	cut  bool
}

// replacement is U+FFFD, as Terragrunt's log writes the bytes of a
// character it cuts between two messages.
const replacement = "\uFFFD"

// reportFile is the name of a run's report in its Dir.
const reportFile = "report.json"

// PlanDir is the folder a plan whose Dir is runDir saves its plans in.
func PlanDir(runDir string) string { return filepath.Join(runDir, "plans") }

// SavedPlanOf is where Terragrunt saves u's plan in planDir, a plan's
// PlanDir: in u's own folder, by its path from the root.
func SavedPlanOf(planDir string, u unit.Path) SavedPlan {
	folder := filepath.Join(planDir, filepath.FromSlash(u.String()))
	return SavedPlan{File: filepath.Join(folder, "tfplan.tfplan"), JSON: filepath.Join(folder, "tfplan.json")}
}

// ErrNothingToRun is returned, wrapped, for a run given no units.
var ErrNothingToRun = errors.New("a run of no units")

// ErrNoLogFile is returned for a plan, an apply or a read of outputs
// given no LogFile.
var ErrNoLogFile = errors.New("a run with no log file")

// ErrNotAVerbToApply is returned, wrapped, for an apply of a verb other
// than apply or destroy.
var ErrNotAVerbToApply = errors.New("not apply or destroy")

// UnreviewedError refuses a run of units the plan it was reviewed from
// holds no plan of: Terragrunt would apply or destroy them unreviewed, as
// it does a unit an exclude block leaves out of plans alone.
type UnreviewedError struct {
	// Plans is the reviewed plan's folder.
	Plans string
	Units []unit.Path
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *UnreviewedError) Error() string {
	names := make([]string, len(e.Units))
	for i, u := range e.Units {
		names[i] = u.String()
	}
	return fmt.Sprintf("%s holds no reviewed plan of %s", e.Plans, strings.Join(names, ", "))
}

// Kind is errkind.KindState: the reviewed plan's folder is in terrace's
// state folder.
func (e *UnreviewedError) Kind() errkind.Kind { return errkind.KindState }

// NarrowedDestroyError refuses a destroy's plan whose arguments narrow
// the resources it plans: Terragrunt's destroy, which runs with no plan,
// would destroy every resource of each unit.
type NarrowedDestroyError struct {
	Args []string
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *NarrowedDestroyError) Error() string {
	return fmt.Sprintf("a destroy's plan narrowed by %s", strings.Join(e.Args, " "))
}

// Kind is errkind.KindConfig: plan arguments are the tiers' plan_args.
func (e *NarrowedDestroyError) Kind() errkind.Kind { return errkind.KindConfig }

// PlanArgsError refuses a plan whose arguments change what terrace reads
// of it: RefusedPlanArgs.
type PlanArgsError struct {
	Args []string
}

// Error is the error on one line, for a log; the CLI words it for people.
func (e *PlanArgsError) Error() string {
	return fmt.Sprintf("a plan given %s", strings.Join(e.Args, " "))
}

// Kind is errkind.KindConfig: plan arguments are the tiers' plan_args.
func (e *PlanArgsError) Kind() errkind.Kind { return errkind.KindConfig }

// Plan plans in's units, saving each unit's plan and its JSON under
// in.Dir/plans (spec 4.3.1), once whatever that folder held is gone. Once
// it has run, the folder holds the plans it gives of in's units alone,
// each of a unit whose plan succeeded: any other a unit's run left, such
// as one whose error was ignored after its plan was saved, is gone, so
// nothing applies it. A destroy's plan narrowed by its Args is a
// *NarrowedDestroyError, a plan whose Args change what terrace reads of it
// a *PlanArgsError, and one given no LogFile ErrNoLogFile, before anything
// runs. A unit that fails is in the Outcome's results; the error is for a
// run that couldn't be read, or that was signalled.
func (c Client) Plan(ctx context.Context, in PlanInput) (Outcome, error) {
	if narrowing := Narrowing(in.Args); in.Destroy && len(narrowing) > 0 {
		return Outcome{}, &NarrowedDestroyError{Args: narrowing}
	}
	if refused := RefusedPlanArgs(in.Args); len(refused) > 0 {
		return Outcome{}, &PlanArgsError{Args: refused}
	}
	if len(in.Units) == 0 {
		return Outcome{}, ErrNothingToRun
	}
	if in.LogFile == nil {
		return Outcome{}, ErrNoLogFile
	}
	if !filepath.IsAbs(in.Dir) {
		return Outcome{}, fmt.Errorf("clear the plan's folder: %w", &FolderError{Err: fmt.Errorf("%q isn't an absolute path", in.Dir)})
	}
	planDir := PlanDir(in.Dir)
	if err := os.RemoveAll(planDir); err != nil {
		return Outcome{}, fmt.Errorf("clear the plan's folder: %w", &FolderError{Err: err})
	}
	tool := []string{"plan"}
	if in.Destroy {
		tool = append(tool, "-destroy")
	}
	o, err := c.stream(ctx, in.RunInput, runArgs{
		Flags: []string{"--out-dir", planDir, "--json-out-dir", planDir},
		Tool:  slices.Concat(tool, in.Args),
		Down:  in.Destroy,
		Log:   in.LogFile,
	})
	o.PlanDir = planDir
	o.Plans = savedPlans(planDir, o.Results)
	var keepErr error
	if in.Destroy {
		keepErr = keepJSONAlone(o.Plans)
	}
	unreviewed := slices.DeleteFunc(slices.Clone(in.Units), func(u Unit) bool { _, ok := o.Plans[u.Path]; return ok })
	var renderErr error
	if !o.Signalled {
		o.Results, renderErr = c.unmocked(ctx, in.RunInput, o.Results)
	}
	return o, errors.Join(err, keepErr, clearPlans(planDir, unreviewed), renderErr)
}

// Narrowing are the arguments of args, a plan's, that narrow the
// resources it plans: -target and -exclude, each given once or from a
// file.
func Narrowing(args []string) []string {
	return flagArgs(args, map[string]bool{"target": true, "exclude": true, "target-file": true, "exclude-file": true})
}

// RefusedPlanArgs are the arguments of args, a plan's, that change what
// terrace reads of it: -destroy, a destroy's plan Terragrunt would run
// dependents first though terrace reads it as a plan; -json, which stops
// Terragrunt wrapping OpenTofu's output in its log; -out, which terrace
// sets itself; and -detailed-exitcode, which has Terragrunt exit 2 for a
// plan with changes, a failure no unit's result accounts for.
func RefusedPlanArgs(args []string) []string {
	return flagArgs(args, map[string]bool{"destroy": false, "json": false, "out": true, "detailed-exitcode": false})
}

// flagArgs are the arguments of args that give a flag valued names, by one
// dash or two, with the flag's value: after =, or where valued says the
// flag takes one, as the next argument.
func flagArgs(args []string, valued map[string]bool) []string {
	var found []string
	for i, arg := range args {
		name, hasValue, ok := flagOf(arg)
		takes, named := valued[name]
		if !ok || !named {
			continue
		}
		found = append(found, arg)
		if takes && !hasValue && i+1 < len(args) {
			found = append(found, args[i+1])
		}
	}
	return found
}

// flagOf is the name of arg, a flag by one dash or two, and whether it
// gives its value after =; false where arg is no flag.
func flagOf(arg string) (name string, hasValue, ok bool) {
	if !strings.HasPrefix(arg, "-") {
		return "", false, false
	}
	name, _, hasValue = strings.Cut(strings.TrimPrefix(strings.TrimPrefix(arg, "-"), "-"), "=")
	return name, hasValue, true
}

// Apply applies in's units: their saved plans where in.Plans names a
// folder of them, else in.Verb with no plan phase. A destroy is never
// from saved plans, since Terragrunt applies those dependencies first,
// the wrong way round for a destroy; its own destroy runs dependents first
// (decision 49). An apply given no LogFile is ErrNoLogFile, and a unit
// with no reviewed plan in in.Plans an *UnreviewedError, before anything
// runs. A unit that fails is in the Outcome's results; the error is for a
// run that couldn't be read, or that was signalled.
//
// Ending ctx interrupts Terragrunt as Ctrl-C at its terminal would, which
// it passes on to the OpenTofu or Terraform it runs, each unit's call
// ending as the tool ends one interrupted.
func (c Client) Apply(ctx context.Context, in ApplyInput) (Outcome, error) {
	if in.Verb != config.VerbApply && in.Verb != config.VerbDestroy {
		return Outcome{}, fmt.Errorf("apply %q: %w", in.Verb, ErrNotAVerbToApply)
	}
	if in.LogFile == nil {
		return Outcome{}, ErrNoLogFile
	}
	if err := in.reviewed(); err != nil {
		return Outcome{}, err
	}
	if in.Plans == "" || in.Verb == config.VerbDestroy {
		return c.stream(ctx, in.RunInput, runArgs{Tool: []string{string(in.Verb)}, Down: in.Verb == config.VerbDestroy, Log: in.LogFile})
	}
	return c.stream(ctx, in.RunInput, runArgs{Flags: []string{"--out-dir", in.Plans}, Tool: []string{"apply"}, Log: in.LogFile})
}

// reviewed refuses in's units where in.Plans names a reviewed plan's
// folder that holds none of a unit: the saved plan an apply applies, or
// the JSON a destroy's plan keeps, with no plan file, which only a plan
// that's no destroy's keeps.
func (in ApplyInput) reviewed() error {
	if in.Plans == "" {
		return nil
	}
	var missing []unit.Path
	for _, u := range in.Units {
		plan := SavedPlanOf(in.Plans, u.Path)
		ok := regular(plan.File)
		if in.Verb == config.VerbDestroy {
			_, err := os.Lstat(plan.File)
			ok = regular(plan.JSON) && errors.Is(err, fs.ErrNotExist)
		}
		if !ok {
			missing = append(missing, u.Path)
		}
	}
	if len(missing) > 0 {
		return &UnreviewedError{Plans: in.Plans, Units: missing}
	}
	return nil
}

// runArgs are what each kind of run adds to every run: its own flags, the
// command and arguments it passes to OpenTofu or Terraform, the order it
// takes units in, and the file its output goes through.
type runArgs struct {
	Flags []string
	Tool  []string
	// Down reports whether Terragrunt runs a unit's dependents before it,
	// as it does a destroy and a destroy's plan.
	Down bool
	// Env are variables, NAME=value each, the run gets beyond its clean
	// environment: terrace's own settings for its own call, never the
	// user's, whose like the cleaning takes out.
	Env []string
	// Log is the file Terragrunt writes its output to, read as it grows: a
	// plan's, an apply's or a read of outputs' log. A file never loses its
	// reader, as a pipe does when terrace dies, so Terragrunt and the
	// OpenTofu it runs, whose output goes through Terragrunt, run on
	// whatever happens to terrace, where through a pipe each would die at
	// its next line, OpenTofu mid-apply, its state's lock held. Nil reads
	// the output through a pipe, as the tools' version check does, which
	// changes nothing.
	Log *os.File
	// Secret reports whether the run's command prints secrets in clear, as
	// output does. Its stdout is kept for the run alone (Outcome.stdout),
	// never handed to Events, and no line that isn't the log's, which may
	// be a piece of it, becomes the run's words.
	Secret bool
}

// command is the OpenTofu or Terraform command the run runs in each unit.
func (a runArgs) command() string { return a.Tool[0] }

// order is the order the run takes units in: each waits on its
// dependencies of the run, or in a down run, its dependents.
func (a runArgs) order(units []Unit) order {
	o := order{down: a.Down, waits: map[unit.Path][]unit.Path{}}
	run := paths(units)
	for _, u := range units {
		for _, d := range u.Dependencies {
			switch {
			case !slices.Contains(run, d):
			case a.Down:
				o.waits[d] = append(o.waits[d], u.Path)
			default:
				o.waits[u.Path] = append(o.waits[u.Path], d)
			}
		}
	}
	return o
}

// stream is every run of units: it streams the run's log into events and
// reads its report. A run whose context ended before it started, or that
// the runner signalled as its context ended, is signalled, its error the
// context's. A unit a run that didn't end cleanly gives no row for may
// have run, so reads StatusUnknown. In a signalled run, a failed unit
// reads failed only where its words give a reason before any says the
// interrupt reached it, else StatusUnknown where its OpenTofu ran the
// run's command or the log was read short, else StatusCancelled, as do
// those that waited on it; its error carries a log read short or a report
// that couldn't be read beside the context's. A down run's report gives
// the unit it ran and failed as an early exit, which reads failed. A run
// Terragrunt fails is an error where no unit's failure accounts for it. A
// log the runner can't stream Terragrunt through is a *FolderError, and
// nothing ran.
func (c Client) stream(ctx context.Context, in RunInput, extra runArgs) (Outcome, error) {
	if len(in.Units) == 0 {
		return Outcome{}, ErrNothingToRun
	}
	if err := ctx.Err(); err != nil {
		results, _ := notRun(nil, in.Units) // it ran none, as its error says
		return Outcome{Results: results, Signalled: true}, fmt.Errorf("terragrunt run in %s: %w", in.Root, err)
	}
	report := filepath.Join(in.Dir, reportFile)
	if err := prepare(in.Dir, report); err != nil {
		return Outcome{}, err
	}
	args, err := in.args(report, extra)
	if err != nil {
		return Outcome{}, err
	}
	env := in.environment(c.Environ)
	l := newLogCollector(logReader{Root: in.Root, Units: paths(in.Units)}, extra.command(), in.Events)
	if extra.Secret {
		l.stdout = map[unit.Path]*printing{}
	}
	cmd := runner.Command{Dir: in.Root, Env: slices.Concat(env.Vars, extra.Env), Name: binary, Args: args}
	ending, runErr := c.output(ctx, cmd, extra.Log, l, in)
	if errors.Is(runErr, runner.ErrUnfollowable) {
		return Outcome{}, fmt.Errorf("stream terragrunt through its log: %w", &FolderError{Err: runErr})
	}
	l.flush()
	l.short = errors.Is(runErr, runner.ErrFollowFailed)
	// A context that ends once Terragrunt has exited by itself changes
	// nothing it did, so the runner's word alone says it was signalled.
	signalled := ending.Signalled() || errors.Is(runErr, runner.ErrNotStarted) && errors.Is(runErr, ctx.Err())
	o := Outcome{Removed: env.Removed, Signalled: signalled, Killed: ending.Killed(), Left: len(ending.Left) > 0, Said: strings.Join(l.failures, "\n"), stdout: printedOf(l.stdout)}
	results, readErr := readReportFile(report, in.Root, in.Units)
	end := Ended{Dir: in.Root, Args: args, Said: l.said(), RunErr: runErr, Crashed: l.crash.Crashed(readErr)}
	switch {
	case errors.Is(runErr, runner.ErrNotStarted):
		// Terragrunt never started, so ran nothing.
	case o.Signalled || o.Left || !end.ByItself() || unread(readErr):
		results, readErr = unknownUnreported(results, readErr)
	}
	o.Results = l.read(o, results, extra.order(in.Units))
	if !o.Signalled {
		return o, end.Failure(o.Results, readErr)
	}
	if errors.Is(readErr, ErrNoReport) || errors.Is(readErr, ErrUnreadableReport) {
		readErr = nil // it may have had no chance to write one whole
	}
	if err := ctx.Err(); err != nil && !errors.Is(runErr, err) {
		runErr = errors.Join(err, runErr)
	}
	return o, fmt.Errorf("terragrunt run in %s: %w", in.Root, errors.Join(runErr, readErr))
}

// output runs cmd, handing Terragrunt's output to l as it's written:
// through log where there's one, else through a pipe, with in's OnStart
// and OnInterrupt.
func (c Client) output(ctx context.Context, cmd runner.Command, log *os.File, l *logCollector, in RunInput) (runner.Ending, error) {
	if log == nil {
		return c.Runner.Stream(ctx, cmd, runner.Output{Stdout: l, Stderr: l, OnStart: in.OnStart, OnInterrupt: in.OnInterrupt})
	}
	return c.Runner.StreamFile(ctx, cmd, runner.FileOutput{File: log, Out: l, OnStart: in.OnStart, OnInterrupt: in.OnInterrupt})
}

// ErrUnreportedFailure is returned, wrapped, for a run Terragrunt failed
// by itself whose report gives units it ran or stopped but no unit
// failed: a report that doesn't say how the run failed.
var ErrUnreportedFailure = errors.New("terragrunt failed a run its report gives no unit failed")

// ErrCrashed is returned, wrapped, for a run Terragrunt crashed in: a
// fault of Terragrunt's own.
var ErrCrashed = errors.New("terragrunt crashed")

// ErrKilled is returned, wrapped, for a run a signal terrace didn't send
// ended Terragrunt in.
var ErrKilled = errors.New("terragrunt ended by a signal terrace didn't send")

// ErrLogReadShort is returned, wrapped, for a run whose log, the file
// Terragrunt writes its output to, couldn't be read whole as it was
// written: what its units' results read from it may be short.
var ErrLogReadShort = errors.New("terragrunt's log couldn't be read whole")

// Ended is how Terragrunt ended a run of units it wasn't signalled in,
// which the run's error is read from.
type Ended struct {
	// Dir is the folder the run ran in, and Args its command line.
	Dir  string
	Args []string
	// Said is what Terragrunt said of the run's failure, in its own words.
	Said string
	// RunErr is the run's error as the runner gave it: nil where
	// Terragrunt exited 0.
	RunErr error
	// Crashed reports whether Terragrunt crashed, as its log says
	// (CrashSigns).
	Crashed bool
}

// ByItself reports whether Terragrunt ended the run itself: with an exit
// status, not ended by a signal, and not crashed, as its log, read whole,
// says. Terragrunt exits with the status of the child that failed, a
// hook's or OpenTofu's, so any status is its own. A log read short can't
// say it didn't crash, nor how its units ended.
func (e Ended) ByItself() bool {
	if e.Crashed || errors.Is(e.RunErr, runner.ErrFollowFailed) {
		return false
	}
	if e.RunErr == nil {
		return true
	}
	exit, ok := errors.AsType[*runner.ExitError](e.RunErr)
	return ok && exit.Code >= 0
}

// Failure is the run's error, its units read as results, and readErr its
// report's: readErr alone where Terragrunt succeeded, or ended the run
// itself and a unit's failure accounts for its own. Else it's an *Error:
// ErrCrashed where Terragrunt crashed; ErrKilled where a signal ended it;
// ErrUnreportedFailure where Terragrunt ended the run itself, its report
// giving units it ran or stopped but none failed; ErrLogReadShort where
// its log couldn't be read whole; else classed as Terragrunt said, as for
// a failure before any unit ran, whose report gives no row for the units
// it never ran, which is no error of the report's.
func (e Ended) Failure(results []Result, readErr error) error {
	if e.RunErr == nil || e.ByItself() && unitFailed(results) {
		return readErr
	}
	reported := slices.ContainsFunc(results, func(r Result) bool {
		return !slices.Contains([]Status{StatusNotRun, StatusUnknown, StatusExcluded}, r.Status)
	})
	if e.ByItself() && !reported && errors.Is(readErr, ErrUnreported) {
		readErr = nil
	}
	class := classOf(e.RunErr)
	switch exit, exited := errors.AsType[*runner.ExitError](e.RunErr); {
	case e.Crashed:
		class = ErrCrashed
	case exited && exit.Code < 0:
		class = ErrKilled
	case errors.Is(e.RunErr, runner.ErrFollowFailed):
		class = ErrLogReadShort
	case e.ByItself() && reported:
		class = ErrUnreportedFailure
	}
	return &Error{Dir: e.Dir, Args: e.Args, Said: e.Said, Err: errors.Join(e.RunErr, readErr), class: class}
}

// crashBanner is the title of the banner Terragrunt logs as an error for
// a crash it recovered from.
const crashBanner = "TERRAGRUNT CRASH"

// CrashSigns are the signs in a run's log that Terragrunt crashed, read
// event by event.
type CrashSigns struct {
	// said reports whether Go's own words of a crash are in the log,
	// which a hook's raw output can say too; banner, whether Terragrunt
	// logged its banner for a crash it recovered from.
	said, banner bool
}

// See reads e, an event of the run's log, for a sign of a crash: Go's own
// words of a panic or a fatal error, outside the log's JSON; or
// Terragrunt's banner, an error line of the run's own, as a unit's can
// quote another Terragrunt's.
func (c *CrashSigns) See(e Event) {
	switch {
	case e.Kind == EventText && (strings.HasPrefix(e.Text, "panic: ") || strings.HasPrefix(e.Text, "fatal error: ")):
		c.said = true
	case e.Kind == EventLog && e.Level == LevelError && e.Unit.IsZero() && strings.Contains(e.Text, crashBanner):
		c.banner = true
	}
}

// Crashed reports whether the signs say Terragrunt crashed, readErr its
// report's error: its banner, or Go's words where Terragrunt wrote no
// report. Terragrunt writes its report as it returns, which a crash in
// Go's words never reaches, so Go's words beside a report are a hook's,
// as of a Go tool it runs that panics.
func (c CrashSigns) Crashed(readErr error) bool {
	return c.banner || c.said && errors.Is(readErr, ErrNoReport)
}

// unread reports whether readErr says the run's report can't say how its
// units ended: there's none, or it can't be read or opened.
func unread(readErr error) bool {
	_, opened := errors.AsType[*FolderError](readErr)
	return opened || errors.Is(readErr, ErrNoReport) || errors.Is(readErr, ErrUnreadableReport)
}

// unknownUnreported reads the results of a run that didn't end cleanly,
// readErr their report's error: a unit it gives no row may have run, so
// reads StatusUnknown, its missing row no error of the report's.
func unknownUnreported(results []Result, readErr error) ([]Result, error) {
	for i, r := range results {
		if r.Status == StatusNotRun {
			results[i].Status = StatusUnknown
		}
	}
	if errors.Is(readErr, ErrUnreported) {
		readErr = nil
	}
	return results, readErr
}

// args are the run's whole command line: Terragrunt's flags, then the
// command and arguments it passes to OpenTofu or Terraform.
func (in RunInput) args(report string, extra runArgs) ([]string, error) {
	filters, err := runFilters(paths(in.Units))
	if err != nil {
		return nil, err
	}
	args := []string{
		"run", "--all", "--no-filters-file", "--non-interactive", "--no-color",
		"--log-format", "json", "--log-show-abs-paths", "--no-stack-generate",
		"--report-file", report,
	}
	if in.Parallelism > 0 {
		args = append(args, "--parallelism", strconv.Itoa(in.Parallelism))
	}
	for _, source := range slices.Sorted(maps.Keys(in.SourceMap)) {
		args = append(args, "--source-map", source+"="+in.SourceMap[source])
	}
	return slices.Concat(args, filters, extra.Flags, []string{"--"}, extra.Tool), nil
}

// prepare makes dir, readable by its user alone, and takes away any report
// an earlier run left, so the run's report is its own.
func prepare(dir, report string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("prepare the run's folder: %w", &FolderError{Err: err})
	}
	if err := removeFile(report); err != nil {
		return fmt.Errorf("prepare the run's folder: %w", &FolderError{Err: err})
	}
	return nil
}

// clearPlans takes away units' plans saved in planDir, so a unit's saved
// plan is one the plan kept or none.
func clearPlans(planDir string, units []Unit) error {
	for _, u := range units {
		plan := SavedPlanOf(planDir, u.Path)
		if err := errors.Join(removeFile(plan.File), removeFile(plan.JSON)); err != nil {
			return fmt.Errorf("clear %s's saved plan: %w", u.Path, &FolderError{Err: err})
		}
	}
	return nil
}

// removeFile removes the file at path, where there's one.
func removeFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// ErrNoReport is returned, wrapped, for a run that wrote no report.
var ErrNoReport error = unexpected("terragrunt wrote no report")

// readReportFile reads the report at path. A run that wrote none, or one
// that can't be read, ran none of units, as far as it says.
func readReportFile(path, root string, units []Unit) ([]Result, error) {
	unreported, _ := notRun(nil, units) // every unit, as the report can't say
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return unreported, fmt.Errorf("%s: %w", path, ErrNoReport)
	}
	if err != nil {
		return unreported, fmt.Errorf("read terragrunt's report: %w", &FolderError{Err: err})
	}
	results, err := readReport(data, root, units)
	if errors.Is(err, ErrUnreadableReport) {
		return unreported, err
	}
	return results, err
}

// savedPlans are the saved plans in planDir of the units whose plan
// succeeded: a unit that failed, or whose error was ignored, has none to
// apply.
func savedPlans(planDir string, results []Result) map[unit.Path]SavedPlan {
	plans := map[unit.Path]SavedPlan{}
	for _, r := range results {
		plan := SavedPlanOf(planDir, r.Unit)
		if r.Status == StatusSucceeded && regular(plan.File) && regular(plan.JSON) {
			plans[r.Unit] = plan
		}
	}
	return plans
}

// keepJSONAlone removes the plan files of plans, a destroy's, which is
// never applied from them (decision 49), keeping their JSON. A plan whose
// file can't go is dropped, with the error, so its JSON goes too.
func keepJSONAlone(plans map[unit.Path]SavedPlan) error {
	var errs []error
	for u, plan := range plans {
		if err := os.Remove(plan.File); err != nil {
			delete(plans, u)
			errs = append(errs, fmt.Errorf("remove %s's destroy plan: %w", u, &FolderError{Err: err}))
			continue
		}
		plan.File = ""
		plans[u] = plan
	}
	return errors.Join(errs...)
}

// regular reports whether path is a regular file.
func regular(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

// unitFailed reports whether a unit failed.
func unitFailed(results []Result) bool {
	return slices.ContainsFunc(results, func(r Result) bool { return r.Status == StatusFailed })
}

func paths(units []Unit) []unit.Path {
	out := make([]unit.Path, len(units))
	for i, u := range units {
		out[i] = u.Path
	}
	return out
}

// logCollector takes a run's output as the runner writes it: it hands each
// line's events to events, and keeps what the results need of them. Both
// streams come through it as one, from a pipe or the run's log, so one
// goroutine at a time writes to it.
type logCollector struct {
	reader logReader
	// command is the OpenTofu or Terraform command the run runs.
	command string
	events  func(Event)
	partial []byte
	// diag is each unit's diagnostic as written: OpenTofu's stderr, which
	// Terragrunt logs in pieces that needn't end a line, and Terragrunt's
	// own error lines about the unit. tool is OpenTofu's stderr alone, of
	// the unit's last attempt.
	diag, tool map[unit.Path]*strings.Builder
	// stdout is, in a secret run alone, OpenTofu's stdout of the run's
	// command, as the log holds it, of the unit's last attempt.
	stdout map[unit.Path]*printing
	// ran are the units whose OpenTofu ran the run's command, as its
	// output says, in any attempt.
	ran map[unit.Path]bool
	// words are what was said of each unit's last attempt.
	words map[unit.Path]ownWords
	mocks map[unit.Path][]unit.Path
	// mockOutside are, for each unit, the folders of the dependencies
	// outside the root whose mock outputs it read.
	mockOutside map[unit.Path][]string
	failures    []string
	// text are the lines that aren't the log's JSON, as Terragrunt writes
	// before its log begins.
	text  []string
	crash CrashSigns
	// short is whether the runner couldn't follow the log whole, so the
	// lines that would show a unit's OpenTofu ran may be the ones missing.
	short bool
}

// ownWords are what was said of a unit's attempt, heard in the order it
// was said: whether anything said the interrupt reached what it ran, and
// whether anything gave a reason it failed before that. Terragrunt logs a
// failure before what follows from it, so words after the interrupt are
// what it stopped, as an after hook's that runs on an error.
type ownWords struct {
	interrupted, reason bool
}

// hear hears said, words about the unit's attempt: the interrupt, as
// saysInterrupted reads it, or, where nothing before said the interrupt,
// a reason the unit failed.
func (w *ownWords) hear(said string) {
	switch {
	case saysInterrupted(said):
		w.interrupted = true
	case !w.interrupted && strings.TrimSpace(said) != "":
		w.reason = true
	}
}

// interruptSuffixes are how the end of a failure says the interrupt
// stopped it: Terragrunt's cancel of what it ran, Go's status for a hook
// a signal ended, and a child Terragrunt forwarded the interrupt to.
var interruptSuffixes = []string{context.Canceled.Error(), "exit code -1", "signal: interrupt"}

// interruptWords are how OpenTofu and Terraform say the interrupt reached
// them.
var interruptWords = []string{"Interrupt received", "canceled by an interrupt signal"}

// saysInterrupted reports whether said, words of a unit of an interrupted
// run, say the interrupt reached what it ran. Terragrunt waits 15 seconds,
// then forwards the interrupt to its child, which words it in its own
// terms. A hook that traps the interrupt and exits otherwise says it
// failed, which can't be told apart: as it stopped the unit before its
// command ran, the unit reads failed, having changed nothing.
func saysInterrupted(said string) bool {
	said = strings.TrimSpace(said)
	return slices.ContainsFunc(interruptSuffixes, func(s string) bool { return strings.HasSuffix(said, s) }) ||
		slices.ContainsFunc(interruptWords, func(s string) bool { return strings.Contains(said, s) })
}

func newLogCollector(r logReader, command string, events func(Event)) *logCollector {
	return &logCollector{
		reader:      r,
		command:     command,
		events:      events,
		diag:        map[unit.Path]*strings.Builder{},
		tool:        map[unit.Path]*strings.Builder{},
		ran:         map[unit.Path]bool{},
		words:       map[unit.Path]ownWords{},
		mocks:       map[unit.Path][]unit.Path{},
		mockOutside: map[unit.Path][]string{},
	}
}

// Write takes p, never refusing it, so the run's output is read whole.
func (l *logCollector) Write(p []byte) (int, error) {
	l.partial = append(l.partial, p...)
	for {
		i := bytes.IndexByte(l.partial, '\n')
		if i < 0 {
			break
		}
		l.line(l.partial[:i])
		l.partial = l.partial[i+1:]
	}
	l.partial = slices.Clone(l.partial)
	return len(p), nil
}

// flush reads a last line the run left without its newline.
func (l *logCollector) flush() {
	if len(l.partial) > 0 {
		l.line(l.partial)
		l.partial = nil
	}
}

func (l *logCollector) line(line []byte) {
	for _, m := range l.reader.messages(line) {
		l.keep(m)
		for _, e := range m.events() {
			l.crash.See(e)
			if l.events != nil && !l.secretOutput(e) {
				l.events(e)
			}
		}
	}
}

// secretOutput reports whether e is a line of a secret run's stdout of its
// command.
func (l *logCollector) secretOutput(e Event) bool {
	return l.stdout != nil && e.Kind == EventOutput && e.Command == l.command
}

// keep keeps what the results need of m.
func (l *logCollector) keep(m message) {
	e := m.Event
	if (e.Kind == EventOutput || e.Kind == EventDiagnostic) && e.Command == l.command {
		l.ran[e.Unit] = true
	}
	if l.secretOutput(e) {
		l.print(e.Unit, m.msg)
	}
	switch {
	case e.Kind == EventOutput && saysInterrupted(m.msg):
		l.hear(e.Unit, m.msg)
	case e.Kind == EventDiagnostic:
		l.diagnostic(e.Unit).WriteString(m.msg)
		builder(l.tool, e.Unit).WriteString(m.msg)
		l.hear(e.Unit, m.msg)
	case e.Kind == EventRetry:
		delete(l.tool, e.Unit)
		delete(l.stdout, e.Unit)
		delete(l.words, e.Unit)
	case e.Kind == EventMockOutputs && e.MockFrom.IsZero():
		if !slices.Contains(l.mockOutside[e.Unit], e.MockOutside) {
			l.mockOutside[e.Unit] = append(l.mockOutside[e.Unit], e.MockOutside)
		}
	case e.Kind == EventMockOutputs && !slices.Contains(l.mocks[e.Unit], e.MockFrom):
		l.mocks[e.Unit] = append(l.mocks[e.Unit], e.MockFrom)
	case m.failure():
		l.failures = append(l.failures, m.msg)
	case e.Kind == EventText:
		l.text = append(l.text, m.msg)
	case e.Kind == EventLog && e.Level == LevelError:
		d := l.diagnostic(e.Unit)
		if d.Len() > 0 && !strings.HasSuffix(d.String(), "\n") {
			d.WriteString("\n")
		}
		d.WriteString(strings.TrimSuffix(m.msg, "\n") + "\n")
		l.hear(e.Unit, m.msg)
	}
}

// hear hears said, words about u's attempt (ownWords.hear).
func (l *logCollector) hear(u unit.Path, said string) {
	w := l.words[u]
	w.hear(said)
	l.words[u] = w
}

// read reads results, those of the run o is the outcome of, as its log
// says, the run taking its units in ord.
func (l *logCollector) read(o Outcome, results []Result, ord order) []Result {
	results = l.annotate(results)
	var misnamed []unit.Path
	if ord.down {
		results, misnamed = ord.misnamed(results)
	}
	results = l.endWords(results, misnamed)
	if o.Signalled {
		results = l.interrupted(results, ord)
	}
	return ord.ancestors(results)
}

// childFailed is how a report's cause begins its account of a child that
// failed, a hook or OpenTofu, whose own words the log holds.
const childFailed = `Failed to execute "`

// endWords hears, after each failed unit's log, what the run's end says
// of it. A row the report gives failed says why in its cause, but for a
// child's failure, whose words the log holds. A unit of misnamed, which
// the report gave as an early exit, says nothing there: where it has no
// words of its own, as one that couldn't read a dependency's outputs,
// the entries of Terragrunt's failure of the whole run that name it are
// its words, and its diagnostic.
func (l *logCollector) endWords(results []Result, misnamed []unit.Path) []Result {
	failure := RunFailure{reader: l.reader, entries: failureEntries(l.failures)}
	for i, r := range results {
		switch {
		case r.Status != StatusFailed:
		case !slices.Contains(misnamed, r.Unit):
			if !strings.Contains(r.Cause, childFailed) {
				l.hear(r.Unit, r.Cause)
			}
		case len(r.Diagnostic) == 0:
			for _, entry := range failure.Naming(r.Unit) {
				results[i].Diagnostic = append(results[i].Diagnostic, strings.Split(entry, "\n")...)
				l.hear(r.Unit, entry)
			}
		}
	}
	return results
}

// RunFailure is Terragrunt's failure of a whole run, its error lines of
// no unit, read as the entries of its lists of errors.
type RunFailure struct {
	reader  logReader
	entries []string
}

// ReadRunFailure reads failures, Terragrunt's error lines of no unit of a
// run of units in root.
func ReadRunFailure(root string, units []Unit, failures []string) RunFailure {
	return RunFailure{reader: logReader{Root: root, Units: paths(units)}, entries: failureEntries(failures)}
}

// Naming are the entries of f that name u (logReader.names), each whole,
// as written.
func (f RunFailure) Naming(u unit.Path) []string {
	var naming []string
	for _, entry := range f.entries {
		if f.reader.names(entry, u) {
			naming = append(naming, entry)
		}
	}
	return naming
}

// failureEntries are the entries of failures, Terragrunt's failures of a
// run, each a "* " item of its list of errors, whole, as written: its
// lines that follow, indented, or blank between them. Each is kept once,
// though Terragrunt logs its list more than once.
func failureEntries(failures []string) []string {
	var entries []string
	keep := func(lines []string) {
		if entry := strings.TrimRight(strings.Join(lines, "\n"), " \n"); entry != "" && !slices.Contains(entries, entry) {
			entries = append(entries, entry)
		}
	}
	for _, failure := range failures {
		var entry []string
		for line := range strings.Lines(failure) {
			line = strings.TrimSuffix(line, "\n")
			switch {
			case strings.HasPrefix(line, "* "):
				keep(entry)
				entry = []string{line}
			case entry != nil && continuesEntry(line):
				entry = append(entry, line)
			default:
				keep(entry)
				entry = nil
			}
		}
		keep(entry)
	}
	return entries
}

// continuesEntry reports whether line, of a list of errors, goes on with
// the entry before it: indented, or blank between entries.
func continuesEntry(line string) bool {
	return strings.TrimSpace(line) == "" || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
}

// diagnostic is u's diagnostic so far.
func (l *logCollector) diagnostic(u unit.Path) *strings.Builder {
	return builder(l.diag, u)
}

// builder is u's in m, made where there's none.
func builder(m map[unit.Path]*strings.Builder, u unit.Path) *strings.Builder {
	b, ok := m[u]
	if !ok {
		b = &strings.Builder{}
		m[u] = b
	}
	return b
}

// printing is a unit's stdout as it's read, message by message.
type printing struct {
	text strings.Builder
	cut  bool
}

// print adds msg, a message of u's stdout, to what u printed, marking it
// cut where U+FFFD ends the message before or begins msg: there the log
// may have cut a character. A real U+FFFD there reads cut too, which
// fails safe.
func (l *logCollector) print(u unit.Path, msg string) {
	p, ok := l.stdout[u]
	if !ok {
		p = &printing{}
		l.stdout[u] = p
	}
	if p.text.Len() > 0 && (strings.HasSuffix(p.text.String(), replacement) || strings.HasPrefix(msg, replacement)) {
		p.cut = true
	}
	p.text.WriteString(msg)
}

// printedOf is what each unit printed; nil for a nil m.
func printedOf(m map[unit.Path]*printing) map[unit.Path]printed {
	if m == nil {
		return nil
	}
	out := make(map[unit.Path]printed, len(m))
	for u, p := range m {
		out[u] = printed{text: p.text.String(), cut: p.cut}
	}
	return out
}

// staleSaid is how OpenTofu and Terraform refuse a saved plan the state
// changed after.
const staleSaid = "Error: Saved plan is stale"

// annotate adds to each result the unit's diagnostic, a line each, the
// mock outputs it read, and whether its saved plan was stale, as its last
// attempt says.
func (l *logCollector) annotate(results []Result) []Result {
	for i, r := range results {
		if d, ok := l.diag[r.Unit]; ok {
			results[i].Diagnostic = strings.Split(strings.TrimSuffix(d.String(), "\n"), "\n")
		}
		results[i].MockFrom = l.mocks[r.Unit]
		results[i].MockOutside = l.mockOutside[r.Unit]
		results[i].Stale = strings.Contains(l.toolSaid(r.Unit), staleSaid)
	}
	return results
}

// toolSaid is what OpenTofu wrote to its stderr for u, in its last
// attempt.
func (l *logCollector) toolSaid(u unit.Path) string {
	if b, ok := l.tool[u]; ok {
		return b.String()
	}
	return ""
}

// interrupted reads the results of a run Terragrunt was interrupted in,
// which takes its units in ord. A failed unit, as a down run's report
// gives as an early exit too, reads as interruptedAs says. An early exit
// that waited only on units gone, reading unknown or cancelled, was
// cancelled, not skipped for a failure: a unit reading unknown already,
// given no row, may have run.
func (l *logCollector) interrupted(results []Result, ord order) []Result {
	var gone []unit.Path
	for i, r := range results {
		if r.Status == StatusFailed {
			results[i].Status = l.interruptedAs(r.Unit)
		}
		if s := results[i].Status; s == StatusUnknown || s == StatusCancelled {
			gone = append(gone, r.Unit)
		}
	}
	for changed := len(gone) > 0; changed; {
		changed = false
		for i, r := range results {
			if r.Status == StatusEarlyExit && r.Reason == ReasonAncestorError && ord.waitedOnOnly(r, results, gone) {
				results[i].Status = StatusCancelled
				gone = append(gone, r.Unit)
				changed = true
			}
		}
	}
	return results
}

// interruptedAs is how u, a failed unit of an interrupted run, reads. It
// failed only where the words of its last attempt give a reason before
// any says the interrupt reached it: OpenTofu's stderr, Terragrunt's
// error lines about it, and what the run's end says of it (endWords).
// Else the interrupt stopped it: it reads unknown where its OpenTofu ran
// the run's command, as it may have applied, and cancelled where it never
// did. A real failure nothing said reads so too: either way, it changed
// nothing. Where the log was read short, the lines that would show its
// OpenTofu ran may be the ones missing, so it reads unknown.
func (l *logCollector) interruptedAs(u unit.Path) Status {
	switch {
	case l.words[u].reason:
		return StatusFailed
	case l.ran[u] || l.short:
		return StatusUnknown
	}
	return StatusCancelled
}

// said is what Terragrunt's own error lines said of the run, or where it
// wrote none, what it wrote that isn't its log, as it does failing before
// its log begins, but in a secret run.
func (l *logCollector) said() string {
	if len(l.failures) == 0 && l.stdout == nil {
		return strings.Join(l.text, "\n")
	}
	return strings.Join(l.failures, "\n")
}
