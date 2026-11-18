package terragrunt

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/unit"
)

// fuzzRoot is the root the samples name the demo world's estate by.
const fuzzRoot = "/private/tmp/terrace-demo/home/infra"

// fuzzUnits are the units the samples' runs ran, as Discover finds them.
func fuzzUnits(f *testing.F) []Unit {
	f.Helper()
	var units []Unit
	for _, s := range []string{
		"data/eu-west-1/stream", "platform/eu-west-1/vpc", "api/eu-west-1/alb", "api/eu-west-1/database",
		"data/eu-west-1/etl", "api/eu-west-1/service", "ops/eu-west-1/alarms", "web/eu-west-1/cdn",
	} {
		p, err := unit.ParsePath("acme-prod/production/" + s)
		if err != nil {
			f.Fatal(err)
		}
		units = append(units, Unit{Path: p})
	}
	units[3].Dependencies = []unit.Path{units[1].Path}
	units[5].Dependencies = []unit.Path{units[3].Path}
	units[6].Dependencies = []unit.Path{units[3].Path}
	return units
}

func seedSample(f *testing.F, name string) []byte {
	f.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", filepath.FromSlash(name)))
	if err != nil {
		f.Fatal(err)
	}
	return b
}

func FuzzLogLine(f *testing.F) {
	for _, name := range []string{"plan/production.log", "apply/production-fail.log", "plan/broken.log"} {
		for line := range strings.Lines(string(seedSample(f, name))) {
			f.Add(strings.TrimSuffix(line, "\n"))
		}
	}
	r := logReader{Root: fuzzRoot, Units: paths(fuzzUnits(f))}
	f.Fuzz(func(t *testing.T, line string) {
		if strings.Contains(line, "\n") {
			return // the log is read a line at a time
		}
		events := r.events([]byte(line))

		if len(events) == 0 {
			t.Fatalf("events(%q) = none, want one at least", line)
		}
		for _, e := range events {
			if strings.Contains(e.Text, "\n") {
				t.Errorf("events(%q) holds %q, more than a line", line, e.Text)
			}
			if e.Kind == EventText && (len(events) != 1 || e.Text != line) {
				t.Errorf("events(%q) = %+v, want the line as text alone", line, events)
			}
			if e.Kind != EventMockOutputs && !e.MockFrom.IsZero() {
				t.Errorf("events(%q) = %+v, mock outputs in an event of another kind", line, e)
			}
			for _, p := range []unit.Path{e.Unit, e.MockFrom} {
				if again, err := unit.ParsePath(p.String()); !p.IsZero() && (err != nil || again != p) {
					t.Errorf("events(%q) names %q, no path from the root", line, p)
				}
			}
		}
	})
}

func FuzzReport(f *testing.F) {
	for _, name := range []string{"plan/production.report.json", "apply/production-fail.report.json", "plan/broken.report.json"} {
		f.Add(seedSample(f, name))
	}
	units := fuzzUnits(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		results, err := readReport(data, fuzzRoot, units)
		if err != nil {
			return
		}

		failed := map[unit.Path]bool{}
		for _, r := range results {
			if !slices.ContainsFunc(units, func(u Unit) bool { return u.Path == r.Unit }) {
				t.Errorf("readReport(%q) has a result of %s, no unit of the run", data, r.Unit)
			}
			failed[r.Unit] = failed[r.Unit] || r.Status == StatusFailed
		}
		for _, r := range results {
			if !r.Ancestor.IsZero() && (r.Reason != ReasonAncestorError || !failed[r.Ancestor]) {
				t.Errorf("readReport(%q) has %s needing %s, which didn't fail it", data, r.Unit, r.Ancestor)
			}
		}
	})
}

// Discovery parts the units find lists into those a run of each verb runs
// and those it leaves out: each is one or the other.
func FuzzFind(f *testing.F) {
	f.Add(seedSample(f, "find/estate.json"))
	// A hand-made find whose exclude blocks the demo world has none of.
	f.Add([]byte(`[{"type": "unit", "path": "a"}, {"type": "unit", "path": "b", "dependencies": ["a", "../x"],
		"exclude": {"if": true, "actions": ["apply"], "exclude_dependencies": true}}]`))
	f.Fuzz(func(t *testing.T, data []byte) {
		found, err := readFind(data, unit.Root())
		if err != nil {
			return
		}

		for i, u := range found {
			p, err := unit.ParsePath(u.listed)
			if err != nil {
				return // a unit outside the root, which placing it refuses
			}
			found[i].Path = p
		}
		for _, verb := range []config.Verb{config.VerbPlan, config.VerbOutput, config.VerbApply, config.VerbDestroy} {
			d, err := exclude(found, verb)
			if err != nil {
				continue
			}
			if len(d.Units)+len(d.Excluded) != len(found) {
				t.Errorf("exclude(readFind(%q), %s) runs %d and leaves out %d of %d units", data, verb, len(d.Units), len(d.Excluded), len(found))
			}
		}
	})
}
