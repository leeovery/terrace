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
	// drops them.
	Events func(Event)
	// Log gets the log's bytes as Terragrunt writes them; nil drops them.
	Log io.Writer
}

// PlanInput is a plan of units, each saving its plan to a file.
type PlanInput struct {
	RunInput
	// Destroy plans the units' destruction, as a destroy that needs a
	// person does (spec 4.3.2).
	Destroy bool
	// Args are the plan's own arguments: the tiers' plan_args (spec 2.4.4).
	Args []string
}

// ApplyInput is an apply or a destroy of units.
type ApplyInput struct {
	RunInput
	// Verb is apply or destroy.
	Verb config.Verb
	// Plans is the folder of the saved plans to apply, a plan's
	// Outcome.PlanDir: a destroy's are its saved destroy plans. Empty, the
	// verb runs with no plan phase, Terragrunt planning as it goes (spec
	// 4.3.3).
	Plans string
}

// SavedPlan is a unit's saved plan: the plan file, and its JSON as
// OpenTofu's show -json gives it.
type SavedPlan struct {
	File, JSON string
}

// Outcome is how a run ended.
type Outcome struct {
	// Results are each unit's, in the order Terragrunt's report gives them.
	Results []Result
	// PlanDir is the folder of a plan's saved plans, and Plans each
	// unit's that saved one.
	PlanDir string
	Plans   map[unit.Path]SavedPlan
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

// Plan plans in's units, saving each unit's plan and its JSON under
// in.Dir/plans (spec 4.3.1). A unit that fails is in the Outcome's
// results; the error is for a run that couldn't be read, or that was
// signalled.
func (c Client) Plan(ctx context.Context, in PlanInput) (Outcome, error) {
	planDir := PlanDir(in.Dir)
	tool := []string{"plan"}
	if in.Destroy {
		tool = append(tool, "-destroy")
	}
	o, err := c.stream(ctx, in.RunInput, runArgs{
		Flags: []string{"--out-dir", planDir, "--json-out-dir", planDir},
		Tool:  slices.Concat(tool, in.Args),
	})
	o.PlanDir = planDir
	o.Plans = savedPlans(planDir, in.Units)
	return o, err
}

// Apply applies in's units: their saved plans where in.Plans names a
// folder of them, else in.Verb with no plan phase. A unit that fails is in
// the Outcome's results; the error is for a run that couldn't be read, or
// that was signalled.
func (c Client) Apply(ctx context.Context, in ApplyInput) (Outcome, error) {
	if in.Verb != config.VerbApply && in.Verb != config.VerbDestroy {
		return Outcome{}, fmt.Errorf("apply %q: %w", in.Verb, ErrNotAVerbToApply)
	}
	if in.Plans != "" {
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
	l := newLogCollector(logReader{Root: in.Root, Units: paths(in.Units)}, in.Events, in.Log)
	cmd := runner.Command{Dir: in.Root, Env: CleanEnvironment(c.Environ, in.Profile).Vars, Name: binary, Args: args}
	ending, runErr := c.Runner.Stream(ctx, cmd, runner.Output{Stdout: l, Stderr: l})
	l.flush()
	o := Outcome{Signalled: ending.Signalled()}
	results, readErr := readReportFile(report, in.Root, in.Units)
	o.Results = l.annotate(results)
	switch {
	case o.Signalled:
		return o, fmt.Errorf("terragrunt run in %s: %w", in.Root, runErr)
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
	filters, err := unitFilters(paths(in.Units))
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
	if err := os.Remove(report); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("prepare the run's folder: %w", err)
	}
	return nil
}

// ErrNoReport is returned, wrapped, for a run that wrote no report.
var ErrNoReport = errors.New("terragrunt wrote no report")

// readReportFile reads the report at path.
func readReportFile(path, root string, units []Unit) ([]Result, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", path, ErrNoReport)
	}
	if err != nil {
		return nil, fmt.Errorf("read terragrunt's report: %w", err)
	}
	return readReport(data, root, units)
}

// savedPlans are the saved plans of units found in planDir.
func savedPlans(planDir string, units []Unit) map[unit.Path]SavedPlan {
	plans := map[unit.Path]SavedPlan{}
	for _, u := range units {
		plan := SavedPlanOf(planDir, u.Path)
		if regular(plan.File) && regular(plan.JSON) {
			plans[u.Path] = plan
		}
	}
	return plans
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
	logErr   error
	partial  []byte
	diag     map[unit.Path][]string
	mocks    map[unit.Path][]unit.Path
	failures []string
}

func newLogCollector(r logReader, events func(Event), log io.Writer) *logCollector {
	return &logCollector{
		reader: r,
		events: events,
		log:    log,
		diag:   map[unit.Path][]string{},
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
	for _, e := range l.reader.events(line) {
		l.keep(e)
		if l.events != nil {
			l.events(e)
		}
	}
}

// keep keeps what the results need of e.
func (l *logCollector) keep(e Event) {
	switch e.Kind {
	case EventDiagnostic:
		l.diag[e.Unit] = append(l.diag[e.Unit], e.Text)
	case EventMockOutputs:
		if !slices.Contains(l.mocks[e.Unit], e.MockFrom) {
			l.mocks[e.Unit] = append(l.mocks[e.Unit], e.MockFrom)
		}
	case EventLog:
		if e.Level == LevelError && e.Unit.IsZero() {
			l.failures = append(l.failures, e.Text)
		}
	case EventOutput, EventText:
	}
}

// annotate adds to each result the unit's diagnostic and the mock outputs
// it read.
func (l *logCollector) annotate(results []Result) []Result {
	for i, r := range results {
		results[i].Diagnostic = l.diag[r.Unit]
		results[i].MockFrom = l.mocks[r.Unit]
	}
	return results
}

// said is what Terragrunt's own error lines said of the run.
func (l *logCollector) said() string { return strings.Join(l.failures, "\n") }
