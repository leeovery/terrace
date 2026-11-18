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

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// Run is a scripted run: what it streams and saves, then how it ends.
type Run struct {
	// Events are streamed to the run's Events, each text a line of its
	// Log, in order. A unit's results read their diagnostic and the mock
	// outputs it read from them, as the real run's do.
	Events []terragrunt.Event
	// Plans are each unit's plan JSON, saved by a plan where the real one
	// saves it, beside a plan file of its own.
	Plans map[unit.Path][]byte
	// Hold, where it's set, keeps the run going once its events are
	// streamed, until Hold closes or the run's context ends; a run whose
	// context ends first is signalled, as the real one is.
	Hold <-chan struct{}
	// Results are the units' results the run reports, their Diagnostic
	// and MockFrom read from Events. A unit of the run with none reads as
	// not run, as the real one's does.
	Results []terragrunt.Result
	// Err is the run's error, where it has one.
	Err error
}

// ErrNotScripted is returned, wrapped, for a call the test scripted no
// answer for.
var ErrNotScripted = errors.New("terragrunttest: nothing scripted")

// ErrOutsideRun is returned, wrapped, for a run scripted with a plan or a
// result of a unit it doesn't run.
var ErrOutsideRun = errors.New("terragrunttest: scripted for a unit outside the run")

// Fake answers from what its test scripted: the versions, one discovery,
// and plans and applies in the order they were queued. Its methods are
// safe to call from several goroutines.
type Fake struct {
	mu            sync.Mutex
	terragrunt    terragrunt.Version
	terragruntErr error
	tools         map[unit.Path]terragrunt.ToolVersion
	toolsErr      error
	discovery     []terragrunt.Unit
	discoverErr   error
	plans         []Run
	applies       []Run
	discovered    []terragrunt.DiscoverInput
	planned       []terragrunt.PlanInput
	applied       []terragrunt.ApplyInput
}

// New is a Fake at Terragrunt 1.1.6 whose units each run OpenTofu 1.12.1,
// with nothing else scripted.
func New() *Fake {
	tg, _ := terragrunt.ParseVersion("1.1.6") // a version that parses
	return &Fake{terragrunt: tg}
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

// SetDiscovery answers every Discover with units and err.
func (f *Fake) SetDiscovery(units []terragrunt.Unit, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.discovery, f.discoverErr = units, err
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
	return f.terragrunt, f.terragruntErr
}

// ToolVersions answers as SetToolVersions scripted, else with OpenTofu
// 1.12.1 for each of units.
func (f *Fake) ToolVersions(ctx context.Context, _ string, units []terragrunt.Unit) (map[unit.Path]terragrunt.ToolVersion, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tools != nil || f.toolsErr != nil {
		return maps.Clone(f.tools), f.toolsErr
	}
	tofu, _ := terragrunt.ParseVersion("1.12.1") // a version that parses
	tools := map[unit.Path]terragrunt.ToolVersion{}
	for _, u := range units {
		tools[u.Path] = terragrunt.ToolVersion{Tool: terragrunt.ToolOpenTofu, Version: tofu}
	}
	return tools, nil
}

// Discover answers as SetDiscovery scripted, and records in.
func (f *Fake) Discover(ctx context.Context, in terragrunt.DiscoverInput) ([]terragrunt.Unit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.discovered = append(f.discovered, in)
	return slices.Clone(f.discovery), f.discoverErr
}

// Plan runs the next scripted plan, saving its plans under in.Dir/plans
// as the real one lays them out, and records in. As the real one does, it
// gives the plans of the units whose plan succeeded, a destroy's JSON
// alone.
func (f *Fake) Plan(ctx context.Context, in terragrunt.PlanInput) (terragrunt.Outcome, error) {
	if len(in.Units) == 0 {
		return terragrunt.Outcome{}, terragrunt.ErrNothingToRun
	}
	r, err := f.next(ctx, &f.plans, in.RunInput, func() { f.planned = append(f.planned, in) })
	if err != nil {
		return terragrunt.Outcome{}, fmt.Errorf("plan: %w", err)
	}
	planDir := terragrunt.PlanDir(in.Dir)
	saved, err := save(planDir, r.Plans)
	if err != nil {
		return terragrunt.Outcome{}, err
	}
	o, err := run(ctx, in.RunInput, r)
	o.PlanDir, o.Plans = planDir, map[unit.Path]terragrunt.SavedPlan{}
	for _, res := range o.Results {
		plan, ok := saved[res.Unit]
		if !ok || res.Status != terragrunt.StatusSucceeded {
			continue
		}
		if in.Destroy {
			if rmErr := os.Remove(plan.File); rmErr != nil {
				return o, fmt.Errorf("terragrunttest: %w", rmErr)
			}
			plan.File = ""
		}
		o.Plans[res.Unit] = plan
	}
	return o, err
}

// Apply runs the next scripted apply, and records in. It refuses what the
// real one refuses: no units, a verb other than apply or destroy, and a
// destroy from saved plans.
func (f *Fake) Apply(ctx context.Context, in terragrunt.ApplyInput) (terragrunt.Outcome, error) {
	switch {
	case in.Verb != config.VerbApply && in.Verb != config.VerbDestroy:
		return terragrunt.Outcome{}, fmt.Errorf("apply %q: %w", in.Verb, terragrunt.ErrNotAVerbToApply)
	case in.Verb == config.VerbDestroy && in.Plans != "":
		return terragrunt.Outcome{}, fmt.Errorf("destroy from %s: %w", in.Plans, terragrunt.ErrDestroyFromPlans)
	case len(in.Units) == 0:
		return terragrunt.Outcome{}, terragrunt.ErrNothingToRun
	}
	r, err := f.next(ctx, &f.applies, in.RunInput, func() { f.applied = append(f.applied, in) })
	if err != nil {
		return terragrunt.Outcome{}, fmt.Errorf("apply: %w", err)
	}
	return run(ctx, in.RunInput, r)
}

// Discovered are the discoveries asked for, in order.
func (f *Fake) Discovered() []terragrunt.DiscoverInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.discovered)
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
// the call; or is ctx's error, or ErrNotScripted where the queue is empty.
func (f *Fake) next(ctx context.Context, queue *[]Run, in terragrunt.RunInput, record func()) (Run, error) {
	if err := ctx.Err(); err != nil {
		return Run{}, err
	}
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

// run streams r's events into in, holds where r says, and ends as r does,
// or signalled where ctx ends while it holds.
func run(ctx context.Context, in terragrunt.RunInput, r Run) (terragrunt.Outcome, error) {
	for _, e := range r.Events {
		if in.Events != nil {
			in.Events(e)
		}
		if in.Log != nil {
			_, _ = io.WriteString(in.Log, e.Text+"\n") // a test's log takes what it's given
		}
	}
	results, unreported := resultsOf(r, in.Units)
	o := terragrunt.Outcome{Results: results}
	if r.Hold != nil {
		select {
		case <-r.Hold:
		case <-ctx.Done():
			o.Signalled = true
			return o, ctx.Err()
		}
	}
	return o, errors.Join(r.Err, unreported)
}

// resultsOf are r's results, each read from r's events, then a
// StatusNotRun for each of units r gives none, with
// terragrunt.ErrUnreported, as the real run's are.
func resultsOf(r Run, units []terragrunt.Unit) ([]terragrunt.Result, error) {
	results := make([]terragrunt.Result, len(r.Results))
	for i, res := range r.Results {
		results[i] = readFrom(res, r.Events)
	}
	var missing []string
	for _, u := range units {
		if !slices.ContainsFunc(results, func(res terragrunt.Result) bool { return res.Unit == u.Path }) {
			results = append(results, terragrunt.Result{Unit: u.Path, Status: terragrunt.StatusNotRun})
			missing = append(missing, u.Path.String())
		}
	}
	if len(missing) > 0 {
		return results, fmt.Errorf("terragrunttest: %w: %s", terragrunt.ErrUnreported, strings.Join(missing, ", "))
	}
	return results, nil
}

// readFrom is res with its unit's diagnostic and the mock outputs it read
// taken from events, as the real run takes them from its log: the lines
// of the unit's stderr and of Terragrunt's errors about it.
func readFrom(res terragrunt.Result, events []terragrunt.Event) terragrunt.Result {
	res.Diagnostic, res.MockFrom = nil, nil
	for _, e := range events {
		if e.Unit != res.Unit {
			continue
		}
		switch {
		case e.Kind == terragrunt.EventDiagnostic, e.Kind == terragrunt.EventLog && e.Level == terragrunt.LevelError:
			res.Diagnostic = append(res.Diagnostic, e.Text)
		case e.Kind == terragrunt.EventMockOutputs && !slices.Contains(res.MockFrom, e.MockFrom):
			res.MockFrom = append(res.MockFrom, e.MockFrom)
		}
	}
	return res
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
