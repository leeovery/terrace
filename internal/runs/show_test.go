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

// clashing are units of which s/s/t is named s/t, the path of the other,
// named t.
var clashing = []seam.Unit{{Path: path("s/s/t"), Name: "s/t"}, {Path: path("s/t"), Name: "t"}}

// changingX is a run under the root of units, each changing
// terraform_data.x.
func changingX(t *testing.T, units ...seam.Unit) (*record.Run, record.RunState) {
	t.Helper()
	ev := started(config.VerbPlan)
	ev.Target = unit.Root()
	ev.Units = units
	sum := seam.Summary{Round: 1, Rounds: 1, PlannedAt: epoch, ExpiresAt: epoch.Add(time.Hour), Needs: seam.NeedClick}
	for _, u := range ev.Units {
		sum.Units = append(sum.Units, seam.UnitChanges{Unit: u.Path, Changes: []seam.Change{{Kind: seam.ChangeKindAdd, Address: "terraform_data.x"}}})
	}
	run := startRun(t, openStore(t, &clock{now: epoch}), ev, sum)
	st, err := run.State(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return run, st
}

// 7.6.7: a path names its unit before a name does, where one unit's name
// is another's path.
func TestFindUnitTakesAPathBeforeAName(t *testing.T) {
	_, st := changingX(t, clashing...)
	tests := []struct {
		arg  string
		want unit.Path
	}{
		{"s/t", path("s/t")},
		{"s/s/t", path("s/s/t")},
		{"./s/t", path("s/t")},
		{"t", path("s/t")},
	}
	for _, tt := range tests {
		t.Run(tt.arg, func(t *testing.T) {
			if u, ok := runs.FindUnit(st, tt.arg); !ok || u.Path != tt.want {
				t.Errorf("FindUnit(%q) = %s, %v; want %s", tt.arg, u.Path, ok, tt.want)
			}
		})
	}
}

// 7.S8: an address in several units names each unit by what finds it as a
// command's argument: its name, or its path where its name is another
// unit's path or reads as a flag, a path that reads as one written from
// "./".
func TestAnAmbiguousAddressNamesEachUnitByWhatFindsIt(t *testing.T) {
	tests := []struct {
		name  string
		units []seam.Unit
		want  []string
	}{
		{"a name that's another's path", clashing, []string{"s/s/t", "t"}},
		{"names that read as flags", []seam.Unit{
			{Path: path("-blue"), Name: "-blue"},
			{Path: path("acme-prod/-green"), Name: "-green"},
			{Path: path("acme-prod/red"), Name: "red"},
		}, []string{"./-blue", "acme-prod/-green", "red"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			run, st := changingX(t, tt.units...)

			_, err := runs.FindResource(run, st, unit.Path{}, "terraform_data.x")

			ambiguous, ok := errors.AsType[*runs.AmbiguousError](err)
			if !ok || len(ambiguous.Units) != len(tt.units) {
				t.Fatalf("FindResource() error = %v, want an *AmbiguousError of %d units", err, len(tt.units))
			}
			var got []string
			for _, u := range ambiguous.Units {
				got = append(got, u.Arg)
				if found, _ := runs.FindUnit(st, u.Arg); found.Path != u.Path {
					t.Errorf("FindUnit(%q) = %s, want %s, the unit it names", u.Arg, found.Path, u.Path)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("the units are named %q, want %q", got, tt.want)
			}
		})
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

// openerIn is an opener of repos outside git under base, keeping runs in
// base's state folder.
func openerIn(base string) runs.Opener {
	return runs.Opener{Finder: repo.Finder{Git: noGit{}, Stop: base}, Records: record.Config{Dir: filepath.Join(base, "state"), Host: here}}
}

// estate is a repo outside git, with a terrace.hcl of config and a folder
// acme-prod in it.
func estate(t *testing.T, config string) (base, root string) {
	t.Helper()
	base, err := repo.Physical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(base, "infra")
	if err := os.MkdirAll(filepath.Join(root, "acme-prod"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeConfig(t, root, config)
	return base, root
}

func writeConfig(t *testing.T, root, config string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, repo.ConfigFile), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The records the opener opens are the repo's of the folder it's given.
func TestOpenerOpensTheReposRecords(t *testing.T) {
	base, root := estate(t, "parallelism = 2\n")
	o := openerIn(base)
	from, err := o.Open(t.Context(), filepath.Join(root, "acme-prod"))
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	run := startRun(t, from.Store, started(config.VerbPlan))

	again, err := o.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := again.Store.Run(run.Code()); err != nil {
		t.Errorf("the run started from acme-prod isn't the root's: %v", err)
	}
	if from.Root != root || from.Cwd != filepath.Join(root, "acme-prod") {
		t.Errorf("Open() = root %s, from %s; want %s, from its acme-prod", from.Root, from.Cwd, root)
	}
}

// 4.8.8: a terrace.hcl that doesn't parse keeps no one from reading a run
// started before it broke, nor from cancelling it.
func TestOpenerOpensTheRecordsPastAConfigThatDoesntParse(t *testing.T) {
	base, root := estate(t, "parallelism = 2\n")
	o := openerIn(base)
	before, err := o.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	run := startRun(t, before.Store, started(config.VerbApply))
	writeConfig(t, root, "tier \"production\" {\n")

	broken, err := o.Open(t.Context(), root)
	if err != nil {
		t.Fatalf("Open() with a terrace.hcl that doesn't parse error = %v", err)
	}
	again, err := broken.Store.Run(run.Code())
	if err != nil {
		t.Fatalf("the run started before the config broke isn't found: %v", err)
	}
	if st, err := again.Cancel(t.Context(), seam.ByAgent, seam.ViaCancel); err != nil || st.State != seam.StateCancelling {
		t.Errorf("Cancel() past the broken config = %s, %v; want cancelling", st.State, err)
	}
}

func TestOpenerRefusesAFolderInNoRepo(t *testing.T) {
	base := t.TempDir()

	_, err := openerIn(base).Open(t.Context(), base)

	if _, ok := errors.AsType[*repo.NoRepoError](err); !ok {
		t.Errorf("Open(no repo) error = %v, want a *repo.NoRepoError", err)
	}
}

// 2.1.3: a target is written from the folder the command runs in.
func TestTargetIsWrittenFromTheFolderTheCommandRunsIn(t *testing.T) {
	tests := []struct {
		cwd, target, want string
	}{
		{"/srv/infra", "acme-prod/production", "acme-prod/production"},
		{"/srv/infra/acme-prod/production", "acme-prod/production", "."},
		{"/srv/infra/acme-prod", "acme-prod/production/api", "production/api"},
		{"/srv/infra/acme-staging", "acme-prod/x", "../acme-prod/x"},
		{"/srv/infra/acme-prod", ".", ".."},
	}
	for _, tt := range tests {
		t.Run(tt.cwd+" "+tt.target, func(t *testing.T) {
			r := runs.Repo{Root: "/srv/infra", Cwd: tt.cwd}
			if got := r.Target(path(tt.target)); got != tt.want {
				t.Errorf("Target(%s) from %s = %q, want %q", tt.target, tt.cwd, got, tt.want)
			}
		})
	}
	if got := (runs.Repo{}).Target(path("acme-prod/x")); got != "acme-prod/x" {
		t.Errorf("Target() of a repo opened from nowhere = %q, want it from the root", got)
	}
}

// A target written from the folder the command runs in reads back as its
// path from the root, as Target writes it; one outside the root, or of a
// repo opened from nowhere, reads as none.
func TestPathReadsATargetFromTheFolderTheCommandRunsIn(t *testing.T) {
	tests := []struct {
		cwd, target, want string
	}{
		{"/srv/infra", "acme-prod/production", "acme-prod/production"},
		{"/srv/infra/acme-prod/production", ".", "acme-prod/production"},
		{"/srv/infra/acme-prod", "production/api/", "acme-prod/production/api"},
		{"/srv/infra/acme-staging", "../acme-prod/x", "acme-prod/x"},
		{"/srv/infra/acme-prod", "/srv/infra/acme-shared", "acme-shared"},
		{"/srv/infra/acme-prod", "..", "."},
		{"/srv/infra", "..", ""},
		{"/srv/infra", "/srv/other", ""},
	}
	for _, tt := range tests {
		t.Run(tt.cwd+" "+tt.target, func(t *testing.T) {
			got, ok := runs.Repo{Root: "/srv/infra", Cwd: tt.cwd}.Path(tt.target)
			if tt.want == "" && ok || tt.want != "" && (!ok || got.String() != tt.want) {
				t.Errorf("Path(%s) from %s = %s, %t; want %q", tt.target, tt.cwd, got, ok, tt.want)
			}
		})
	}
	if _, ok := (runs.Repo{}).Path("acme-prod"); ok {
		t.Error("Path() of a repo opened from nowhere is a path, want none")
	}
}

// 7.6.3: with the unit's plan JSON gone, one resource is the attributes
// that change, as the record's facts hold them.
func TestFindResourceWithItsPlanJSONGoneGivesTheChangingAttributes(t *testing.T) {
	run, st := plannedRun(t)
	if err := os.RemoveAll(filepath.Join(run.Dir(), "plan-json")); err != nil {
		t.Fatal(err)
	}

	got, err := runs.FindResource(run, st, database, "terraform_data.whole")

	if err != nil || len(got.Change.Attributes) != 2 {
		t.Errorf("FindResource() without its plan JSON = %+v, %v; want the 2 attributes that change", got.Change.Attributes, err)
	}
}
