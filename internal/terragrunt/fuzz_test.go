package terragrunt

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
	for _, name := range []string{"plan/production.log", "apply/production-fail.log", "plan/broken.log", "plan/no-outputs.log"} {
		for line := range strings.Lines(string(seedSample(f, name))) {
			f.Add(strings.TrimSuffix(line, "\n"))
		}
	}
	r := logReader{Root: fuzzRoot, Units: paths(fuzzUnits(f))}
	f.Fuzz(func(t *testing.T, line string) {
		if strings.Contains(line, "\n") {
			return // the log is read a line at a time
		}
		m := r.read([]byte(line))
		events := m.events()

		if len(events) == 0 {
			t.Fatalf("events(%q) = none, want one at least", line)
		}
		var texts []string
		for _, e := range events {
			texts = append(texts, e.Text)
		}
		if got := strings.Join(texts, "\n"); got != strings.TrimSuffix(m.msg, "\n") {
			t.Errorf("events(%q) read %q, want its message %q a line each", line, got, m.msg)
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
	for _, name := range []string{"plan/production.report.json", "apply/production-fail.report.json", "plan/broken.report.json", "plan/ignored.report.json", "plan/no-outputs.report.json"} {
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

// The units discovery reads from find are those find listed, each once and
// as it named them from the folder it ran in: a unit's path from the root,
// joined to the root's path from that folder, is find's own, and so is each
// dependency kept. A unit outside the root is refused, never renamed.
func FuzzFind(f *testing.F) {
	f.Add(seedSample(f, "find/estate.json"), "")
	f.Add(seedSample(f, "find/changed-below-the-top.json"), "live")
	f.Add([]byte(`[{"type": "unit", "path": "live/a"}, {"type": "unit", "path": "live/b", "dependencies": ["live/a", "../x", "other/c"]}]`), "live")
	f.Add([]byte(`[{"type": "unit", "path": "lived/a"}, {"type": "unit", "path": "live/./a/"}]`), "live")
	f.Fuzz(func(t *testing.T, data []byte, prefix string) {
		found, err := readFind(data)
		if err != nil {
			return
		}
		s := scope{dir: "/top"}
		if p, err := unit.ParsePath(prefix); err == nil && !p.IsRoot() {
			s.prefix = p.String()
		}

		units, err := s.units(found)

		if outside, ok := errors.AsType[*OutsideError](err); ok {
			if _, in := s.fromRoot(outside.Unit); in {
				t.Errorf("units(readFind(%q)) refused %s, inside the root %q", data, outside.Unit, s.prefix)
			}
			return
		}
		if err != nil || len(units) != len(found) {
			t.Fatalf("units(readFind(%q)) = %d units, %v, want find's %d", data, len(units), err, len(found))
		}
		for i, u := range units {
			if got := path.Join(s.prefix, u.Path.String()); got != path.Clean(found[i].path) {
				t.Errorf("units(readFind(%q)) read %s as %s, which is %s from the top", data, found[i].path, u.Path, got)
			}
			for _, d := range u.Dependencies {
				if !slices.ContainsFunc(found[i].deps, func(listed string) bool { return path.Clean(listed) == path.Join(s.prefix, d.String()) }) {
					t.Errorf("units(readFind(%q)) gave %s the dependency %s, which find didn't list", data, u.Path, d)
				}
			}
		}
	})
}
