package terragrunttest_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/terragrunt/terragrunttest"
	"github.com/leeovery/terrace/internal/testguard"
	"github.com/leeovery/terrace/internal/unit"
)

func TestMain(m *testing.M) { testguard.Main(m) }

func mustPath(t *testing.T, s string) unit.Path {
	t.Helper()
	p, err := unit.ParsePath(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// unitsOf are the units at paths, as Discover finds them.
func unitsOf(paths ...unit.Path) []terragrunt.Unit {
	units := make([]terragrunt.Unit, len(paths))
	for i, p := range paths {
		units[i] = terragrunt.Unit{Path: p}
	}
	return units
}

func succeeded(u unit.Path) terragrunt.Result {
	return terragrunt.Result{Unit: u, Status: terragrunt.StatusSucceeded}
}

func TestFakeAnswersWithTheToolsTerraceIsBuiltAgainst(t *testing.T) {
	fake := terragrunttest.New()
	a := mustPath(t, "acme-prod/a")

	tg, tgErr := fake.TerragruntVersion(t.Context(), "/infra")
	tools, toolsErr := fake.ToolVersions(t.Context(), "/infra", unitsOf(a))

	if tgErr != nil || tg.String() != "1.1.6" {
		t.Errorf("TerragruntVersion() = %s, %v, want 1.1.6", tg, tgErr)
	}
	if toolsErr != nil || len(tools) != 1 || tools[a].Tool != terragrunt.ToolOpenTofu || tools[a].Version.String() != "1.12.1" {
		t.Errorf("ToolVersions() = %+v, %v, want %s at OpenTofu 1.12.1", tools, toolsErr, a)
	}
}

func TestFakeAnswersTheVersionsItWasScriptedWith(t *testing.T) {
	fake := terragrunttest.New()
	refused := errors.New("refused")
	fake.SetTerragruntVersion(terragrunt.Version{}, refused)
	fake.SetToolVersions(nil, refused)

	_, tgErr := fake.TerragruntVersion(t.Context(), "/infra")
	_, toolsErr := fake.ToolVersions(t.Context(), "/infra", unitsOf(mustPath(t, "acme-prod/a")))

	if !errors.Is(tgErr, refused) || !errors.Is(toolsErr, refused) {
		t.Errorf("TerragruntVersion(), ToolVersions() = %v, %v, want the scripted refusal of each", tgErr, toolsErr)
	}
}

func TestFakeDiscoversAsScriptedAndRecordsWhatItWasAsked(t *testing.T) {
	fake := terragrunttest.New()
	want := unitsOf(mustPath(t, "acme-prod/a"))
	fake.SetDiscovery(want, nil)
	in := terragrunt.DiscoverInput{Target: mustPath(t, "acme-prod"), Flags: terragrunt.Flags{Affected: true}}

	got, err := fake.Discover(t.Context(), in)

	if err != nil || len(got) != 1 || got[0].Path != want[0].Path {
		t.Errorf("Discover() = %+v, %v, want %+v", got, err, want)
	}
	if asked := fake.Discovered(); len(asked) != 1 || asked[0].Target != in.Target || asked[0].Flags != in.Flags {
		t.Errorf("Discovered() = %+v, want %+v alone", asked, in)
	}
}

// As the real plan does, the fake saves each plan where Terragrunt lays it
// out, and gives the plans of the units whose plan succeeded.
func TestFakePlanSavesItsPlansWhereTheRealOneDoes(t *testing.T) {
	fake := terragrunttest.New()
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	fake.QueuePlan(terragrunttest.Run{
		Plans:   map[unit.Path][]byte{a: []byte(`{"format_version":"1.2"}`), b: []byte(`{}`)},
		Results: []terragrunt.Result{succeeded(a), {Unit: b, Status: terragrunt.StatusErrorIgnored}},
	})
	dir := t.TempDir()

	got, err := fake.Plan(t.Context(), terragrunt.PlanInput{Units: unitsOf(a, b), Dir: dir})

	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	want := terragrunt.SavedPlanOf(terragrunt.PlanDir(dir), a)
	if got.PlanDir != terragrunt.PlanDir(dir) || len(got.Plans) != 1 || got.Plans[a] != want {
		t.Fatalf("Plan() saved %v in %s, want %v alone in %s", got.Plans, got.PlanDir, want, terragrunt.PlanDir(dir))
	}
	if b, err := os.ReadFile(want.JSON); err != nil || string(b) != `{"format_version":"1.2"}` {
		t.Errorf("Plan() saved JSON %q, %v, want the scripted JSON", b, err)
	}
}

// A destroy's plan file goes, its JSON kept, as the real plan's does.
func TestFakePlanOfADestroyKeepsTheJSONAlone(t *testing.T) {
	fake := terragrunttest.New()
	a := mustPath(t, "acme-prod/a")
	fake.QueuePlan(terragrunttest.Run{Plans: map[unit.Path][]byte{a: []byte(`{}`)}, Results: []terragrunt.Result{succeeded(a)}})
	dir := t.TempDir()

	got, err := fake.Plan(t.Context(), terragrunt.PlanInput{Units: unitsOf(a), Dir: dir, Destroy: true})

	saved := terragrunt.SavedPlanOf(terragrunt.PlanDir(dir), a)
	_, fileErr := os.Stat(saved.File)
	if err != nil || got.Plans[a] != (terragrunt.SavedPlan{JSON: saved.JSON}) || !errors.Is(fileErr, os.ErrNotExist) {
		t.Errorf("Plan(destroy) = %+v, %v, its plan file %v, want its JSON alone", got.Plans, err, fileErr)
	}
}

func TestFakeStreamsTheEventsAndLogItWasScriptedWith(t *testing.T) {
	fake := terragrunttest.New()
	a := mustPath(t, "acme-prod/a")
	events := []terragrunt.Event{
		{Kind: terragrunt.EventOutput, Unit: a, Text: "No changes."},
		{Kind: terragrunt.EventText, Text: "summary"},
	}
	fake.QueueApply(terragrunttest.Run{Events: events, Results: []terragrunt.Result{succeeded(a)}})
	var got []terragrunt.Event
	var log bytes.Buffer

	_, err := fake.Apply(t.Context(), terragrunt.ApplyInput{
		Units: unitsOf(a), Events: func(e terragrunt.Event) { got = append(got, e) }, Log: &log,
		Verb: config.VerbApply,
	})

	if err != nil || !slices.Equal(got, events) || log.String() != "No changes.\nsummary\n" {
		t.Errorf("Apply() streamed %+v and logged %q, %v, want %+v and their lines", got, log.String(), err, events)
	}
}

// A unit's diagnostic and the mock outputs it read come from the events,
// as the real run's come from its log: never scripted apart.
func TestFakeReadsEachResultFromItsUnitsEvents(t *testing.T) {
	fake := terragrunttest.New()
	a, b, vpc := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b"), mustPath(t, "acme-prod/vpc")
	fake.QueuePlan(terragrunttest.Run{
		Events: []terragrunt.Event{
			{Kind: terragrunt.EventMockOutputs, Unit: a, MockFrom: vpc},
			{Kind: terragrunt.EventDiagnostic, Unit: b, Text: "Error: one"},
			{Kind: terragrunt.EventLog, Unit: b, Level: terragrunt.LevelError, Text: "Error: Unknown variable"},
			{Kind: terragrunt.EventLog, Level: terragrunt.LevelError, Text: "Run failed"},
		},
		Results: []terragrunt.Result{
			{Unit: a, Status: terragrunt.StatusSucceeded, Diagnostic: []string{"scripted apart"}},
			{Unit: b, Status: terragrunt.StatusFailed},
		},
	})

	got, err := fake.Plan(t.Context(), terragrunt.PlanInput{Units: unitsOf(a, b), Dir: t.TempDir()})

	if err != nil || len(got.Results) != 2 {
		t.Fatalf("Plan() = %+v, %v, want both units' results", got.Results, err)
	}
	ra, rb := got.Results[0], got.Results[1]
	if ra.Diagnostic != nil || !slices.Equal(ra.MockFrom, []unit.Path{vpc}) {
		t.Errorf("Plan() result of %s = %+v, want no diagnostic and %s's mock outputs", a, ra, vpc)
	}
	if want := []string{"Error: one", "Error: Unknown variable"}; !slices.Equal(rb.Diagnostic, want) || rb.MockFrom != nil {
		t.Errorf("Plan() result of %s = %+v, want the diagnostic %q", b, rb, want)
	}
}

// A unit of the run with no scripted result reads as not run, as the real
// run's does.
func TestFakeReadsAUnitWithNoResultAsNotRun(t *testing.T) {
	fake := terragrunttest.New()
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	fake.QueueApply(terragrunttest.Run{Results: []terragrunt.Result{succeeded(a)}})

	got, err := fake.Apply(t.Context(), terragrunt.ApplyInput{Units: unitsOf(a, b), Verb: config.VerbApply})

	if !errors.Is(err, terragrunt.ErrUnreported) || len(got.Results) != 2 || got.Results[1].Unit != b || got.Results[1].Status != terragrunt.StatusNotRun {
		t.Errorf("Apply() = %+v, %v, want %s not run and ErrUnreported", got.Results, err, b)
	}
}

// A run scripted with a plan or a result of a unit it doesn't run is the
// test's mistake, which the fake refuses, recording nothing.
func TestFakeRefusesARunScriptedForAUnitOutsideIt(t *testing.T) {
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	tests := []struct {
		name string
		run  terragrunttest.Run
	}{
		{"a plan", terragrunttest.Run{Plans: map[unit.Path][]byte{b: []byte(`{}`)}}},
		{"a result", terragrunttest.Run{Results: []terragrunt.Result{succeeded(b)}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := terragrunttest.New()
			fake.QueuePlan(tt.run)

			_, err := fake.Plan(t.Context(), terragrunt.PlanInput{Units: unitsOf(a), Dir: t.TempDir()})

			if !errors.Is(err, terragrunttest.ErrOutsideRun) || len(fake.Planned()) != 0 {
				t.Errorf("Plan(%s) scripted with %s = %v, recording %v, want ErrOutsideRun, nothing recorded", a, tt.name, err, fake.Planned())
			}
		})
	}
}

// The fake refuses what the real one refuses, before taking a scripted run.
func TestFakeRefusesWhatTheRealOneRefuses(t *testing.T) {
	a := terragrunt.RunInput{Units: unitsOf(mustPath(t, "acme-prod/a"))}
	tests := []struct {
		name string
		call func(*terragrunttest.Fake) error
		want error
	}{
		{"a plan of no units", func(f *terragrunttest.Fake) error {
			_, err := f.Plan(t.Context(), terragrunt.PlanInput{})
			return err
		}, terragrunt.ErrNothingToRun},
		{"an apply of no units", func(f *terragrunttest.Fake) error {
			_, err := f.Apply(t.Context(), terragrunt.ApplyInput{Verb: config.VerbApply})
			return err
		}, terragrunt.ErrNothingToRun},
		{"an apply of a plan", func(f *terragrunttest.Fake) error {
			_, err := f.Apply(t.Context(), terragrunt.ApplyInput{RunInput: a, Verb: config.VerbPlan})
			return err
		}, terragrunt.ErrNotAVerbToApply},
		{"a destroy from saved plans", func(f *terragrunttest.Fake) error {
			_, err := f.Apply(t.Context(), terragrunt.ApplyInput{RunInput: a, Verb: config.VerbDestroy, Plans: "/plans"})
			return err
		}, terragrunt.ErrDestroyFromPlans},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := terragrunttest.New()
			fake.QueuePlan(terragrunttest.Run{})
			fake.QueueApply(terragrunttest.Run{})

			err := tt.call(fake)

			if !errors.Is(err, tt.want) || len(fake.Planned())+len(fake.Applied()) != 0 {
				t.Errorf("%s = %v, want %v, nothing recorded", tt.name, err, tt.want)
			}
		})
	}
}

func TestFakeAnswersRunsInTheOrderTheyWereQueued(t *testing.T) {
	fake := terragrunttest.New()
	a := mustPath(t, "acme-prod/a")
	in := terragrunt.RunInput{Units: unitsOf(a)}
	first, second := errors.New("first"), errors.New("second")
	fake.QueueApply(terragrunttest.Run{Results: []terragrunt.Result{succeeded(a)}, Err: first})
	fake.QueueApply(terragrunttest.Run{Results: []terragrunt.Result{succeeded(a)}, Err: second})

	_, err1 := fake.Apply(t.Context(), terragrunt.ApplyInput{RunInput: in, Verb: config.VerbApply})
	_, err2 := fake.Apply(t.Context(), terragrunt.ApplyInput{RunInput: in, Verb: config.VerbDestroy})

	if !errors.Is(err1, first) || !errors.Is(err2, second) {
		t.Errorf("Apply() twice = %v, %v, want %v, %v", err1, err2, first, second)
	}
	if applied := fake.Applied(); len(applied) != 2 || applied[0].Verb != config.VerbApply || applied[1].Verb != config.VerbDestroy {
		t.Errorf("Applied() = %+v, want the apply, then the destroy", applied)
	}
}

func TestFakeRefusesARunItWasntScriptedFor(t *testing.T) {
	fake := terragrunttest.New()

	_, err := fake.Plan(t.Context(), terragrunt.PlanInput{Units: unitsOf(mustPath(t, "acme-prod/a"))})

	if !errors.Is(err, terragrunttest.ErrNotScripted) || len(fake.Planned()) != 0 {
		t.Errorf("Plan() unscripted = %v, recording %v, want ErrNotScripted, nothing recorded", err, fake.Planned())
	}
}

// A held run ends signalled when its context does, as the real one does.
func TestFakeHeldRunEndsSignalledAsItsContextEnds(t *testing.T) {
	fake := terragrunttest.New()
	a := mustPath(t, "acme-prod/a")
	fake.QueuePlan(terragrunttest.Run{
		Events:  []terragrunt.Event{{Kind: terragrunt.EventLog, Text: "holding"}},
		Hold:    make(chan struct{}),
		Results: []terragrunt.Result{succeeded(a)},
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	got, err := fake.Plan(ctx, terragrunt.PlanInput{
		Units: unitsOf(a), Dir: t.TempDir(), Events: func(terragrunt.Event) { cancel() }})

	if !got.Signalled || !errors.Is(err, context.Canceled) || len(got.Results) != 1 || got.Results[0].Unit != a {
		t.Errorf("Plan(held, cancelled) = %+v, %v, want signalled with its results, and context.Canceled", got, err)
	}
}

func TestFakeHeldRunEndsAsScriptedOnceReleased(t *testing.T) {
	fake := terragrunttest.New()
	a := mustPath(t, "acme-prod/a")
	hold := make(chan struct{})
	close(hold)
	failed := errors.New("failed")
	fake.QueueApply(terragrunttest.Run{Hold: hold, Results: []terragrunt.Result{succeeded(a)}, Err: failed})

	got, err := fake.Apply(t.Context(), terragrunt.ApplyInput{Units: unitsOf(a), Verb: config.VerbApply})

	if got.Signalled || !errors.Is(err, failed) {
		t.Errorf("Apply(released) = %+v, %v, want unsignalled and %v", got, err, failed)
	}
}

func TestFakeRefusesACallWhoseContextHasEnded(t *testing.T) {
	fake := terragrunttest.New()
	fake.QueuePlan(terragrunttest.Run{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := fake.Plan(ctx, terragrunt.PlanInput{Units: unitsOf(mustPath(t, "acme-prod/a"))})

	if !errors.Is(err, context.Canceled) || len(fake.Planned()) != 0 {
		t.Errorf("Plan(ended) = %v, recording %v, want context.Canceled, nothing recorded", err, fake.Planned())
	}
}
