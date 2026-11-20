// Package terragrunttest is a Terragrunt a test scripts, in place of
// terragrunt.Client, which records what it's asked. Only tests import it.
package terragrunttest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// Run is a scripted run: how it starts, what it streams and saves, then
// how it ends.
type Run struct {
	// Started are the ids handed to the run's OnStart as it starts.
	Started runner.Started
	// Events are streamed to the run's Events, in order, each text first
	// written as a line to its LogFile, as a real run's events are read
	// from what its log holds. A unit's results read their diagnostic,
	// the mock outputs it read, inside the root or outside it, and whether
	// its saved plan was stale, as OpenTofu's diagnostic in its last
	// attempt says, from them, as the real run's do.
	Events []terragrunt.Event
	// Plans are each unit's plan JSON, saved by a plan where the real one
	// saves it, beside a plan file of its own.
	Plans map[unit.Path][]byte
	// Hold, where it's set, keeps the run going once its events are
	// streamed, until Hold closes or the run's context ends.
	Hold <-chan struct{}
	// WindDown is how long a held run takes to exit once its context ends,
	// as Terragrunt waits before it passes an interrupt on to OpenTofu.
	WindDown time.Duration
	// Interrupted are streamed as Events are once a held run whose context
	// has ended has wound down: what OpenTofu says as Terragrunt passes the
	// interrupt on.
	Interrupted []terragrunt.Event
	// Results are the units' results the run reports, of any status, as
	// unknown or cancelled for an interrupted run's, their Diagnostic,
	// MockFrom, MockOutside and Stale read from Events. A unit of the run
	// with none reads as not run, with terragrunt.ErrUnreported, as a run
	// that ended cleanly or never started reads it, or unknown where it
	// didn't end cleanly: signalled, Left, or not ended by Terragrunt
	// itself (terragrunt.Ended); and one Exclude leaves out of the run's
	// command as excluded.
	Results []terragrunt.Result
	// Left and Killed are the Outcome's.
	Left, Killed bool
	// Err is the run's error as the runner gives it: nil for an exit 0,
	// a *runner.ExitError for another status, of -1 where a signal ended
	// it. It's read into the run's own error as the real run's is
	// (terragrunt.Ended.Failure), with Events saying whether Terragrunt
	// crashed (terragrunt.CrashSigns), and their errors of no unit what it
	// said, kept as the Outcome's Said, whose entries naming a failed unit
	// with no words of its own are its diagnostic. A run writes its report
	// but one that never started, so Go's words of a crash in Events are
	// a hook's. A signalled run's error carries it beside its context's,
	// as the real run's carries a log read short.
	Err error
}

// ErrNotScripted is returned, wrapped, for a call the test scripted no
// answer for.
var ErrNotScripted = errors.New("terragrunttest: nothing scripted")

// ErrOutsideRun is returned, wrapped, for a run scripted with a plan or a
// result of a unit it doesn't run.
var ErrOutsideRun = errors.New("terragrunttest: scripted for a unit outside the run")

// The calls Calls names.
const (
	CallTerragruntVersion = "TerragruntVersion"
	CallDiscover          = "Discover"
	CallRediscover        = "Rediscover"
	CallValidate          = "Validate"
	CallToolVersions      = "ToolVersions"
	CallPlan              = "Plan"
	CallApply             = "Apply"
)

// Fake answers from what its test scripted: the versions, one discovery
// and what the run's own environment finds again, a validation, and plans
// and applies in the order they were queued. Its methods are safe to call
// from several goroutines.
type Fake struct {
	mu            sync.Mutex
	environ       []string
	terragrunt    terragrunt.Version
	terragruntErr error
	tools         map[unit.Path]terragrunt.ToolVersion
	toolsErr      error
	discovery     terragrunt.Discovery
	discoverErr   error
	// rediscovery, where it's set, are the units Rediscover finds.
	rediscovery   []terragrunt.Unit
	rediscovered  bool
	rediscoverErr error
	validateErr   error
	excluded      map[string][]unit.Path
	plans         []Run
	applies       []Run
	calls         []string
	discovered    []terragrunt.DiscoverInput
	rediscoveries []terragrunt.RediscoverInput
	validated     []terragrunt.RunInput
	versioned     []terragrunt.RunInput
	planned       []terragrunt.PlanInput
	applied       []terragrunt.ApplyInput
}

// New is a Fake at Terragrunt 1.1.6 whose units each run OpenTofu 1.12.1,
// with nothing else scripted.
func New() *Fake {
	tg, _ := terragrunt.ParseVersion("1.1.6") // a version that parses
	return &Fake{terragrunt: tg, excluded: map[string][]unit.Path{}}
}

// SetEnviron sets the environment runs are cleaned from, as the client's
// Environ: each run's Outcome.Removed is what cleaning takes out of it.
func (f *Fake) SetEnviron(environ []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.environ = slices.Clone(environ)
}

// SetTerragruntVersion answers TerragruntVersion with v and err.
func (f *Fake) SetTerragruntVersion(v terragrunt.Version, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.terragrunt, f.terragruntErr = v, err
}

// SetToolVersions answers ToolVersions with each unit's of tools, and err.
func (f *Fake) SetToolVersions(tools map[unit.Path]terragrunt.ToolVersion, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tools, f.toolsErr = maps.Clone(tools), err
}

// SetDiscovery answers every Discover with d and err.
func (f *Fake) SetDiscovery(d terragrunt.Discovery, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.discovery = terragrunt.Discovery{Units: slices.Clone(d.Units), Removed: slices.Clone(d.Removed)}
	f.discoverErr = err
}

// SetRediscovery has every Rediscover find units under the run's own
// environment, or fail with err; unset, it finds the discovery's units.
func (f *Fake) SetRediscovery(units []terragrunt.Unit, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rediscovery, f.rediscovered, f.rediscoverErr = slices.Clone(units), true, err
}

// SetValidation answers every Validate with err.
func (f *Fake) SetValidation(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.validateErr = err
}

// Exclude has units' exclude blocks leave them out of command, as
// Terragrunt checks one against each command it runs: plan, apply,
// destroy, version, or all of them. A run of the command reports them
// excluded, and ToolVersions gives them no version.
func (f *Fake) Exclude(command string, units ...unit.Path) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.excluded[command] = append(f.excluded[command], units...)
}

// QueuePlan scripts the next plan not yet scripted.
func (f *Fake) QueuePlan(r Run) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.plans = append(f.plans, r)
}

// QueueApply scripts the next apply not yet scripted.
func (f *Fake) QueueApply(r Run) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applies = append(f.applies, r)
}

// TerragruntVersion answers as SetTerragruntVersion scripted.
func (f *Fake) TerragruntVersion(ctx context.Context, _ string) (terragrunt.Version, error) {
	if err := ctx.Err(); err != nil {
		return terragrunt.Version{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, CallTerragruntVersion)
	return f.terragrunt, f.terragruntErr
}

// Discover answers as SetDiscovery scripted, and records in.
func (f *Fake) Discover(ctx context.Context, in terragrunt.DiscoverInput) (terragrunt.Discovery, error) {
	if err := ctx.Err(); err != nil {
		return terragrunt.Discovery{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, CallDiscover)
	f.discovered = append(f.discovered, in)
	return terragrunt.Discovery{Units: slices.Clone(f.discovery.Units), Removed: slices.Clone(f.discovery.Removed)}, f.discoverErr
}

// Rediscover answers as SetRediscovery scripted, and records in. As the
// real one does, it refuses units other than in.Found with a
// *terragrunt.ChangedUnitsError.
func (f *Fake) Rediscover(ctx context.Context, in terragrunt.RediscoverInput) ([]terragrunt.Unit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, CallRediscover)
	f.rediscoveries = append(f.rediscoveries, in)
	units := f.discovery.Units
	if f.rediscovered {
		units = f.rediscovery
	}
	if f.rediscoverErr != nil {
		return nil, f.rediscoverErr
	}
	found := make([]unit.Path, len(units))
	for i, u := range units {
		found[i] = u.Path
	}
	if err := terragrunt.ChangedUnits(in.Found, found); err != nil {
		return nil, err
	}
	return slices.Clone(units), nil
}

// Validate answers as SetValidation scripted, and records in. It refuses
// no units, as the real one does.
func (f *Fake) Validate(ctx context.Context, in terragrunt.RunInput) error {
	if len(in.Units) == 0 {
		return terragrunt.ErrNothingToRun
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, CallValidate)
	f.validated = append(f.validated, in)
	return f.validateErr
}

// ToolVersions answers as SetToolVersions scripted, else with OpenTofu
// 1.12.1 for each of in's units that runs its version command, and
// records in.
func (f *Fake) ToolVersions(ctx context.Context, in terragrunt.RunInput) (map[unit.Path]terragrunt.ToolVersion, error) {
	if len(in.Units) == 0 {
		return nil, terragrunt.ErrNothingToRun
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, CallToolVersions)
	f.versioned = append(f.versioned, in)
	if f.tools != nil || f.toolsErr != nil {
		return maps.Clone(f.tools), f.toolsErr
	}
	tofu, _ := terragrunt.ParseVersion("1.12.1") // a version that parses
	tools := map[unit.Path]terragrunt.ToolVersion{}
	for _, u := range in.Units {
		if !f.excludedFrom("version", u.Path) {
			tools[u.Path] = terragrunt.ToolVersion{Tool: terragrunt.ToolOpenTofu, Version: tofu}
		}
	}
	return tools, nil
}

// Plan runs the next scripted plan, and records in. As the real one does,
// it refuses a destroy's plan narrowed by its arguments, arguments that
// change what terrace reads of it, no units, no log file and a folder that
// isn't an absolute path, clears in.Dir/plans before it checks its
// context, saves the plans there where the real one lays them out, gives
// those of the units whose plan succeeded, a destroy's JSON alone, and
// leaves no other there.
func (f *Fake) Plan(ctx context.Context, in terragrunt.PlanInput) (terragrunt.Outcome, error) {
	if narrowing := terragrunt.Narrowing(in.Args); in.Destroy && len(narrowing) > 0 {
		return terragrunt.Outcome{}, &terragrunt.NarrowedDestroyError{Args: narrowing}
	}
	if refused := terragrunt.RefusedPlanArgs(in.Args); len(refused) > 0 {
		return terragrunt.Outcome{}, &terragrunt.PlanArgsError{Args: refused}
	}
	if len(in.Units) == 0 {
		return terragrunt.Outcome{}, terragrunt.ErrNothingToRun
	}
	if in.LogFile == nil {
		return terragrunt.Outcome{}, terragrunt.ErrNoLogFile
	}
	if !filepath.IsAbs(in.Dir) {
		return terragrunt.Outcome{}, &terragrunt.FolderError{Err: fmt.Errorf("terragrunttest: %q isn't an absolute path", in.Dir)}
	}
	planDir := terragrunt.PlanDir(in.Dir)
	if err := os.RemoveAll(planDir); err != nil {
		return terragrunt.Outcome{}, fmt.Errorf("terragrunttest: %w", err)
	}
	if err := ctx.Err(); err != nil {
		o := terragrunt.Outcome{Results: notRun(in.Units), Signalled: true, PlanDir: planDir, Plans: map[unit.Path]terragrunt.SavedPlan{}}
		return o, fmt.Errorf("plan: %w", err)
	}
	r, err := f.next(&f.plans, in.RunInput, func() { f.calls, f.planned = append(f.calls, CallPlan), append(f.planned, in) })
	if err != nil {
		return terragrunt.Outcome{}, fmt.Errorf("plan: %w", err)
	}
	saved, err := save(planDir, r.Plans)
	if err != nil {
		return terragrunt.Outcome{}, err
	}
	o, err := f.run(ctx, in.RunInput, "plan", r)
	o.PlanDir, o.Plans = planDir, map[unit.Path]terragrunt.SavedPlan{}
	for _, res := range o.Results {
		if plan, ok := saved[res.Unit]; ok && res.Status == terragrunt.StatusSucceeded {
			if in.Destroy {
				plan.File = ""
			}
			o.Plans[res.Unit] = plan
		}
	}
	return o, errors.Join(err, prune(planDir, in.Units, o.Plans))
}

// Apply runs the next scripted apply, and records in. It refuses what the
// real one refuses: no units, a verb other than apply or destroy, no log
// file, and a unit the reviewed plan in in.Plans holds no plan of.
func (f *Fake) Apply(ctx context.Context, in terragrunt.ApplyInput) (terragrunt.Outcome, error) {
	if in.Verb != config.VerbApply && in.Verb != config.VerbDestroy {
		return terragrunt.Outcome{}, fmt.Errorf("apply %q: %w", in.Verb, terragrunt.ErrNotAVerbToApply)
	}
	if in.LogFile == nil {
		return terragrunt.Outcome{}, terragrunt.ErrNoLogFile
	}
	if err := reviewed(in); err != nil {
		return terragrunt.Outcome{}, err
	}
	if len(in.Units) == 0 {
		return terragrunt.Outcome{}, terragrunt.ErrNothingToRun
	}
	if err := ctx.Err(); err != nil {
		return terragrunt.Outcome{Results: notRun(in.Units), Signalled: true}, fmt.Errorf("apply: %w", err)
	}
	r, err := f.next(&f.applies, in.RunInput, func() { f.calls, f.applied = append(f.calls, CallApply), append(f.applied, in) })
	if err != nil {
		return terragrunt.Outcome{}, fmt.Errorf("apply: %w", err)
	}
	return f.run(ctx, in.RunInput, string(in.Verb), r)
}

// Calls are the calls made, by name, in order: TerragruntVersion,
// Discover, Rediscover, Validate, ToolVersions, Plan and Apply, each that
// reached what it was scripted with.
func (f *Fake) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// Discovered are the discoveries asked for, in order.
func (f *Fake) Discovered() []terragrunt.DiscoverInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.discovered)
}

// Rediscovered are the discoveries asked for again, in order.
func (f *Fake) Rediscovered() []terragrunt.RediscoverInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.rediscoveries)
}

// Validated are the validations asked for, in order.
func (f *Fake) Validated() []terragrunt.RunInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.validated)
}

// Versioned are the tool version checks asked for, in order.
func (f *Fake) Versioned() []terragrunt.RunInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.versioned)
}

// Planned are the plans run, in order.
func (f *Fake) Planned() []terragrunt.PlanInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.planned)
}

// Applied are the applies run, in order.
func (f *Fake) Applied() []terragrunt.ApplyInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.applied)
}

// next takes the first run of queue, scripted for in's units, and records
// the call; or is ErrNotScripted where the queue is empty.
func (f *Fake) next(queue *[]Run, in terragrunt.RunInput, record func()) (Run, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(*queue) == 0 {
		return Run{}, ErrNotScripted
	}
	r := (*queue)[0]
	if err := r.within(in.Units); err != nil {
		return Run{}, err
	}
	*queue = (*queue)[1:]
	record()
	return r, nil
}

// excludedFrom reports whether u's exclude block leaves it out of command.
// f.mu is held.
func (f *Fake) excludedFrom(command string, u unit.Path) bool {
	return slices.Contains(f.excluded[command], u) || slices.Contains(f.excluded["all"], u)
}

// within refuses r where it's scripted for a unit outside units.
func (r Run) within(units []terragrunt.Unit) error {
	in := func(p unit.Path) bool {
		return slices.ContainsFunc(units, func(u terragrunt.Unit) bool { return u.Path == p })
	}
	for p := range r.Plans {
		if !in(p) {
			return fmt.Errorf("%w: a plan of %s", ErrOutsideRun, p)
		}
	}
	for _, res := range r.Results {
		if !in(res.Unit) {
			return fmt.Errorf("%w: a result of %s", ErrOutsideRun, res.Unit)
		}
	}
	return nil
}

// run hands in's OnStart r's ids, streams r's events into in, holds where
// r says, and ends as r does, or signalled where ctx has ended once its
// events are streamed or it's held, calling in's OnInterrupt once, then,
// where it was held, winding down as r says and streaming what it says as
// it's interrupted, with ctx's error beside r's, as of a log read short.
// Its results are command's, the units Exclude leaves out of it reported
// excluded.
func (f *Fake) run(ctx context.Context, in terragrunt.RunInput, command string, r Run) (terragrunt.Outcome, error) {
	if in.OnStart != nil {
		in.OnStart(r.Started)
	}
	stream(in, r.Events)
	interruptedHeld := false
	if r.Hold != nil {
		select {
		case <-r.Hold:
		case <-ctx.Done():
			interruptedHeld = true
		}
	}
	signalled := ctx.Err() != nil
	if signalled && in.OnInterrupt != nil {
		in.OnInterrupt()
	}
	if interruptedHeld {
		time.Sleep(r.WindDown)
		stream(in, r.Interrupted)
	}
	failures, text := saidOf(r.Events)
	var crash terragrunt.CrashSigns
	for _, e := range r.Events {
		crash.See(e)
	}
	ended := terragrunt.Ended{Dir: in.Root, Said: failures, RunErr: r.Err, Crashed: crash.Crashed(nil)}
	if failures == "" {
		ended.Said = text
	}
	started := !errors.Is(r.Err, runner.ErrNotStarted)
	f.mu.Lock()
	results, unreported := resultsOf(r, in.Units, func(u unit.Path) bool { return f.excludedFrom(command, u) }, started && (signalled || r.Left || !ended.ByItself()))
	removed := terragrunt.CleanEnvironment(f.environ, in.Profile).Removed
	f.mu.Unlock()
	if !started {
		unreported = fmt.Errorf("%s: %w", in.Dir, terragrunt.ErrNoReport)
	}
	results = withRunWords(results, terragrunt.ReadRunFailure(in.Root, in.Units, []string{failures}))
	o := terragrunt.Outcome{Results: results, Removed: removed, Signalled: signalled, Killed: r.Killed, Left: r.Left, Said: failures}
	if signalled {
		return o, fmt.Errorf("%s: %w", command, errors.Join(ctx.Err(), r.Err))
	}
	return o, ended.Failure(results, unreported)
}

// stream streams events into in, each text first written as a line of its
// log.
func stream(in terragrunt.RunInput, events []terragrunt.Event) {
	for _, e := range events {
		_, _ = io.WriteString(in.LogFile, e.Text+"\n") // Terragrunt's own write, whose failure terrace never hears of
		if in.Events != nil {
			in.Events(e)
		}
	}
}

// withRunWords gives each failed unit of results with no words of its own
// the entries of the run's failure that name it, as the real run gives a
// unit its report misnames.
func withRunWords(results []terragrunt.Result, failure terragrunt.RunFailure) []terragrunt.Result {
	for i, r := range results {
		if r.Status != terragrunt.StatusFailed || len(r.Diagnostic) > 0 {
			continue
		}
		for _, entry := range failure.Naming(r.Unit) {
			results[i].Diagnostic = append(results[i].Diagnostic, strings.Split(entry, "\n")...)
		}
	}
	return results
}

// saidOf is what Terragrunt said of a run in events, as the real run reads
// it: its error lines of no unit, and its lines that aren't the log's
// JSON.
func saidOf(events []terragrunt.Event) (failures, text string) {
	var failed, other []string
	for _, e := range events {
		switch {
		case e.Kind == terragrunt.EventLog && e.Level == terragrunt.LevelError && e.Unit.IsZero():
			failed = append(failed, e.Text)
		case e.Kind == terragrunt.EventText:
			other = append(other, e.Text)
		}
	}
	return strings.Join(failed, "\n"), strings.Join(other, "\n")
}

// notRun are units' results of a run that ran none of them.
func notRun(units []terragrunt.Unit) []terragrunt.Result {
	results := make([]terragrunt.Result, len(units))
	for i, u := range units {
		results[i] = terragrunt.Result{Unit: u.Path, Status: terragrunt.StatusNotRun}
	}
	return results
}

// resultsOf are r's results, each read from r's events, then those of
// units r gives none: excluded where excluded says, else unknown where
// the run didn't end cleanly, else StatusNotRun, with
// terragrunt.ErrUnreported, as the real run's are.
func resultsOf(r Run, units []terragrunt.Unit, excluded func(unit.Path) bool, unclean bool) ([]terragrunt.Result, error) {
	var results []terragrunt.Result
	for _, res := range r.Results {
		if !excluded(res.Unit) {
			results = append(results, readFrom(res, r.Events))
		}
	}
	var missing []string
	for _, u := range units {
		switch {
		case slices.ContainsFunc(results, func(res terragrunt.Result) bool { return res.Unit == u.Path }):
		case excluded(u.Path):
			results = append(results, terragrunt.Result{Unit: u.Path, Status: terragrunt.StatusExcluded, Reason: terragrunt.ReasonExcludeBlock})
		case unclean:
			results = append(results, terragrunt.Result{Unit: u.Path, Status: terragrunt.StatusUnknown})
		default:
			results = append(results, terragrunt.Result{Unit: u.Path, Status: terragrunt.StatusNotRun})
			missing = append(missing, u.Path.String())
		}
	}
	if len(missing) > 0 {
		return results, fmt.Errorf("terragrunttest: %w: %s", terragrunt.ErrUnreported, strings.Join(missing, ", "))
	}
	return results, nil
}

// stalePlan is how OpenTofu refuses a saved plan the state changed after.
const stalePlan = "Error: Saved plan is stale"

// readFrom is res with its unit's diagnostic, the mock outputs it read,
// and whether its saved plan was stale taken from events, as the real run
// takes them from its log: the lines of the unit's stderr and of
// Terragrunt's errors about it, and OpenTofu's refusal of its plan since
// its last retry. A result of no status reads unknown, as the real
// report's row of no result does.
func readFrom(res terragrunt.Result, events []terragrunt.Event) terragrunt.Result {
	res.Diagnostic, res.MockFrom, res.MockOutside, res.Stale = nil, nil, nil, false
	if res.Status == "" {
		res.Status = terragrunt.StatusUnknown
	}
	for _, e := range events {
		if e.Unit != res.Unit {
			continue
		}
		switch {
		case e.Kind == terragrunt.EventDiagnostic:
			res.Diagnostic = append(res.Diagnostic, e.Text)
			res.Stale = res.Stale || strings.Contains(e.Text, stalePlan)
		case e.Kind == terragrunt.EventLog && e.Level == terragrunt.LevelError:
			res.Diagnostic = append(res.Diagnostic, e.Text)
		case e.Kind == terragrunt.EventRetry:
			res.Stale = false
		case e.Kind == terragrunt.EventMockOutputs && e.MockFrom.IsZero() && !slices.Contains(res.MockOutside, e.MockOutside):
			res.MockOutside = append(res.MockOutside, e.MockOutside)
		case e.Kind == terragrunt.EventMockOutputs && !e.MockFrom.IsZero() && !slices.Contains(res.MockFrom, e.MockFrom):
			res.MockFrom = append(res.MockFrom, e.MockFrom)
		}
	}
	return res
}

// reviewed refuses in's units where in.Plans holds no reviewed plan of
// one, as the real Apply does: the plan file an apply applies, or the JSON
// a destroy's plan keeps, with no plan file beside it, each a regular
// file.
func reviewed(in terragrunt.ApplyInput) error {
	if in.Plans == "" {
		return nil
	}
	var missing []unit.Path
	for _, u := range in.Units {
		plan := terragrunt.SavedPlanOf(in.Plans, u.Path)
		ok := regular(plan.File)
		if in.Verb == config.VerbDestroy {
			_, fileErr := os.Lstat(plan.File)
			ok = regular(plan.JSON) && errors.Is(fileErr, os.ErrNotExist)
		}
		if !ok {
			missing = append(missing, u.Path)
		}
	}
	if len(missing) > 0 {
		return &terragrunt.UnreviewedError{Plans: in.Plans, Units: missing}
	}
	return nil
}

// save writes each unit's plan JSON, and a plan file beside it, in
// planDir, where the real plan saves them.
func save(planDir string, plans map[unit.Path][]byte) (map[unit.Path]terragrunt.SavedPlan, error) {
	saved := map[unit.Path]terragrunt.SavedPlan{}
	for _, u := range slices.SortedFunc(maps.Keys(plans), func(a, b unit.Path) int {
		return strings.Compare(a.String(), b.String())
	}) {
		plan := terragrunt.SavedPlanOf(planDir, u)
		if err := os.MkdirAll(filepath.Dir(plan.File), 0o700); err != nil {
			return nil, fmt.Errorf("terragrunttest: %w", err)
		}
		if err := os.WriteFile(plan.File, []byte("a saved plan of "+u.String()), 0o600); err != nil {
			return nil, fmt.Errorf("terragrunttest: %w", err)
		}
		if err := os.WriteFile(plan.JSON, plans[u], 0o600); err != nil {
			return nil, fmt.Errorf("terragrunttest: %w", err)
		}
		saved[u] = plan
	}
	return saved, nil
}

// clearPlans removes units' plan files and JSON in planDir, where there are any.
func clearPlans(planDir string, units []terragrunt.Unit) error {
	for _, u := range units {
		plan := terragrunt.SavedPlanOf(planDir, u.Path)
		for _, file := range []string{plan.File, plan.JSON} {
			if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("terragrunttest: %w", err)
			}
		}
	}
	return nil
}

// prune leaves in planDir only what plans give of units: each other plan
// file and JSON goes.
func prune(planDir string, units []terragrunt.Unit, plans map[unit.Path]terragrunt.SavedPlan) error {
	var gone []terragrunt.Unit
	for _, u := range units {
		plan, ok := plans[u.Path]
		switch {
		case !ok:
			gone = append(gone, u)
		case plan.File == "":
			if err := os.Remove(terragrunt.SavedPlanOf(planDir, u.Path).File); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("terragrunttest: %w", err)
			}
		}
	}
	return clearPlans(planDir, gone)
}

// regular reports whether path is a regular file.
func regular(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}
