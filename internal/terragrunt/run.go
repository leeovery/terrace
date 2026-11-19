package terragrunt

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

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
	// SourceMap maps module sources to local checkouts, for --local.
	SourceMap map[string]string
	// Parallelism caps how many units run at once; 0 leaves Terragrunt's
	// own default.
	Parallelism int
	// Dir is the folder the run writes its files to, made readable by its
	// user alone: its report, and a plan's saved plans under Dir/plans.
	Dir string
	// Events gets each event of the log as Terragrunt writes it; nil
	// drops them. It's called on the goroutine os/exec copies the run's
	// output on, and must not block: the run waits on it.
	Events func(Event)
	// Log gets the log's bytes as Terragrunt writes them; nil drops them.
	// It's written on the same goroutine as Events, and as Events must
	// not block. An error it gives is the Outcome's LogErr.
	Log io.Writer
	// OnStart, where it's set, gets Terragrunt's process ids as soon as it
	// starts, before it runs a unit: the group to end should terrace die
	// before the run does, which Terragrunt outlives. It may be called
	// alongside Events and Log, and must not block: the run is already
	// going, and ending ctx doesn't wait on it.
	OnStart func(runner.Started)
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
	// Left reports whether Terragrunt left processes running once it had
	// exited, which were ended.
	Left bool
	// LogErr is the first error the run's Log gave: the log is short of
	// what Terragrunt wrote, though the run went on whole.
	LogErr error
}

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
// *NarrowedDestroyError, and a plan whose Args change what terrace reads
// of it a *PlanArgsError, before anything runs. A unit that fails is in
// the Outcome's results; the error is for a run that couldn't be read, or
// that was signalled.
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
// (decision 49). A unit with no reviewed plan in in.Plans is an
// *UnreviewedError, before anything runs. A unit that fails is in the
// Outcome's results; the error is for a run that couldn't be read, or
// that was signalled.
//
// Ending ctx interrupts Terragrunt as Ctrl-C at its terminal would, which
// it passes on to the OpenTofu or Terraform it runs, each unit's call
// ending as the tool ends one interrupted.
func (c Client) Apply(ctx context.Context, in ApplyInput) (Outcome, error) {
	if in.Verb != config.VerbApply && in.Verb != config.VerbDestroy {
		return Outcome{}, fmt.Errorf("apply %q: %w", in.Verb, ErrNotAVerbToApply)
	}
	if err := in.reviewed(); err != nil {
		return Outcome{}, err
	}
	if in.Plans == "" || in.Verb == config.VerbDestroy {
		return c.stream(ctx, in.RunInput, runArgs{Tool: []string{string(in.Verb)}, Down: in.Verb == config.VerbDestroy})
	}
	return c.stream(ctx, in.RunInput, runArgs{Flags: []string{"--out-dir", in.Plans}, Tool: []string{"apply"}})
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

// runArgs are what a run adds to every run's arguments: its own flags, and
// the command and arguments it passes to OpenTofu or Terraform.
type runArgs struct {
	Flags []string
	Tool  []string
	// Down reports whether Terragrunt runs a unit's dependents before it,
	// as it does a destroy and a destroy's plan.
	Down bool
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
// reads its report. A run whose context ended, before it starts or as it
// runs, is signalled, its error the context's. A unit a run that didn't
// end cleanly gives no row for may have run, so reads StatusUnknown. In a
// signalled run, one Terragrunt reports failed for the interrupt alone
// reads StatusUnknown where its OpenTofu ran the run's command, else
// StatusCancelled, as do those that waited on it. A down run's report
// gives the unit it ran and failed as an early exit, which reads failed.
// A run Terragrunt fails is an error where no unit's failure accounts for
// it.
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
	env := CleanEnvironment(c.Environ, in.Profile)
	l := newLogCollector(logReader{Root: in.Root, Units: paths(in.Units)}, extra.command(), in.Events, in.Log)
	cmd := runner.Command{Dir: in.Root, Env: env.Vars, Name: binary, Args: args}
	ending, runErr := c.Runner.Stream(ctx, cmd, runner.Output{Stdout: l, Stderr: l, OnStart: in.OnStart})
	l.flush()
	o := Outcome{Removed: env.Removed, Signalled: ending.Signalled() || ctx.Err() != nil, Left: len(ending.Left) > 0, LogErr: l.logErr}
	end := Ended{Dir: in.Root, Args: args, Said: l.said(), RunErr: runErr, Crashed: l.crashed()}
	results, readErr := readReportFile(report, in.Root, in.Units)
	switch {
	case errors.Is(runErr, runner.ErrNotStarted):
		// Terragrunt never started, so ran nothing.
	case o.Signalled || o.Left || !end.ByItself() || unread(readErr):
		results, readErr = unknownUnreported(results, readErr)
	}
	ord := extra.order(in.Units)
	o.Results = l.annotate(results)
	var misnamed []unit.Path
	if ord.down {
		o.Results, misnamed = ord.misnamed(o.Results)
	}
	if o.Signalled {
		o.Results = l.interrupted(o.Results, misnamed, ord)
	}
	o.Results = ord.ancestors(o.Results)
	if !o.Signalled {
		return o, end.Failure(o.Results, readErr)
	}
	if errors.Is(readErr, ErrNoReport) {
		readErr = nil // it had no chance to write one
	}
	if err := ctx.Err(); err != nil && !errors.Is(runErr, err) {
		runErr = errors.Join(err, runErr)
	}
	return o, fmt.Errorf("terragrunt run in %s: %w", in.Root, errors.Join(runErr, readErr))
}

// ErrUnreportedFailure is returned, wrapped, for a run Terragrunt failed
// by itself whose report gives units it ran or stopped but no unit
// failed: a report that doesn't say how the run failed.
var ErrUnreportedFailure = errors.New("terragrunt failed a run its report gives no unit failed")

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
	// Crashed reports whether Terragrunt crashed, as Go's own words in
	// its log say (SaysCrashed).
	Crashed bool
}

// ByItself reports whether Terragrunt ended the run itself: with an exit
// status, not ended by a signal, and not crashed. Terragrunt exits with
// the status of the child that failed, a hook's or OpenTofu's, so any
// status is its own.
func (e Ended) ByItself() bool {
	if e.Crashed {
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
// ErrUnreportedFailure where Terragrunt ended the run itself, its report
// giving units it ran or stopped but none failed; else classed as
// Terragrunt said, as for a failure before any unit ran.
func (e Ended) Failure(results []Result, readErr error) error {
	if e.RunErr == nil || e.ByItself() && unitFailed(results) {
		return readErr
	}
	reported := slices.ContainsFunc(results, func(r Result) bool {
		return !slices.Contains([]Status{StatusNotRun, StatusUnknown, StatusExcluded}, r.Status)
	})
	class := classOf(e.RunErr)
	if e.ByItself() && reported {
		class = ErrUnreportedFailure
	}
	return &Error{Dir: e.Dir, Args: e.Args, Said: e.Said, Err: errors.Join(e.RunErr, readErr), class: class}
}

// SaysCrashed reports whether line, one of a run's log that isn't its
// JSON, is Go's own word of Terragrunt crashing: a panic, or a fatal
// error.
func SaysCrashed(line string) bool {
	return strings.HasPrefix(line, "panic: ") || strings.HasPrefix(line, "fatal error: ")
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

// logCollector takes a run's output as the runner writes it: it hands the
// bytes to log, each line's events to events, and keeps what the results
// need of them. Both streams come through it in one pipe, so one goroutine
// at a time writes to it.
type logCollector struct {
	reader logReader
	// command is the OpenTofu or Terraform command the run runs.
	command string
	events  func(Event)
	log     io.Writer
	// logErr is the first error log gave; the run's output is never held
	// up for it.
	logErr  error
	partial []byte
	// diag is each unit's diagnostic as written: OpenTofu's stderr, which
	// Terragrunt logs in pieces that needn't end a line, and Terragrunt's
	// own error lines about the unit. tool is OpenTofu's stderr alone, of
	// the unit's last attempt.
	diag, tool map[unit.Path]*strings.Builder
	// ran are the units whose OpenTofu ran the run's command, as its
	// output says, and cancelSaid those Terragrunt's own error lines say
	// its cancelled context stopped.
	ran, cancelSaid map[unit.Path]bool
	mocks           map[unit.Path][]unit.Path
	// mockOutside are, for each unit, the folders of the dependencies
	// outside the root whose mock outputs it read.
	mockOutside map[unit.Path][]string
	failures    []string
	// text are the lines that aren't the log's JSON, as Terragrunt writes
	// before its log begins.
	text []string
}

func newLogCollector(r logReader, command string, events func(Event), log io.Writer) *logCollector {
	return &logCollector{
		reader:      r,
		command:     command,
		events:      events,
		log:         log,
		diag:        map[unit.Path]*strings.Builder{},
		tool:        map[unit.Path]*strings.Builder{},
		ran:         map[unit.Path]bool{},
		cancelSaid:  map[unit.Path]bool{},
		mocks:       map[unit.Path][]unit.Path{},
		mockOutside: map[unit.Path][]string{},
	}
}

// Write takes p, never refusing it, so the run is never held up.
func (l *logCollector) Write(p []byte) (int, error) {
	if l.log != nil && l.logErr == nil {
		if _, err := l.log.Write(p); err != nil {
			l.logErr = fmt.Errorf("write the run's log: %w", err)
		}
	}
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
	m := l.reader.read(line)
	l.keep(m)
	for _, e := range m.events() {
		if l.events != nil {
			l.events(e)
		}
	}
}

// keep keeps what the results need of m.
func (l *logCollector) keep(m message) {
	e := m.Event
	if (e.Kind == EventOutput || e.Kind == EventDiagnostic) && e.Command == l.command {
		l.ran[e.Unit] = true
	}
	switch {
	case e.Kind == EventDiagnostic:
		l.diagnostic(e.Unit).WriteString(m.msg)
		builder(l.tool, e.Unit).WriteString(m.msg)
	case e.Kind == EventRetry:
		delete(l.tool, e.Unit)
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
		l.cancelSaid[e.Unit] = l.cancelSaid[e.Unit] || saysCancelled(m.msg)
	}
}

// saysCancelled reports whether said, Terragrunt's account of a failure,
// ends with its context's cancel: Terragrunt stopped what it was running,
// interrupted.
func saysCancelled(said string) bool {
	return strings.HasSuffix(strings.TrimSpace(said), context.Canceled.Error())
}

// crashed reports whether Terragrunt crashed, as Go's own words among the
// log's lines that aren't its JSON say.
func (l *logCollector) crashed() bool { return slices.ContainsFunc(l.text, SaysCrashed) }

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
// which takes its units in ord, misnamed those its report gave as early
// exits though they failed. A failed unit reads as interruptedAs says. An
// early exit that waited only on units gone, reading unknown or
// cancelled, was cancelled, not skipped for a failure: a unit reading
// unknown already, given no row, may have run.
func (l *logCollector) interrupted(results []Result, misnamed []unit.Path, ord order) []Result {
	var gone []unit.Path
	for i, r := range results {
		if r.Status == StatusFailed {
			results[i].Status = l.interruptedAs(r, misnamed)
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

// interruptedAs is how r, a failed unit of an interrupted run, reads,
// misnamed the units its report gave as early exits though they failed.
// Where the interrupt stopped it, its cause its context's, or misnamed, a
// unit whose OpenTofu ran the run's command and wrote nothing to its
// stderr may have applied, so reads unknown; one whose OpenTofu never ran
// the command, Terragrunt saying its context's cancel stopped it, can't
// have, so reads cancelled. Any other failed by itself, OpenTofu or
// Terragrunt saying why.
func (l *logCollector) interruptedAs(r Result, misnamed []unit.Path) Status {
	cancelled, misread := saysCancelled(r.Cause), slices.Contains(misnamed, r.Unit)
	switch ran := l.ran[r.Unit]; {
	case ran && (cancelled || misread) && strings.TrimSpace(l.toolSaid(r.Unit)) == "":
		return StatusUnknown
	case !ran && (cancelled || misread && l.cancelSaid[r.Unit]):
		return StatusCancelled
	}
	return StatusFailed
}

// said is what Terragrunt's own error lines said of the run, or where it
// wrote none, what it wrote that isn't its log, as it does failing before
// its log begins.
func (l *logCollector) said() string {
	if len(l.failures) == 0 {
		return strings.Join(l.text, "\n")
	}
	return strings.Join(l.failures, "\n")
}
