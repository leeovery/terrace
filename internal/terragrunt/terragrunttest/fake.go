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

	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// Run is a scripted run: what it streams and saves, then how it ends.
type Run struct {
	// Events are streamed to the run's Events, each text a line of its
	// Log, in order.
	Events []terragrunt.Event
	// Plans are each unit's plan JSON, saved by a plan where the real one
	// saves it, beside a plan file of its own.
	Plans map[unit.Path][]byte
	// Hold, where it's set, keeps the run going once its events are
	// streamed, until Hold closes or the run's context ends; a run whose
	// context ends first is signalled, as the real one is.
	Hold <-chan struct{}
	// Results are the units' results the run reports.
	Results []terragrunt.Result
	// Err is the run's error, where it has one.
	Err error
}

// ErrNotScripted is returned, wrapped, for a call the test scripted no
// answer for.
var ErrNotScripted = errors.New("terragrunttest: nothing scripted")

// Fake answers from what its test scripted: one versions answer, one
// discovery, and plans and applies in the order they were queued. Its
// methods are safe to call from several goroutines.
type Fake struct {
	mu          sync.Mutex
	versions    terragrunt.Versions
	versionsErr error
	discovery   []terragrunt.Unit
	discoverErr error
	plans       []Run
	applies     []Run
	discovered  []terragrunt.DiscoverInput
	planned     []terragrunt.PlanInput
	applied     []terragrunt.ApplyInput
}

// New is a Fake whose tools are at Terragrunt 1.1.6 and OpenTofu 1.12.1,
// with nothing else scripted.
func New() *Fake {
	tg, _ := terragrunt.ParseVersion("1.1.6")    // a version that parses
	tofu, _ := terragrunt.ParseVersion("1.12.1") // as above
	return &Fake{versions: terragrunt.Versions{Terragrunt: tg, Tool: terragrunt.ToolOpenTofu, ToolVersion: tofu}}
}

// SetVersions answers Versions with v and err.
func (f *Fake) SetVersions(v terragrunt.Versions, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.versions, f.versionsErr = v, err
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

// Versions answers as SetVersions scripted.
func (f *Fake) Versions(ctx context.Context, _ string) (terragrunt.Versions, error) {
	if err := ctx.Err(); err != nil {
		return terragrunt.Versions{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.versions, f.versionsErr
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
// as the real one lays them out, and records in.
func (f *Fake) Plan(ctx context.Context, in terragrunt.PlanInput) (terragrunt.Outcome, error) {
	r, err := f.next(ctx, &f.plans, func() { f.planned = append(f.planned, in) })
	if err != nil {
		return terragrunt.Outcome{}, fmt.Errorf("plan: %w", err)
	}
	planDir := terragrunt.PlanDir(in.Dir)
	saved, err := save(planDir, r.Plans)
	if err != nil {
		return terragrunt.Outcome{}, err
	}
	o, err := run(ctx, in.RunInput, r)
	o.PlanDir, o.Plans = planDir, saved
	return o, err
}

// Apply runs the next scripted apply, and records in.
func (f *Fake) Apply(ctx context.Context, in terragrunt.ApplyInput) (terragrunt.Outcome, error) {
	r, err := f.next(ctx, &f.applies, func() { f.applied = append(f.applied, in) })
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

// next takes the first run of queue and records the call, or is ctx's
// error, or ErrNotScripted where the queue is empty.
func (f *Fake) next(ctx context.Context, queue *[]Run, record func()) (Run, error) {
	if err := ctx.Err(); err != nil {
		return Run{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(*queue) == 0 {
		return Run{}, ErrNotScripted
	}
	r := (*queue)[0]
	*queue = (*queue)[1:]
	record()
	return r, nil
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
	o := terragrunt.Outcome{Results: slices.Clone(r.Results)}
	if r.Hold != nil {
		select {
		case <-r.Hold:
		case <-ctx.Done():
			o.Signalled = true
			return o, ctx.Err()
		}
	}
	return o, r.Err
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
