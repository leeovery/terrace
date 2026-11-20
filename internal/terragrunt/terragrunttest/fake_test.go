package terragrunttest_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/runner"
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

// logFile is a run's log in a folder of the test's own, open to append as
// a run's record opens it.
func logFile(t *testing.T) *os.File {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(t.TempDir(), "log"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

func succeeded(u unit.Path) terragrunt.Result {
	return terragrunt.Result{Unit: u, Status: terragrunt.StatusSucceeded}
}

func TestFakeAnswersWithTheToolsTerraceIsBuiltAgainst(t *testing.T) {
	fake := terragrunttest.New()
	a := mustPath(t, "acme-prod/a")

	tg, tgErr := fake.TerragruntVersion(t.Context(), "/infra")
	tools, toolsErr := fake.ToolVersions(t.Context(), terragrunt.RunInput{Root: "/infra", Units: unitsOf(a)})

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
	_, toolsErr := fake.ToolVersions(t.Context(), terragrunt.RunInput{Root: "/infra", Units: unitsOf(mustPath(t, "acme-prod/a"))})

	if !errors.Is(tgErr, refused) || !errors.Is(toolsErr, refused) {
		t.Errorf("TerragruntVersion(), ToolVersions() = %v, %v, want the scripted refusal of each", tgErr, toolsErr)
	}
}

func TestFakeDiscoversAsScriptedAndRecordsWhatItWasAsked(t *testing.T) {
	fake := terragrunttest.New()
	a, gone := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/gone")
	scripted := terragrunt.Discovery{Units: unitsOf(a), Removed: []unit.Path{gone}}
	fake.SetDiscovery(scripted, nil)
	scripted.Units[0].Path, scripted.Removed[0] = gone, a
	in := terragrunt.DiscoverInput{Target: mustPath(t, "acme-prod"), Flags: terragrunt.Flags{Affected: true}}

	got, err := fake.Discover(t.Context(), in)

	if err != nil || len(got.Units) != 1 || got.Units[0].Path != a || !slices.Equal(got.Removed, []unit.Path{gone}) {
		t.Errorf("Discover() = %+v, %v, want %s to run and %s removed, whatever the script's slices hold since", got, err, a, gone)
	}
	if asked := fake.Discovered(); len(asked) != 1 || asked[0].Target != in.Target || asked[0].Flags != in.Flags {
		t.Errorf("Discovered() = %+v, want %+v alone", asked, in)
	}
	got.Units[0].Path = gone
	if again, _ := fake.Discover(t.Context(), in); again.Units[0].Path != a {
		t.Errorf("Discover() again = %+v, want %s, whatever the last answer's slices hold since", again, a)
	}
}

func TestFakeValidatesAsScriptedAndRecordsWhatItWasAsked(t *testing.T) {
	fake := terragrunttest.New()
	unreadable := errors.New("unreadable")
	fake.SetValidation(unreadable)
	in := terragrunt.RunInput{Root: "/infra", Units: unitsOf(mustPath(t, "acme-prod/a")), Profile: "acme-prod"}

	err := fake.Validate(t.Context(), in)

	if asked := fake.Validated(); !errors.Is(err, unreadable) || len(asked) != 1 || asked[0].Profile != in.Profile {
		t.Errorf("Validate() = %v, recording %+v, want the scripted refusal, %+v recorded", err, asked, in)
	}
}

// The fake keeps the calls made of it in order, as the engine makes them.
func TestFakeKeepsTheCallsInOrder(t *testing.T) {
	fake := terragrunttest.New()
	a := mustPath(t, "acme-prod/a")
	fake.SetDiscovery(terragrunt.Discovery{Units: unitsOf(a)}, nil)
	fake.QueuePlan(terragrunttest.Run{Results: []terragrunt.Result{succeeded(a)}})
	in := terragrunt.RunInput{Root: "/infra", Units: unitsOf(a), Dir: t.TempDir(), LogFile: logFile(t)}

	_, _ = fake.TerragruntVersion(t.Context(), "/infra")
	_, _ = fake.Discover(t.Context(), terragrunt.DiscoverInput{Target: a})
	_ = fake.Validate(t.Context(), in)
	_, _ = fake.ToolVersions(t.Context(), in)
	_, _ = fake.Plan(t.Context(), terragrunt.PlanInput{RunInput: in})

	want := []string{
		terragrunttest.CallTerragruntVersion, terragrunttest.CallDiscover, terragrunttest.CallValidate,
		terragrunttest.CallToolVersions, terragrunttest.CallPlan,
	}
	if got := fake.Calls(); !slices.Equal(got, want) {
		t.Errorf("Calls() = %q, want %q", got, want)
	}
}

// An exclude block leaves a unit out of the commands it names, as
// Terragrunt checks it against each: a run of one reports it excluded,
// and a unit left out of version runs has no tool's version.
func TestFakeExcludesAUnitFromTheCommandsItsBlockNames(t *testing.T) {
	a, b, c := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b"), mustPath(t, "acme-prod/c")
	fake := terragrunttest.New()
	fake.Exclude("plan", b)
	fake.Exclude("all", c)
	fake.QueuePlan(terragrunttest.Run{Results: []terragrunt.Result{succeeded(a), succeeded(b)}})
	in := terragrunt.RunInput{Units: unitsOf(a, b, c), Dir: t.TempDir(), LogFile: logFile(t)}

	planned, err := fake.Plan(t.Context(), terragrunt.PlanInput{RunInput: in})
	tools, toolsErr := fake.ToolVersions(t.Context(), in)

	if err != nil || len(planned.Results) != 3 {
		t.Fatalf("Plan() = %+v, %v, want a result of each", planned.Results, err)
	}
	for _, r := range planned.Results[1:] {
		if r.Status != terragrunt.StatusExcluded || r.Reason != terragrunt.ReasonExcludeBlock {
			t.Errorf("Plan() result of %s = %s for %q, want excluded by its exclude block", r.Unit, r.Status, r.Reason)
		}
	}
	if _, hasC := tools[c]; toolsErr != nil || len(tools) != 2 || hasC {
		t.Errorf("ToolVersions() = %v, %v, want a's and b's alone", tools, toolsErr)
	}
}

// Each run's Removed is what cleaning the environment for its profile
// takes out, as the real run's is.
func TestFakeRemovesWhatTheRealOneRemoves(t *testing.T) {
	fake := terragrunttest.New()
	a := mustPath(t, "acme-prod/a")
	fake.SetEnviron([]string{"PATH=/bin", "AWS_ACCESS_KEY_ID=AKIA", "TG_FILTER=./b"})
	fake.QueueApply(terragrunttest.Run{Results: []terragrunt.Result{succeeded(a)}})

	got, err := fake.Apply(t.Context(), terragrunt.ApplyInput{Units: unitsOf(a), Profile: "acme-prod", Verb: config.VerbApply, LogFile: logFile(t)})

	if want := []string{"AWS_ACCESS_KEY_ID", "TG_FILTER"}; err != nil || !slices.Equal(got.Removed, want) {
		t.Errorf("Apply() removed %q, %v, want %q", got.Removed, err, want)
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

	got, err := fake.Plan(t.Context(), terragrunt.PlanInput{Units: unitsOf(a, b), Dir: dir, LogFile: logFile(t)})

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

// A plan's folder holds the plans it gives alone, as the real one's does:
// one an earlier plan left, and one of a unit whose plan didn't succeed,
// are gone.
func TestFakePlanLeavesTheReviewedPlansAlone(t *testing.T) {
	fake := terragrunttest.New()
	a, b, c := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b"), mustPath(t, "acme-prod/c")
	fake.QueuePlan(terragrunttest.Run{
		Plans:   map[unit.Path][]byte{a: []byte(`{}`), b: []byte(`{}`)},
		Results: []terragrunt.Result{succeeded(a), {Unit: b, Status: terragrunt.StatusFailed}, succeeded(c)},
	})
	dir := t.TempDir()
	earlier := terragrunt.SavedPlanOf(terragrunt.PlanDir(dir), c)
	for _, f := range []string{earlier.File, earlier.JSON} {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	got, err := fake.Plan(t.Context(), terragrunt.PlanInput{Units: unitsOf(a, b, c), Dir: dir, LogFile: logFile(t)})

	if _, ok := got.Plans[a]; err != nil || len(got.Plans) != 1 || !ok {
		t.Errorf("Plan() = %v, %v, want %s's plan alone", got.Plans, err, a)
	}
	for _, u := range []unit.Path{b, c} {
		saved := terragrunt.SavedPlanOf(got.PlanDir, u)
		if _, fileErr := os.Stat(saved.File); !errors.Is(fileErr, os.ErrNotExist) {
			t.Errorf("Plan() left %s's plan file, %v, want it gone", u, fileErr)
		}
		if _, jsonErr := os.Stat(saved.JSON); !errors.Is(jsonErr, os.ErrNotExist) {
			t.Errorf("Plan() left %s's plan JSON, %v, want it gone", u, jsonErr)
		}
	}
}

// An apply, or a destroy, from a plan runs the units it reviewed alone,
// as the real one does: one it holds no plan of is refused before
// anything runs.
func TestFakeRunsOnlyWhatItsPlanReviewed(t *testing.T) {
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	for _, verb := range []config.Verb{config.VerbApply, config.VerbDestroy} {
		t.Run(string(verb), func(t *testing.T) {
			fake := terragrunttest.New()
			fake.QueuePlan(terragrunttest.Run{
				Plans:   map[unit.Path][]byte{a: []byte(`{}`), b: []byte(`{}`)},
				Results: []terragrunt.Result{succeeded(a), {Unit: b, Status: terragrunt.StatusFailed}},
			})
			fake.QueueApply(terragrunttest.Run{Results: []terragrunt.Result{succeeded(a)}})
			plan, err := fake.Plan(t.Context(), terragrunt.PlanInput{Units: unitsOf(a, b), Dir: t.TempDir(), Destroy: verb == config.VerbDestroy, LogFile: logFile(t)})
			if err != nil {
				t.Fatal(err)
			}

			_, refused := fake.Apply(t.Context(), terragrunt.ApplyInput{Units: unitsOf(a, b), Verb: verb, Plans: plan.PlanDir, LogFile: logFile(t)})
			_, err = fake.Apply(t.Context(), terragrunt.ApplyInput{Units: unitsOf(a), Verb: verb, Plans: plan.PlanDir, LogFile: logFile(t)})

			if e, ok := errors.AsType[*terragrunt.UnreviewedError](refused); !ok || !slices.Equal(e.Units, []unit.Path{b}) {
				t.Errorf("Apply(%s of a and b) = %v, want an UnreviewedError of b", verb, refused)
			}
			if applied := fake.Applied(); err != nil || len(applied) != 1 {
				t.Errorf("Apply(%s of a) = %v, recording %d, want it run, the refused run unrecorded", verb, err, len(applied))
			}
		})
	}
}

// A destroy's plan file goes, its JSON kept, as the real plan's does.
func TestFakePlanOfADestroyKeepsTheJSONAlone(t *testing.T) {
	fake := terragrunttest.New()
	a := mustPath(t, "acme-prod/a")
	fake.QueuePlan(terragrunttest.Run{Plans: map[unit.Path][]byte{a: []byte(`{}`)}, Results: []terragrunt.Result{succeeded(a)}})
	dir := t.TempDir()

	got, err := fake.Plan(t.Context(), terragrunt.PlanInput{Units: unitsOf(a), Dir: dir, Destroy: true, LogFile: logFile(t)})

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
	var held []string
	log := logFile(t)
	streamed := func(e terragrunt.Event) {
		got = append(got, e)
		logged, err := os.ReadFile(log.Name())
		if err != nil {
			t.Error(err)
		}
		held = append(held, string(logged))
	}

	_, err := fake.Apply(t.Context(), terragrunt.ApplyInput{Units: unitsOf(a), Events: streamed, LogFile: log, Verb: config.VerbApply})

	if err != nil || !slices.Equal(got, events) {
		t.Errorf("Apply() = %v, streaming %+v, want nil and %+v", err, got, events)
	}
	if want := []string{"No changes.\n", "No changes.\nsummary\n"}; !slices.Equal(held, want) {
		t.Errorf("Apply()'s log held %q as each event was streamed, want %q: each line written before its event", held, want)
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

	got, err := fake.Plan(t.Context(), terragrunt.PlanInput{Units: unitsOf(a, b), Dir: t.TempDir(), LogFile: logFile(t)})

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

	got, err := fake.Apply(t.Context(), terragrunt.ApplyInput{Units: unitsOf(a, b), Verb: config.VerbApply, LogFile: logFile(t)})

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

			_, err := fake.Plan(t.Context(), terragrunt.PlanInput{Units: unitsOf(a), Dir: t.TempDir(), LogFile: logFile(t)})

			if !errors.Is(err, terragrunttest.ErrOutsideRun) || len(fake.Planned()) != 0 {
				t.Errorf("Plan(%s) scripted with %s = %v, recording %v, want ErrOutsideRun, nothing recorded", a, tt.name, err, fake.Planned())
			}
		})
	}
}

// The fake refuses what the real one refuses, before taking a scripted run.
func TestFakeRefusesWhatTheRealOneRefuses(t *testing.T) {
	a := terragrunt.RunInput{Units: unitsOf(mustPath(t, "acme-prod/a")), LogFile: logFile(t)}
	tests := []struct {
		name string
		call func(*terragrunttest.Fake) error
		want error
	}{
		{"a plan of no units", func(f *terragrunttest.Fake) error {
			_, err := f.Plan(t.Context(), terragrunt.PlanInput{LogFile: logFile(t)})
			return err
		}, terragrunt.ErrNothingToRun},
		{"an apply of no units", func(f *terragrunttest.Fake) error {
			_, err := f.Apply(t.Context(), terragrunt.ApplyInput{Verb: config.VerbApply, LogFile: logFile(t)})
			return err
		}, terragrunt.ErrNothingToRun},
		{"an apply of a plan", func(f *terragrunttest.Fake) error {
			_, err := f.Apply(t.Context(), terragrunt.ApplyInput{RunInput: a, Verb: config.VerbPlan})
			return err
		}, terragrunt.ErrNotAVerbToApply},
		{"a plan with no log file", func(f *terragrunttest.Fake) error {
			_, err := f.Plan(t.Context(), terragrunt.PlanInput{Units: a.Units, Dir: t.TempDir()})
			return err
		}, terragrunt.ErrNoLogFile},
		{"an apply with no log file", func(f *terragrunttest.Fake) error {
			_, err := f.Apply(t.Context(), terragrunt.ApplyInput{Units: a.Units, Verb: config.VerbApply})
			return err
		}, terragrunt.ErrNoLogFile},
		{"a validation of no units", func(f *terragrunttest.Fake) error {
			return f.Validate(t.Context(), terragrunt.RunInput{})
		}, terragrunt.ErrNothingToRun},
		{"a check of no units' tools", func(f *terragrunttest.Fake) error {
			_, err := f.ToolVersions(t.Context(), terragrunt.RunInput{})
			return err
		}, terragrunt.ErrNothingToRun},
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

// The fake refuses, as the real one does, a destroy's plan its arguments
// narrow, a plan asking for the detailed exit code, a plan in a folder
// that isn't an absolute path, a destroy from an apply's plan, which keeps
// its plan files, and an apply from a plan whose plan file is no regular
// file.
func TestFakeRefusesWhatTheRealOneRefusesOfItsFolders(t *testing.T) {
	a := mustPath(t, "acme-prod/a")
	applyPlans := terragrunt.PlanDir(t.TempDir())
	for _, f := range []string{terragrunt.SavedPlanOf(applyPlans, a).File, terragrunt.SavedPlanOf(applyPlans, a).JSON} {
		writeFile(t, f)
	}
	linkedPlans := terragrunt.PlanDir(t.TempDir())
	linked := terragrunt.SavedPlanOf(linkedPlans, a)
	writeFile(t, linked.JSON)
	if err := os.Symlink(terragrunt.SavedPlanOf(applyPlans, a).File, linked.File); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		call func(*terragrunttest.Fake) error
		want func(error) bool
	}{
		{"a destroy's plan narrowed", func(f *terragrunttest.Fake) error {
			_, err := f.Plan(t.Context(), terragrunt.PlanInput{Units: unitsOf(a), Dir: t.TempDir(), Destroy: true, Args: []string{"-target=x"}, LogFile: logFile(t)})
			return err
		}, func(err error) bool { _, ok := errors.AsType[*terragrunt.NarrowedDestroyError](err); return ok }},
		{"a plan given arguments that change its reading", func(f *terragrunttest.Fake) error {
			_, err := f.Plan(t.Context(), terragrunt.PlanInput{Units: unitsOf(a), Dir: t.TempDir(), Args: []string{"-json"}, LogFile: logFile(t)})
			return err
		}, func(err error) bool { _, ok := errors.AsType[*terragrunt.PlanArgsError](err); return ok }},
		{"an apply from a linked plan file", func(f *terragrunttest.Fake) error {
			_, err := f.Apply(t.Context(), terragrunt.ApplyInput{Units: unitsOf(a), Verb: config.VerbApply, Plans: linkedPlans, LogFile: logFile(t)})
			return err
		}, func(err error) bool { _, ok := errors.AsType[*terragrunt.UnreviewedError](err); return ok }},
		{"a plan in a relative folder", func(f *terragrunttest.Fake) error {
			_, err := f.Plan(t.Context(), terragrunt.PlanInput{Units: unitsOf(a), Dir: "run", LogFile: logFile(t)})
			return err
		}, func(err error) bool { _, ok := errors.AsType[*terragrunt.FolderError](err); return ok }},
		{"a destroy from an apply's plan", func(f *terragrunttest.Fake) error {
			_, err := f.Apply(t.Context(), terragrunt.ApplyInput{Units: unitsOf(a), Verb: config.VerbDestroy, Plans: applyPlans, LogFile: logFile(t)})
			return err
		}, func(err error) bool { _, ok := errors.AsType[*terragrunt.UnreviewedError](err); return ok }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := terragrunttest.New()
			fake.QueuePlan(terragrunttest.Run{})
			fake.QueueApply(terragrunttest.Run{})

			err := tt.call(fake)

			if !tt.want(err) || len(fake.Planned())+len(fake.Applied()) != 0 {
				t.Errorf("%s = %v, want it refused, nothing recorded", tt.name, err)
			}
		})
	}
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// The fake finds the discovery's units again under the run's own
// environment, or those scripted, and refuses units other than those the
// run was settled on, as the real one does.
func TestFakeRediscoversAsScriptedAndRecordsWhatItWasAsked(t *testing.T) {
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	fake := terragrunttest.New()
	fake.SetDiscovery(terragrunt.Discovery{Units: unitsOf(a)}, nil)
	in := terragrunt.RediscoverInput{Profile: "acme-prod", Found: []unit.Path{a}}

	same, sameErr := fake.Rediscover(t.Context(), in)
	fake.SetRediscovery(unitsOf(a, b), nil)
	_, changedErr := fake.Rediscover(t.Context(), in)

	if sameErr != nil || len(same) != 1 || same[0].Path != a {
		t.Errorf("Rediscover() = %v, %v, want the discovery's units", same, sameErr)
	}
	if e, ok := errors.AsType[*terragrunt.ChangedUnitsError](changedErr); !ok || !slices.Equal(e.Added, []unit.Path{b}) {
		t.Errorf("Rediscover() finding b besides = %v, want a ChangedUnitsError adding b", changedErr)
	}
	if got := fake.Rediscovered(); len(got) != 2 || got[0].Profile != "acme-prod" ||
		!slices.Equal(fake.Calls(), []string{terragrunttest.CallRediscover, terragrunttest.CallRediscover}) {
		t.Errorf("Rediscovered() = %+v, Calls() = %q, want both recorded", got, fake.Calls())
	}
}

// A run whose context ends as its events stream, held or not, ends
// signalled, with the context's error, as the real one does: the units it
// gives no result may have run, so read unknown.
func TestFakeRunEndsSignalledWhereItsContextEnded(t *testing.T) {
	released := make(chan struct{})
	close(released)
	for _, hold := range []<-chan struct{}{nil, released} {
		t.Run(fmt.Sprintf("held %v", hold != nil), func(t *testing.T) {
			fake := terragrunttest.New()
			a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
			fake.QueueApply(terragrunttest.Run{
				Events:  []terragrunt.Event{{Kind: terragrunt.EventLog, Text: "applying"}},
				Hold:    hold,
				Results: []terragrunt.Result{succeeded(a)},
				Err:     errors.New("scripted"),
			})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var interrupts int

			got, err := fake.Apply(ctx, terragrunt.ApplyInput{
				Units: unitsOf(a, b), Events: func(terragrunt.Event) { cancel() }, OnInterrupt: func() { interrupts++ },
				Verb: config.VerbApply, LogFile: logFile(t)})

			if !got.Signalled || !errors.Is(err, context.Canceled) || errors.Is(err, terragrunt.ErrUnreported) || interrupts != 1 {
				t.Errorf("Apply(cancelled as it streams) = signalled %v, %v, calling OnInterrupt %d times; want signalled and context.Canceled alone, calling it once",
					got.Signalled, err, interrupts)
			}
			if len(got.Results) != 2 || got.Results[1].Status != terragrunt.StatusUnknown {
				t.Errorf("Apply(cancelled as it streams) = %+v, want %s unknown", got.Results, b)
			}
		})
	}
}

// A run whose context ends as it's held is interrupted, as the real one
// is, its OnInterrupt called once, before what it says as it's
// interrupted; one that runs to its end isn't.
func TestFakeRunCallsOnInterruptWhereItsContextEndsAsItsHeld(t *testing.T) {
	for _, interrupted := range []bool{true, false} {
		t.Run(fmt.Sprintf("interrupted %v", interrupted), func(t *testing.T) {
			fake := terragrunttest.New()
			a := mustPath(t, "acme-prod/a")
			hold := make(chan struct{})
			applying, stopping := terragrunt.Event{Kind: terragrunt.EventLog, Text: "applying"}, terragrunt.Event{Kind: terragrunt.EventLog, Text: "stopping"}
			fake.QueueApply(terragrunttest.Run{
				Events: []terragrunt.Event{applying}, Hold: hold, Interrupted: []terragrunt.Event{stopping},
				Results: []terragrunt.Result{succeeded(a)},
			})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			end := map[bool]func(){true: cancel, false: func() { close(hold) }}[interrupted]
			var calls int
			var saidFirst bool
			events := func(e terragrunt.Event) {
				saidFirst = saidFirst || e == stopping && calls == 0
				if e == applying {
					end()
				}
			}

			_, _ = fake.Apply(ctx, terragrunt.ApplyInput{
				Units: unitsOf(a), Events: events, OnInterrupt: func() { calls++ },
				Verb: config.VerbApply, LogFile: logFile(t)})

			if want := map[bool]int{true: 1, false: 0}[interrupted]; calls != want || saidFirst {
				t.Errorf("Apply() called OnInterrupt %d times, after what it says as it's interrupted %v; want %d, before it", calls, saidFirst, want)
			}
		})
	}
}

// A plan clears its folder before it checks its context, as the real one
// does.
func TestFakePlanClearsItsFolderBeforeCheckingItsContext(t *testing.T) {
	fake := terragrunttest.New()
	dir := t.TempDir()
	stray := filepath.Join(terragrunt.PlanDir(dir), "acme-prod", "a", "tfplan.tfplan")
	writeFile(t, stray)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	got, err := fake.Plan(ctx, terragrunt.PlanInput{Units: unitsOf(mustPath(t, "acme-prod/a")), Dir: dir, LogFile: logFile(t)})

	if _, statErr := os.Stat(stray); !got.Signalled || !errors.Is(err, context.Canceled) || !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("Plan(cancelled) = signalled %v, %v, the earlier plan there %v, want signalled, context.Canceled, and it gone", got.Signalled, err, statErr)
	}
}

// What a run's outcome says beyond its results is scriptable: processes
// left running, which leave the units it gives no result unknown, a stale
// plan, and a mock read outside the root, read from the events. Its ids
// are handed over as it starts.
func TestFakeScriptsWhatTheOutcomeSays(t *testing.T) {
	fake := terragrunttest.New()
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	started := runner.Started{Pid: 4242, Group: 4242}
	fake.QueueApply(terragrunttest.Run{
		Started: started,
		Events: []terragrunt.Event{
			{Kind: terragrunt.EventMockOutputs, Unit: a, MockOutside: "/srv/shared/net"},
			{Kind: terragrunt.EventDiagnostic, Unit: a, Text: "Error: Saved plan is stale"},
		},
		Results: []terragrunt.Result{{Unit: a, Status: terragrunt.StatusFailed}},
		Left:    true,
	})
	var ids []runner.Started

	got, err := fake.Apply(t.Context(), terragrunt.ApplyInput{
		Units: unitsOf(a, b), OnStart: func(s runner.Started) { ids = append(ids, s) }, Verb: config.VerbApply, LogFile: logFile(t)})

	if err != nil || !got.Left || !slices.Equal(ids, []runner.Started{started}) {
		t.Errorf("Apply() = left %v, %v, handing over %+v, want left, no error, %+v", got.Left, err, ids, started)
	}
	if len(got.Results) != 2 {
		t.Fatalf("Apply() = %+v, want both units' results", got.Results)
	}
	if ra, rb := got.Results[0], got.Results[1]; !ra.Stale || !slices.Equal(ra.MockOutside, []string{"/srv/shared/net"}) || ra.MockFrom != nil || rb.Status != terragrunt.StatusUnknown {
		t.Errorf("Apply() = %+v, want a stale and read from outside, b unknown", got.Results)
	}
}

// A unit's plan is stale as OpenTofu's diagnostic says, never as its
// result is scripted, and as its last attempt says, where Terragrunt
// retried it.
func TestFakeReadsAStalePlanFromItsLastAttempt(t *testing.T) {
	a := mustPath(t, "acme-prod/a")
	stale := terragrunt.Event{Kind: terragrunt.EventDiagnostic, Unit: a, Text: "Error: Saved plan is stale"}
	retry := terragrunt.Event{Kind: terragrunt.EventRetry, Unit: a, Text: "Encountered retryable error: any"}
	tests := []struct {
		name   string
		events []terragrunt.Event
		want   bool
	}{
		{"scripted stale with nothing said", nil, false},
		{"said stale", []terragrunt.Event{stale}, true},
		{"said stale, then retried", []terragrunt.Event{stale, retry}, false},
		{"retried, then said stale", []terragrunt.Event{retry, stale}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := terragrunttest.New()
			fake.QueueApply(terragrunttest.Run{Events: tt.events, Results: []terragrunt.Result{{Unit: a, Status: terragrunt.StatusFailed, Stale: true}}})

			got, err := fake.Apply(t.Context(), terragrunt.ApplyInput{Units: unitsOf(a), Verb: config.VerbApply, LogFile: logFile(t)})

			if err != nil || len(got.Results) != 1 || got.Results[0].Stale != tt.want {
				t.Errorf("Apply() = %+v, %v, want stale %v", got.Results, err, tt.want)
			}
		})
	}
}

// A run Terragrunt didn't end itself, a signal ending it or crashing, as
// its banner says, didn't end cleanly, as the real one's doesn't: a unit
// it gives no result may have run. Go's words of a crash, its trace
// following or not, are a hook's, of a run that wrote its report. Any
// status Terragrunt exits with is its own, a failing child's, and a run
// that never started ran nothing, writing no report.
func TestFakeReadsAUnitOfARunThatExitedAbnormallyAsUnknown(t *testing.T) {
	a, b := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b")
	said := []terragrunt.Event{{Kind: terragrunt.EventText, Text: "panic: runtime error: index out of range"}}
	traced := append(slices.Clone(said), terragrunt.Event{Kind: terragrunt.EventText, Text: "goroutine 1 [running]:"})
	banner := []terragrunt.Event{{Kind: terragrunt.EventLog, Level: terragrunt.LevelError, Text: "***** TERRAGRUNT CRASH *****"}}
	tests := []struct {
		name   string
		err    error
		events []terragrunt.Event
		want   terragrunt.Status
		// wantErr is a class of the run's error, beside err.
		wantErr error
	}{
		{"exiting 1", &runner.ExitError{Code: 1}, nil, terragrunt.StatusNotRun, terragrunt.ErrUnreported},
		{"exiting a child's 2", &runner.ExitError{Code: 2}, nil, terragrunt.StatusNotRun, terragrunt.ErrUnreported},
		{"exiting 2, a hook's output saying panic", &runner.ExitError{Code: 2}, said, terragrunt.StatusNotRun, terragrunt.ErrUnreported},
		{"exiting 2, a hook's output giving Go's trace", &runner.ExitError{Code: 2}, traced, terragrunt.StatusNotRun, terragrunt.ErrUnreported},
		{"crashing, as its banner says", &runner.ExitError{Code: 1}, banner, terragrunt.StatusUnknown, terragrunt.ErrCrashed},
		{"ended by a signal", &runner.ExitError{Code: -1}, nil, terragrunt.StatusUnknown, terragrunt.ErrKilled},
		{"never started", fmt.Errorf("terragrunt: %w", runner.ErrNotStarted), nil, terragrunt.StatusNotRun, terragrunt.ErrNoReport},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := terragrunttest.New()
			fake.QueueApply(terragrunttest.Run{Events: tt.events, Results: []terragrunt.Result{succeeded(a)}, Err: tt.err})

			got, err := fake.Apply(t.Context(), terragrunt.ApplyInput{Units: unitsOf(a, b), Verb: config.VerbApply, LogFile: logFile(t)})

			if !errors.Is(err, tt.err) || !errors.Is(err, tt.wantErr) || len(got.Results) != 2 || got.Results[1].Status != tt.want {
				t.Errorf("Apply() = %+v, %v, want %s %s, and %v", got.Results, err, b, tt.want, tt.wantErr)
			}
		})
	}
}

// The fake reads a run's error as the real one does: a unit's failure
// accounts for any status Terragrunt exits with, and a failure no unit's
// accounts for is an error of Terragrunt's, kinded, in its own words.
func TestFakeReadsARunsErrorAsTheRealOneDoes(t *testing.T) {
	a := mustPath(t, "acme-prod/a")
	said := []terragrunt.Event{{Kind: terragrunt.EventLog, Level: terragrunt.LevelError, Text: "Run failed: 1 error occurred"}}
	crashed := []terragrunt.Event{{Kind: terragrunt.EventLog, Level: terragrunt.LevelError, Text: "***** TERRAGRUNT CRASH *****"}}
	tests := []struct {
		name   string
		result terragrunt.Status
		err    error
		events []terragrunt.Event
		// failure reports whether the run is an error, of class and kind,
		// saying said.
		failure bool
		class   error
		kind    errkind.Kind
		said    string
	}{
		{"of a unit that failed", terragrunt.StatusFailed, &runner.ExitError{Code: 1}, said, false, nil, "", ""},
		{"of a unit that failed, a hook's status", terragrunt.StatusFailed, &runner.ExitError{Code: 3}, said, false, nil, "", ""},
		{"of none failed", terragrunt.StatusSucceeded, &runner.ExitError{Code: 1}, said, true, terragrunt.ErrUnreportedFailure, errkind.KindVersion, "Run failed: 1 error occurred"},
		{"of a unit that failed, crashing", terragrunt.StatusFailed, &runner.ExitError{Code: 1}, crashed, true, terragrunt.ErrCrashed, errkind.KindVersion,
			"***** TERRAGRUNT CRASH *****"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := terragrunttest.New()
			fake.QueueApply(terragrunttest.Run{Events: tt.events, Results: []terragrunt.Result{{Unit: a, Status: tt.result}}, Err: tt.err})

			got, err := fake.Apply(t.Context(), terragrunt.ApplyInput{Units: unitsOf(a), Verb: config.VerbApply, LogFile: logFile(t)})

			if got.Said != "Run failed: 1 error occurred" && slices.Equal(tt.events, said) {
				t.Errorf("Apply() said %q, want Terragrunt's failure of the run, whatever the run's error", got.Said)
			}
			if !tt.failure {
				if err != nil {
					t.Errorf("Apply() = %v, want no error: the unit's failure is the run's", err)
				}
				return
			}
			e, ok := errors.AsType[*terragrunt.Error](err)
			if !ok || !errors.Is(err, tt.err) || tt.class != nil && !errors.Is(err, tt.class) || e.Said != tt.said {
				t.Errorf("Apply() = %v, want a *terragrunt.Error of %v and %v, saying %q", err, tt.err, tt.class, tt.said)
			}
			if kind, _ := errkind.Of(err); kind != tt.kind {
				t.Errorf("Apply() = %v of kind %q, want %q", err, kind, tt.kind)
			}
		})
	}
}

// A failed unit with no words of its own takes the entries of the run's
// failure that name it, each once though Terragrunt logs its list twice,
// as the real run gives a unit its report misnames. A unit with words of
// its own keeps them alone, and a scripted result of no status reads
// unknown, as the real report's row of no result does.
func TestFakeReadsAUnitAsTheRealRunDoes(t *testing.T) {
	root := "/srv/infra"
	a, b, c := mustPath(t, "acme-prod/a"), mustPath(t, "acme-prod/b"), mustPath(t, "acme-prod/c")
	list := []string{"3 errors occurred:", "", "* Unit '" + root + "/acme-prod/b' did not run", "",
		"* resolving dependency outputs: " + root + "/acme-prod/a/terragrunt.hcl detected no outputs.", "  ", "  For more info, see the docs."}
	var events []terragrunt.Event
	for i, said := range append(append([]string{"Run failed: " + list[0]}, list[1:]...), list...) {
		events = append(events, terragrunt.Event{Kind: terragrunt.EventLog, Level: terragrunt.LevelError, Text: said})
		if i == 0 {
			events = append(events, terragrunt.Event{Kind: terragrunt.EventLog, Level: terragrunt.LevelError, Unit: b, Text: "Hook \"pre\" exited 1"})
		}
	}
	fake := terragrunttest.New()
	fake.QueueApply(terragrunttest.Run{Events: events, Results: []terragrunt.Result{
		{Unit: a, Status: terragrunt.StatusFailed}, {Unit: b, Status: terragrunt.StatusFailed}, {Unit: c},
	}, Err: &runner.ExitError{Code: 1}})

	got, err := fake.Apply(t.Context(), terragrunt.ApplyInput{Root: root, Units: unitsOf(a, b, c), Verb: config.VerbApply, LogFile: logFile(t)})

	want := map[unit.Path][]string{a: list[4:], b: {"Hook \"pre\" exited 1"}}
	byUnit := map[unit.Path]terragrunt.Result{}
	for _, r := range got.Results {
		byUnit[r.Unit] = r
	}
	for _, u := range []unit.Path{a, b} {
		if !slices.Equal(byUnit[u].Diagnostic, want[u]) {
			t.Errorf("Apply() read %s saying %q, want %q", u, byUnit[u].Diagnostic, want[u])
		}
	}
	if err != nil || byUnit[c].Status != terragrunt.StatusUnknown {
		t.Errorf("Apply() = %v, read %s %s, want no error, and unknown", err, c, byUnit[c].Status)
	}
}

func TestFakeAnswersRunsInTheOrderTheyWereQueued(t *testing.T) {
	fake := terragrunttest.New()
	a := mustPath(t, "acme-prod/a")
	in := terragrunt.RunInput{Units: unitsOf(a), LogFile: logFile(t)}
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

	_, err := fake.Plan(t.Context(), terragrunt.PlanInput{Units: unitsOf(mustPath(t, "acme-prod/a")), Dir: t.TempDir(), LogFile: logFile(t)})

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
		Units: unitsOf(a), Dir: t.TempDir(), Events: func(terragrunt.Event) { cancel() }, LogFile: logFile(t)})

	if !got.Signalled || !errors.Is(err, context.Canceled) || len(got.Results) != 1 || got.Results[0].Unit != a {
		t.Errorf("Plan(held, cancelled) = %+v, %v, want signalled with its results, and context.Canceled", got, err)
	}
}

// A held run winds down for as long as it's scripted to once its context
// ends, as the real one waits before passing an interrupt on, then streams
// what it's scripted to say as it's interrupted, each a line of its log,
// and ends signalled.
func TestFakeHeldRunWindsDownOnceItsContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fake := terragrunttest.New()
		a := mustPath(t, "acme-prod/a")
		said := terragrunt.Event{Unit: a, Kind: terragrunt.EventOutput, Text: "Interrupt received."}
		fake.QueueApply(terragrunttest.Run{
			Hold: make(chan struct{}), WindDown: 15 * time.Second, Interrupted: []terragrunt.Event{said}, Results: []terragrunt.Result{succeeded(a)},
		})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		log := logFile(t)
		var (
			stopped time.Time
			heard   []terragrunt.Event
			heardAt time.Duration
		)

		got, err := fake.Apply(ctx, terragrunt.ApplyInput{
			Units: unitsOf(a), LogFile: log, Verb: config.VerbApply,
			Events: func(e terragrunt.Event) { heard, heardAt = append(heard, e), time.Since(stopped) },
			OnStart: func(runner.Started) {
				stopped = time.Now()
				cancel()
			}})

		if took := time.Since(stopped); took != 15*time.Second || !got.Signalled || !errors.Is(err, context.Canceled) {
			t.Errorf("Apply(held, cancelled) = signalled %t, %v, after %v, want signalled, context.Canceled, after its wind-down of 15s", got.Signalled, err, took)
		}
		if !reflect.DeepEqual(heard, []terragrunt.Event{said}) || heardAt != 15*time.Second {
			t.Errorf("Apply(held, cancelled) streamed %+v, %v after the interrupt, want %+v once wound down, 15s after", heard, heardAt, said)
		}
		if logged, err := os.ReadFile(log.Name()); err != nil || string(logged) != said.Text+"\n" {
			t.Errorf("the log holds %q, %v, want %q", logged, err, said.Text+"\n")
		}
	})
}

// A held run ending signalled carries its scripted error beside its
// context's, as the real one carries a log read short.
func TestFakeHeldRunEndsSignalledWithItsScriptedError(t *testing.T) {
	fake := terragrunttest.New()
	a := mustPath(t, "acme-prod/a")
	short := fmt.Errorf("read the log: %w", runner.ErrFollowFailed)
	fake.QueueApply(terragrunttest.Run{Hold: make(chan struct{}), Results: []terragrunt.Result{{Unit: a, Status: terragrunt.StatusUnknown}}, Err: short})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	got, err := fake.Apply(ctx, terragrunt.ApplyInput{
		Units: unitsOf(a), LogFile: logFile(t), OnStart: func(runner.Started) { cancel() }, Verb: config.VerbApply})

	if !got.Signalled || !errors.Is(err, context.Canceled) || !errors.Is(err, runner.ErrFollowFailed) {
		t.Errorf("Apply(held, cancelled) = signalled %t, %v, want signalled, context.Canceled beside the log read short", got.Signalled, err)
	}
}

func TestFakeHeldRunEndsAsScriptedOnceReleased(t *testing.T) {
	fake := terragrunttest.New()
	a := mustPath(t, "acme-prod/a")
	hold := make(chan struct{})
	close(hold)
	failed := errors.New("failed")
	fake.QueueApply(terragrunttest.Run{Hold: hold, Results: []terragrunt.Result{succeeded(a)}, Err: failed})

	got, err := fake.Apply(t.Context(), terragrunt.ApplyInput{Units: unitsOf(a), Verb: config.VerbApply, LogFile: logFile(t)})

	if got.Signalled || !errors.Is(err, failed) {
		t.Errorf("Apply(released) = %+v, %v, want unsignalled and %v", got, err, failed)
	}
}

// A run whose context has ended reads as cancelled, as the real one does.
func TestFakeRefusesACallWhoseContextHasEnded(t *testing.T) {
	fake := terragrunttest.New()
	fake.QueuePlan(terragrunttest.Run{})
	fake.QueueApply(terragrunttest.Run{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	in := terragrunt.RunInput{Units: unitsOf(mustPath(t, "acme-prod/a")), Dir: t.TempDir(), LogFile: logFile(t)}

	planned, planErr := fake.Plan(ctx, terragrunt.PlanInput{RunInput: in})
	applied, applyErr := fake.Apply(ctx, terragrunt.ApplyInput{RunInput: in, Verb: config.VerbApply})

	for _, got := range []struct {
		o   terragrunt.Outcome
		err error
	}{{planned, planErr}, {applied, applyErr}} {
		ranNone := len(got.o.Results) == 1 && got.o.Results[0].Status == terragrunt.StatusNotRun
		if !got.o.Signalled || !errors.Is(got.err, context.Canceled) || !ranNone {
			t.Errorf("a run of an ended context = %v, signalled %v, %v, want its unit not run, signalled and context.Canceled", got.o.Results, got.o.Signalled, got.err)
		}
	}
	if planned.PlanDir != terragrunt.PlanDir(in.Dir) || planned.Plans == nil || len(planned.Plans) != 0 {
		t.Errorf("a plan of an ended context = folder %q, plans %v, want %q and none", planned.PlanDir, planned.Plans, terragrunt.PlanDir(in.Dir))
	}
	if len(fake.Planned())+len(fake.Applied())+len(fake.Calls()) != 0 {
		t.Errorf("runs of an ended context recorded %v, want nothing", fake.Calls())
	}
}
