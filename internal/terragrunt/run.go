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
	Log io.Writer
}

// PlanInput is a plan of units, each saving its plan to a file.
type PlanInput struct {
	RunInput
	// Destroy plans the units' destruction, for the summary a person
	// approves before a destroy (spec 4.3.2). A destroy never applies its
	// plan, so each unit's plan file goes once its JSON is written, the
	// JSON alone kept (decision 49).
	Destroy bool
	// Args are the plan's own arguments: the tiers' plan_args (spec 2.4.4).
	Args []string
}

// ApplyInput is an apply or a destroy of units.
type ApplyInput struct {
	RunInput
	// Verb is apply or destroy.
	Verb config.Verb
	// Plans is the folder of the saved plans an apply applies, a plan's
	// Outcome.PlanDir. Empty, the verb runs with no plan phase, Terragrunt
	// planning as it goes (spec 4.3.3), as a destroy always does.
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
	// Signalled reports whether the run was signalled as its context
	// ended: such a run is never a success, whatever Terragrunt reports.
	Signalled bool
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

// ErrDestroyFromPlans is returned, wrapped, for a destroy given saved
// plans to apply.
var ErrDestroyFromPlans = errors.New("a destroy applies no saved plans")

// Plan plans in's units, saving each unit's plan and its JSON under
// in.Dir/plans (spec 4.3.1), once the plans an earlier plan saved there
// for them are gone. A unit that fails is in the Outcome's results; the
// error is for a run that couldn't be read, or that was signalled.
func (c Client) Plan(ctx context.Context, in PlanInput) (Outcome, error) {
	planDir := PlanDir(in.Dir)
	if err := clearPlans(planDir, in.Units); err != nil {
		return Outcome{}, err
	}
	tool := []string{"plan"}
	if in.Destroy {
		tool = append(tool, "-destroy")
	}
	o, err := c.stream(ctx, in.RunInput, runArgs{
		Flags: []string{"--out-dir", planDir, "--json-out-dir", planDir},
		Tool:  slices.Concat(tool, in.Args),
	})
	o.PlanDir = planDir
	plans := savedPlans(planDir, o.Results)
	var plansErr error
	if in.Destroy {
		plansErr = keepJSONAlone(plans)
	}
	o.Plans = plans
	return o, errors.Join(err, plansErr)
}

// Apply applies in's units: their saved plans where in.Plans names a
// folder of them, else in.Verb with no plan phase. A destroy is never
// from saved plans, since Terragrunt applies those dependencies first,
// the wrong way round for a destroy; its own destroy runs dependents first
// (decision 49). A unit that fails is in the Outcome's results; the error
// is for a run that couldn't be read, or that was signalled.
//
// Ending ctx interrupts Terragrunt as Ctrl-C at its terminal would, which
// it passes on to the OpenTofu or Terraform it runs, each unit's call
// ending as the tool ends one interrupted.
func (c Client) Apply(ctx context.Context, in ApplyInput) (Outcome, error) {
	switch {
	case in.Verb != config.VerbApply && in.Verb != config.VerbDestroy:
		return Outcome{}, fmt.Errorf("apply %q: %w", in.Verb, ErrNotAVerbToApply)
	case in.Verb == config.VerbDestroy && in.Plans != "":
		return Outcome{}, fmt.Errorf("destroy from %s: %w", in.Plans, ErrDestroyFromPlans)
	case in.Plans != "":
		return c.stream(ctx, in.RunInput, runArgs{Flags: []string{"--out-dir", in.Plans}, Tool: []string{"apply"}})
	}
	return c.stream(ctx, in.RunInput, runArgs{Tool: []string{string(in.Verb)}})
}

// runArgs are what a run adds to every run's arguments: its own flags, and
// the command and arguments it passes to OpenTofu or Terraform.
type runArgs struct {
	Flags []string
	Tool  []string
}

// stream is every run of units: it streams the run's log into events and
// reads its report.
func (c Client) stream(ctx context.Context, in RunInput, extra runArgs) (Outcome, error) {
	if len(in.Units) == 0 {
		return Outcome{}, ErrNothingToRun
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
	l := newLogCollector(logReader{Root: in.Root, Units: paths(in.Units)}, in.Events, in.Log)
	cmd := runner.Command{Dir: in.Root, Env: env.Vars, Name: binary, Args: args}
	ending, runErr := c.Runner.Stream(ctx, cmd, runner.Output{Stdout: l, Stderr: l})
	l.flush()
	o := Outcome{Removed: env.Removed, Signalled: ending.Signalled()}
	results, readErr := readReportFile(report, in.Root, in.Units)
	o.Results = l.annotate(results)
	switch {
	case o.Signalled:
		return o, fmt.Errorf("terragrunt run in %s: %w", in.Root, errors.Join(runErr, readErr))
	case runErr != nil && !unitFailed(o.Results):
		return o, &Error{Dir: in.Root, Args: args, Said: l.said(), Err: errors.Join(runErr, readErr), class: classOf(runErr)}
	case readErr != nil:
		return o, readErr
	}
	return o, l.logErr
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
		return fmt.Errorf("prepare the run's folder: %w", err)
	}
	if err := removeFile(report); err != nil {
		return fmt.Errorf("prepare the run's folder: %w", err)
	}
	return nil
}

// clearPlans takes away units' plans saved in planDir, so a unit's saved
// plan is the plan's own or none.
func clearPlans(planDir string, units []Unit) error {
	for _, u := range units {
		plan := SavedPlanOf(planDir, u.Path)
		if err := errors.Join(removeFile(plan.File), removeFile(plan.JSON)); err != nil {
			return fmt.Errorf("clear %s's saved plan: %w", u.Path, err)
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

// readReportFile reads the report at path. A run that wrote none ran none
// of units, as far as it says.
func readReportFile(path, root string, units []Unit) ([]Result, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		results, _ := notRun(nil, units) // every unit unreported, as ErrNoReport says
		return results, fmt.Errorf("%s: %w", path, ErrNoReport)
	}
	if err != nil {
		return nil, fmt.Errorf("read terragrunt's report: %w", err)
	}
	return readReport(data, root, units)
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
// file can't go is dropped, with the error.
func keepJSONAlone(plans map[unit.Path]SavedPlan) error {
	var errs []error
	for u, plan := range plans {
		if err := os.Remove(plan.File); err != nil {
			delete(plans, u)
			errs = append(errs, fmt.Errorf("remove %s's destroy plan: %w", u, err))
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

// unitFailed reports whether a unit failed or didn't run for a failure.
func unitFailed(results []Result) bool {
	return slices.ContainsFunc(results, func(r Result) bool {
		return r.Status == StatusFailed || r.Status == StatusEarlyExit
	})
}

// classOf is the class of a streamed run's error.
func classOf(err error) error {
	if errors.Is(err, runner.ErrNotFound) {
		return ErrNotInstalled
	}
	return nil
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
	events func(Event)
	log    io.Writer
	// logErr is the first error log gave; the run's output is never held
	// up for it.
	logErr  error
	partial []byte
	// diag is each unit's diagnostic as written: OpenTofu's stderr, which
	// Terragrunt logs in pieces that needn't end a line, and Terragrunt's
	// own error lines about the unit.
	diag     map[unit.Path]*strings.Builder
	mocks    map[unit.Path][]unit.Path
	failures []string
}

func newLogCollector(r logReader, events func(Event), log io.Writer) *logCollector {
	return &logCollector{
		reader: r,
		events: events,
		log:    log,
		diag:   map[unit.Path]*strings.Builder{},
		mocks:  map[unit.Path][]unit.Path{},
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
	switch {
	case e.Kind == EventDiagnostic:
		l.diagnostic(e.Unit).WriteString(m.msg)
	case e.Kind == EventMockOutputs && !slices.Contains(l.mocks[e.Unit], e.MockFrom):
		l.mocks[e.Unit] = append(l.mocks[e.Unit], e.MockFrom)
	case m.failure():
		l.failures = append(l.failures, m.msg)
	case e.Kind == EventLog && e.Level == LevelError:
		d := l.diagnostic(e.Unit)
		if d.Len() > 0 && !strings.HasSuffix(d.String(), "\n") {
			d.WriteString("\n")
		}
		d.WriteString(strings.TrimSuffix(m.msg, "\n") + "\n")
	}
}

// diagnostic is u's diagnostic so far.
func (l *logCollector) diagnostic(u unit.Path) *strings.Builder {
	d, ok := l.diag[u]
	if !ok {
		d = &strings.Builder{}
		l.diag[u] = d
	}
	return d
}

// annotate adds to each result the unit's diagnostic, a line each, and
// the mock outputs it read.
func (l *logCollector) annotate(results []Result) []Result {
	for i, r := range results {
		if d, ok := l.diag[r.Unit]; ok {
			results[i].Diagnostic = strings.Split(strings.TrimSuffix(d.String(), "\n"), "\n")
		}
		results[i].MockFrom = l.mocks[r.Unit]
	}
	return results
}

// said is what Terragrunt's own error lines said of the run.
func (l *logCollector) said() string { return strings.Join(l.failures, "\n") }
