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

var _ terragrunt.Terragrunt = (*terragrunttest.Fake)(nil)

func mustPath(t *testing.T, s string) unit.Path {
	t.Helper()
	p, err := unit.ParsePath(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFakeAnswersWithTheToolsTerraceIsBuiltAgainst(t *testing.T) {
	got, err := terragrunttest.New().Versions(t.Context(), "/infra")

	if err != nil || got.Terragrunt.String() != "1.1.6" || got.Tool != terragrunt.ToolOpenTofu || got.ToolVersion.String() != "1.12.1" {
		t.Errorf("Versions() = %+v, %v, want Terragrunt 1.1.6 and OpenTofu 1.12.1", got, err)
	}
}

func TestFakeDiscoversAsScriptedAndRecordsWhatItWasAsked(t *testing.T) {
	fake := terragrunttest.New()
	want := terragrunt.Discovery{Units: []terragrunt.Unit{{Path: mustPath(t, "acme-prod/a")}}}
	fake.SetDiscovery(want, nil)
	in := terragrunt.DiscoverInput{Target: mustPath(t, "acme-prod"), Verb: config.VerbPlan}

	got, err := fake.Discover(t.Context(), in)

	if err != nil || len(got.Units) != 1 || got.Units[0].Path != want.Units[0].Path {
		t.Errorf("Discover() = %+v, %v, want %+v", got, err, want)
	}
	if asked := fake.Discovered(); len(asked) != 1 || asked[0].Target != in.Target || asked[0].Verb != in.Verb {
		t.Errorf("Discovered() = %+v, want %+v alone", asked, in)
	}
}

func TestFakePlanSavesItsPlansWhereTheRealOneDoes(t *testing.T) {
	fake := terragrunttest.New()
	a := mustPath(t, "acme-prod/a")
	fake.QueuePlan(terragrunttest.Run{Plans: map[unit.Path][]byte{a: []byte(`{"format_version":"1.2"}`)}})
	dir := t.TempDir()

	got, err := fake.Plan(t.Context(), terragrunt.PlanInput{Dir: dir})

	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	want := terragrunt.SavedPlanOf(terragrunt.PlanDir(dir), a)
	if got.PlanDir != terragrunt.PlanDir(dir) || got.Plans[a] != want {
		t.Fatalf("Plan() saved %v in %s, want %v in %s", got.Plans, got.PlanDir, want, terragrunt.PlanDir(dir))
	}
	if b, err := os.ReadFile(want.JSON); err != nil || string(b) != `{"format_version":"1.2"}` {
		t.Errorf("Plan() saved JSON %q, %v, want the scripted JSON", b, err)
	}
}

func TestFakeStreamsTheEventsAndLogItWasScriptedWith(t *testing.T) {
	fake := terragrunttest.New()
	events := []terragrunt.Event{
		{Kind: terragrunt.EventOutput, Unit: mustPath(t, "acme-prod/a"), Text: "No changes."},
		{Kind: terragrunt.EventText, Text: "summary"},
	}
	fake.QueueApply(terragrunttest.Run{Events: events})
	var got []terragrunt.Event
	var log bytes.Buffer

	_, err := fake.Apply(t.Context(), terragrunt.ApplyInput{
		Events: func(e terragrunt.Event) { got = append(got, e) }, Log: &log,
		Verb: config.VerbApply,
	})

	if err != nil || !slices.Equal(got, events) || log.String() != "No changes.\nsummary\n" {
		t.Errorf("Apply() streamed %+v and logged %q, %v, want %+v and their lines", got, log.String(), err, events)
	}
}

func TestFakeAnswersRunsInTheOrderTheyWereQueued(t *testing.T) {
	fake := terragrunttest.New()
	first, second := errors.New("first"), errors.New("second")
	fake.QueueApply(terragrunttest.Run{Err: first})
	fake.QueueApply(terragrunttest.Run{Err: second})

	_, err1 := fake.Apply(t.Context(), terragrunt.ApplyInput{Verb: config.VerbApply})
	_, err2 := fake.Apply(t.Context(), terragrunt.ApplyInput{Verb: config.VerbDestroy})

	if !errors.Is(err1, first) || !errors.Is(err2, second) {
		t.Errorf("Apply() twice = %v, %v, want %v, %v", err1, err2, first, second)
	}
	if applied := fake.Applied(); len(applied) != 2 || applied[0].Verb != config.VerbApply || applied[1].Verb != config.VerbDestroy {
		t.Errorf("Applied() = %+v, want the apply, then the destroy", applied)
	}
}

func TestFakeRefusesARunItWasntScriptedFor(t *testing.T) {
	fake := terragrunttest.New()

	_, err := fake.Plan(t.Context(), terragrunt.PlanInput{})

	if !errors.Is(err, terragrunttest.ErrNotScripted) || len(fake.Planned()) != 0 {
		t.Errorf("Plan() unscripted = %v, recording %v, want ErrNotScripted, nothing recorded", err, fake.Planned())
	}
}

// A held run ends signalled when its context does, as the real one does.
func TestFakeHeldRunEndsSignalledAsItsContextEnds(t *testing.T) {
	fake := terragrunttest.New()
	result := terragrunt.Result{Unit: mustPath(t, "acme-prod/a"), Status: terragrunt.StatusSucceeded}
	fake.QueuePlan(terragrunttest.Run{
		Events:  []terragrunt.Event{{Kind: terragrunt.EventLog, Text: "holding"}},
		Hold:    make(chan struct{}),
		Results: []terragrunt.Result{result},
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	got, err := fake.Plan(ctx, terragrunt.PlanInput{Dir: t.TempDir(), Events: func(terragrunt.Event) { cancel() }})

	if !got.Signalled || !errors.Is(err, context.Canceled) || len(got.Results) != 1 || got.Results[0].Unit != result.Unit {
		t.Errorf("Plan(held, cancelled) = %+v, %v, want signalled with its results, and context.Canceled", got, err)
	}
}

func TestFakeHeldRunEndsAsScriptedOnceReleased(t *testing.T) {
	fake := terragrunttest.New()
	hold := make(chan struct{})
	close(hold)
	failed := errors.New("failed")
	fake.QueueApply(terragrunttest.Run{Hold: hold, Err: failed})

	got, err := fake.Apply(t.Context(), terragrunt.ApplyInput{Verb: config.VerbApply})

	if got.Signalled || !errors.Is(err, failed) {
		t.Errorf("Apply(released) = %+v, %v, want unsignalled and %v", got, err, failed)
	}
}

func TestFakeRefusesACallWhoseContextHasEnded(t *testing.T) {
	fake := terragrunttest.New()
	fake.QueuePlan(terragrunttest.Run{})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := fake.Plan(ctx, terragrunt.PlanInput{})

	if !errors.Is(err, context.Canceled) || len(fake.Planned()) != 0 {
		t.Errorf("Plan(ended) = %v, recording %v, want context.Canceled, nothing recorded", err, fake.Planned())
	}
}
