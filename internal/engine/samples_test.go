package engine_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/engine"
	"github.com/leeovery/terrace/internal/runner/runnertest"
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// The paths testdata's samples name the demo world and a run's round
// folder by, in place of the paths of the run that captured them, as
// recordings name the world.
const (
	sampleWorld = "/private/tmp/terrace-demo"
	sampleRoot  = sampleWorld + "/home/infra"
	sampleRun   = "/private/tmp/terrace-run"
)

// The demo world's staging units that testdata's samples run.
var (
	stagingBucket   = path("acme-staging/staging/data/eu-west-1/bucket")
	stagingVPC      = path("acme-staging/staging/platform/eu-west-1/vpc")
	stagingDatabase = path("acme-staging/staging/api/eu-west-1/database")
	stagingETL      = path("acme-staging/staging/data/eu-west-1/etl")
	stagingService  = path("acme-staging/staging/api/eu-west-1/service")
)

// stagingUnits are the demo world's staging units, as Terragrunt finds
// them, in run order.
func stagingUnits() []terragrunt.Unit {
	return []terragrunt.Unit{
		tgUnit(stagingBucket), tgUnit(stagingVPC), tgUnit(stagingDatabase, stagingVPC),
		tgUnit(stagingETL, stagingBucket), tgUnit(stagingService, stagingDatabase),
	}
}

// Replayed from a real run of the demo world's staging units, an apply with
// no plan phase settles each unit as OpenTofu says it's done, in the order
// OpenTofu finished them, not the order Terragrunt runs them in: the etl
// finished before the database Terragrunt runs ahead of it. Each settles
// before Terragrunt starts a unit depending on it. The round's progress
// counts them all done, and Terragrunt's report, agreeing, writes none a
// second time.
func TestASampledApplySettlesUnitsInTheOrderTheyFinished(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbApply, stagingUnits(), allowed, atSampleRoot)
		replay(t, w, "apply/staging", "--", "apply")

		closed := w.finish(w.start())

		entries := w.entries()
		if got, want := settledOrder(entries), []unit.Path{stagingBucket, stagingVPC, stagingETL, stagingDatabase, stagingService}; !slices.Equal(got, want) {
			t.Errorf("the units settled in the order %v, want %v", got, want)
		}
		settledFirst(t, entries)
		if n := len(events[seam.UnitApplied](w)); n != 5 {
			t.Errorf("%d applies written, want each unit's once", n)
		}
		if last := events[seam.Progress](w); last[len(last)-1] != (seam.Progress{Phase: seam.PhaseApply, Round: 1, Done: 5, Total: 5}) {
			t.Errorf("the round's last progress = %+v, want 5 of 5 done", last[len(last)-1])
		}
		if closed.Totals != (seam.Totals{Add: 8}) {
			t.Errorf("the close's totals = %+v, want the 8 resources the units' lines created", closed.Totals)
		}
	})
}

// Replayed from a real plan of the demo world's staging units, each unit
// whose plan changes nothing settles as OpenTofu says so, in the order it
// finished them, before Terragrunt starts a unit depending on it. The
// service's plan holds a change, whose JSON Terragrunt writes after
// OpenTofu's last line, so it settles at the round's end, once Terragrunt
// is done. The round's progress, at its last line, counts the four done and
// unchanged, and the service running; at the round's end, all five done.
func TestASampledPlanSettlesItsUnitsOfNoChangesAsTheyFinish(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t, config.VerbPlan, stagingUnits(), atSampleRoot)
		plans := terragrunt.PlanDir(roundDir(t, w))
		replay(t, w, "plan/staging", "--out-dir", plans, "--json-out-dir", plans, "--", "plan", "-lock=false")

		done := w.start()
		settle(time.Second)
		entries := w.entries()
		endRun(t, w, done)

		if got, want := settledOrder(entries), []unit.Path{stagingVPC, stagingBucket, stagingDatabase, stagingETL, stagingService}; !slices.Equal(got, want) {
			t.Errorf("the units settled in the order %v, want %v", got, want)
		}
		settledFirst(t, entries)
		lastLine := -1
		for i, e := range entries {
			if out, ok := e.Event.(seam.UnitOutput); ok && out.Unit == stagingService {
				lastLine = i
			}
		}
		if settledAt(entries, stagingService) < lastLine {
			t.Errorf("%s settled before its last line, want at the round's end", stagingService)
		}
		progress := events[seam.Progress](w)
		if going := progress[len(progress)-2]; going != (seam.Progress{Phase: seam.PhasePlan, Round: 1, Done: 4, Total: 5, Running: 1, NoChanges: 4}) {
			t.Errorf("the round's last progress as it went = %+v, want 4 of 5 done and unchanged, 1 running", going)
		}
		if ended := progress[len(progress)-1]; ended != (seam.Progress{Phase: seam.PhasePlan, Round: 1, Done: 5, Total: 5, NoChanges: 4}) {
			t.Errorf("the progress the round ends with = %+v, want 5 of 5 done, 4 unchanged", ended)
		}
	})
}

// atSampleRoot is a run of the estate at the samples' root.
func atSampleRoot(_ *seam.RunStarted, spec *engine.Spec) { spec.Root = sampleRoot }

// roundDir is the folder of the world's run's first round.
func roundDir(t *testing.T, w *world) string {
	t.Helper()
	dir, err := w.run.RoundDir(1)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// replay has the world's first round run Terragrunt, through the real
// client, as testdata's sample name ran it: its log, its report, and each
// unit's plan JSON it saved, the sample's round folder named as the world's.
// Terragrunt runs the world's units from the samples' root, at the world's
// parallelism, ending with tail.
func replay(t *testing.T, w *world, name string, tail ...string) {
	t.Helper()
	dir := roundDir(t, w)
	inRound := strings.NewReplacer(sampleRun, dir)
	read := func(file string) []byte {
		data, err := os.ReadFile(filepath.Join("testdata", filepath.FromSlash(file)))
		if err != nil {
			t.Fatal(err)
		}
		return []byte(inRound.Replace(string(data)))
	}
	files := map[string][]byte{filepath.Join(dir, "report.json"): read(name + ".report.json")}
	args := []string{
		"terragrunt", "run", "--all", "--no-filters-file", "--non-interactive", "--no-color",
		"--log-format", "json", "--log-show-abs-paths", "--no-stack-generate", "--report-file", filepath.Join(dir, "report.json"),
		"--parallelism", "4",
	}
	for _, u := range w.spec.Units {
		args = append(args, "--filter", "./"+u.Path.String())
		if _, err := os.Stat(filepath.Join("testdata", name, u.Path.String()+".json")); err == nil {
			p := terragrunt.SavedPlanOf(terragrunt.PlanDir(dir), u.Path)
			files[p.File], files[p.JSON] = []byte("a saved plan of "+u.Path.String()), read(name+"/"+u.Path.String()+".json")
		}
	}
	fake := runnertest.New()
	fake.SeedStream(sampleRoot, strings.Join(append(args, tail...), " "), runnertest.Streamed{Files: files, Stdout: read(name + ".log")})
	w.engine.Terragrunt = terragrunt.Client{Runner: fake}
}

// settledOrder are the units whose plan or apply entries holds, in the
// order of their first.
func settledOrder(entries []seam.Entry) []unit.Path {
	var out []unit.Path
	for _, e := range entries {
		var u unit.Path
		switch ev := e.Event.(type) {
		case seam.UnitPlanned:
			u = ev.Unit
		case seam.UnitApplied:
			u = ev.Unit
		default:
			continue
		}
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}

// settledFirst fails the test where a staging unit's dependency settled
// after the unit started, or not at all, as entries hold them.
func settledFirst(t *testing.T, entries []seam.Entry) {
	t.Helper()
	for _, u := range stagingUnits() {
		started := slices.IndexFunc(entries, func(e seam.Entry) bool {
			ev, ok := e.Event.(seam.UnitStarted)
			return ok && ev.Unit == u.Path
		})
		for _, d := range u.Dependencies {
			if settled := settledAt(entries, d); settled < 0 || settled > started {
				t.Errorf("%s settled at entry %d, its dependent %s started at %d; want it settled first", d, settled, u.Path, started)
			}
		}
	}
}

// settledAt is the index in entries of u's first plan or apply; -1 for
// none.
func settledAt(entries []seam.Entry, u unit.Path) int {
	return slices.IndexFunc(entries, func(e seam.Entry) bool {
		switch ev := e.Event.(type) {
		case seam.UnitPlanned:
			return ev.Unit == u
		case seam.UnitApplied:
			return ev.Unit == u
		}
		return false
	})
}
