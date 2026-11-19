package runs_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/record"
	"github.com/leeovery/terrace/internal/repo"
	"github.com/leeovery/terrace/internal/runs"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// The secret the plan fixture plants in its planned input.
const secret = "SECOND-SECRET-b2"

// plannedRun is a plan whose round 1 read the plan package's sensitive
// fixture for vpc and database alike, the two changing the same addresses,
// its masked JSON kept as the engine keeps it.
func plannedRun(t *testing.T) (*record.Run, record.RunState) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "plan", "testdata", "tofu", "sensitive.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := openStore(t, &clock{now: epoch})
	run := startRun(t, s, started(config.VerbPlan))
	sum := seam.Summary{Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: epoch.Add(time.Hour), Needs: seam.NeedClick}
	for _, u := range []unit.Path{vpc, database} {
		read, err := plan.Read(u, data, plan.DataHolding{})
		if err != nil {
			t.Fatal(err)
		}
		if err := run.SavePlanJSON(1, u, read.Masked); err != nil {
			t.Fatal(err)
		}
		sum.Units = append(sum.Units, seam.UnitChanges{Unit: u, Changes: read.Changes, Outputs: read.Outputs})
		sum.Flags = append(sum.Flags, read.Flags...)
	}
	sum.Flags = append(sum.Flags, seam.Flag{Level: seam.FlagLevelNote, Kind: seam.FlagKindNextRound, Unit: database})
	appendAll(t, run, sum)
	st, err := run.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return run, st
}

// 7.6.7: an argument names a unit by its path or its name.
func TestFindUnitTakesAPathOrAName(t *testing.T) {
	st := record.Fold([]seam.Entry{{Time: epoch, Event: started(config.VerbPlan)}})
	for _, arg := range []string{"api/database", database.String()} {
		if u, ok := runs.FindUnit(st, arg); !ok || u.Path != database {
			t.Errorf("FindUnit(%q) = %v, %v, want %s", arg, u, ok, database)
		}
	}
	if _, ok := runs.FindUnit(st, "terraform_data.main"); ok {
		t.Error("FindUnit(an address) found a unit, want none")
	}
}

// 7.6.2: a unit's changes are the latest round's that planned it, with the
// flags on it.
func TestPlanOfIsTheUnitsLatestPlan(t *testing.T) {
	run, st := plannedRun(t)
	u, _ := runs.FindUnit(st, "api/database")

	got, err := runs.PlanOf(run, u)

	if err != nil || got.Round != 1 || len(got.Changes) != 2 {
		t.Fatalf("PlanOf(database) = round %d, %d changes, %v; want round 1's 2", got.Round, len(got.Changes), err)
	}
	if !slices.ContainsFunc(got.Flags, func(f seam.Flag) bool { return f.Kind == seam.FlagKindNextRound }) {
		t.Errorf("PlanOf(database) flags = %v, want the round's on it", got.Flags)
	}
}

func TestPlanOfAUnitNoRoundHasPlanned(t *testing.T) {
	run := startRun(t, openStore(t, &clock{now: epoch}), started(config.VerbPlan))

	got, err := runs.PlanOf(run, seam.Unit{Path: vpc, Name: "platform/vpc"})

	if err != nil || got.Round != 0 || len(got.Changes) != 0 {
		t.Errorf("PlanOf(before any plan) = %+v, %v, want round 0 and no changes", got, err)
	}
}

// 7.6.3, 3.S6: one resource in full has every attribute, the one the plan
// marks sensitive with no value, and the secret nowhere.
func TestFindResourceReadsOneResourceInFull(t *testing.T) {
	run, st := plannedRun(t)

	got, err := runs.FindResource(run, st, database, "terraform_data.whole")

	if err != nil || got.Unit.Path != database || got.Round != 1 {
		t.Fatalf("FindResource(database, terraform_data.whole) = %+v, %v", got, err)
	}
	var names []string
	for _, a := range got.Change.Attributes {
		names = append(names, a.Name)
		if strings.Contains(string(a.Before)+string(a.After), secret) {
			t.Errorf("attribute %s holds the secret", a.Name)
		}
		if a.Name == "input" && (!a.Sensitive || len(a.After) != 0) {
			t.Errorf("attribute input = %+v, want sensitive with no value", a)
		}
	}
	if want := []string{"id", "input", "output", "triggers_replace"}; !slices.Equal(names, want) {
		t.Errorf("FindResource() attributes = %v, want %v", names, want)
	}
}

// 7.6.7: an address more than one unit changes is refused, naming them.
func TestFindResourceRefusesAnAddressInSeveralUnits(t *testing.T) {
	run, st := plannedRun(t)

	_, err := runs.FindResource(run, st, unit.Path{}, "terraform_data.whole")

	e, ok := errors.AsType[*runs.AmbiguousError](err)
	if !ok || len(e.Units) != 2 || e.Units[0].Path != vpc || e.Units[1].Path != database {
		t.Errorf("FindResource(an address in two units) error = %v, want a *runs.AmbiguousError naming both", err)
	}
}

func TestFindResourceRefusesAnAddressNoPlanChanges(t *testing.T) {
	run, st := plannedRun(t)

	_, err := runs.FindResource(run, st, unit.Path{}, "terraform_data.elsewhere")

	if _, ok := errors.AsType[*runs.NoSuchError](err); !ok {
		t.Errorf("FindResource(an address no plan changes) error = %v, want a *runs.NoSuchError", err)
	}
}

// The records the opener opens are the repo's of the folder it's given,
// its config's longest plan expiry and all.
func TestOpenerOpensTheReposRecords(t *testing.T) {
	base, err := repo.Physical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "infra")
	if err := os.MkdirAll(filepath.Join(root, "acme-prod"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, repo.ConfigFile), []byte("parallelism = 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	o := runs.Opener{Finder: repo.Finder{Git: noGit{}, Stop: base}, Records: record.Config{Dir: filepath.Join(base, "state"), Host: here}}
	s, err := o.Store(t.Context(), filepath.Join(root, "acme-prod"))
	if err != nil {
		t.Fatalf("Store() error = %v", err)
	}
	run, lease, err := s.Start(t.Context(), started(config.VerbPlan), record.Facts{Root: root}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })

	again, err := o.Store(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := again.Run(run.Code()); err != nil {
		t.Errorf("the run started from acme-prod isn't the root's: %v", err)
	}
}

func TestOpenerRefusesAFolderInNoRepo(t *testing.T) {
	base := t.TempDir()
	o := runs.Opener{Finder: repo.Finder{Git: noGit{}, Stop: base}, Records: record.Config{Dir: filepath.Join(base, "state"), Host: here}}

	_, err := o.Store(t.Context(), base)

	if _, ok := errors.AsType[*repo.NoRepoError](err); !ok {
		t.Errorf("Store(no repo) error = %v, want a *repo.NoRepoError", err)
	}
}
