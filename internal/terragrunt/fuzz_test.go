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
	for _, name := range []string{"plan/production.log", "apply/production-fail.log", "plan/broken.log", "plan/no-outputs.log",
		"destroy/failed.log", "destroy/interrupted.log", "plan/destroy-failed.log", "destroy/before-opentofu.log", "destroy/hook-interrupted.log",
		"apply/queued-interrupted.log", "destroy/queued-interrupted.log", "destroy/config-failed.log", "apply/config-failed-interrupted.log",
		"apply/hook-go-trace.log", "apply/hook-failed-interrupted.log", "apply/hook-forwarded.log", "apply/tofu-forwarded.log"} {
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
			if e.Kind == EventText && (len(events) != 1 || e.Text != strings.TrimLeft(line, "\r")) {
				t.Errorf("events(%q) = %+v, want the line as text alone, but for the carriage returns that lead it", line, events)
			}
			if e.Kind != EventMockOutputs && (!e.MockFrom.IsZero() || e.MockOutside != "") {
				t.Errorf("events(%q) = %+v, mock outputs in an event of another kind", line, e)
			}
			if e.Kind == EventMockOutputs && e.MockFrom.IsZero() == (e.MockOutside == "") {
				t.Errorf("events(%q) = %+v, want mock outputs read from a unit or from outside the root, not both", line, e)
			}
			if e.Kind == EventRetry && e.Unit.IsZero() {
				t.Errorf("events(%q) = %+v, a retry of no unit", line, e)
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
	// A down run's report, as Terragrunt 1.1.6 gives it: the unit it ran
	// and failed, service, an early exit.
	f.Add([]byte(`[
		{"Name": "acme-prod/production/ops/eu-west-1/alarms", "Result": "succeeded"},
		{"Name": "acme-prod/production/api/eu-west-1/service", "Result": "early exit", "Reason": "ancestor error", "Cause": "database"},
		{"Name": "acme-prod/production/api/eu-west-1/database", "Result": "early exit", "Reason": "ancestor error", "Cause": "vpc"},
		{"Name": "acme-prod/production/platform/eu-west-1/vpc", "Result": "early exit", "Reason": "ancestor error"}
	]`))
	units := fuzzUnits(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		results, err := readReport(data, fuzzRoot, units)
		if err != nil {
			return
		}

		for _, r := range results {
			if !slices.ContainsFunc(units, func(u Unit) bool { return u.Path == r.Unit }) {
				t.Errorf("readReport(%q) has a result of %s, no unit of the run", data, r.Unit)
			}
		}
		for _, run := range []runArgs{{Tool: []string{"apply"}}, {Tool: []string{"destroy"}, Down: true}} {
			ord := run.order(units)
			read := slices.Clone(results)
			if ord.down {
				read, _ = ord.misnamed(read)
			}
			fuzzAncestors(t, data, ord, ord.ancestors(read))
		}
	})
}

// fuzzAncestors checks the results of a report's data, read in ord: an
// early exit's ancestor is a unit it waits on that stopped it, failed or
// exited early itself; and a down run's early exit waits on a unit that
// stopped.
func fuzzAncestors(t *testing.T, data []byte, ord order, results []Result) {
	t.Helper()
	status := map[unit.Path]Status{}
	for _, r := range results {
		status[r.Unit] = r.Status
	}
	for _, r := range results {
		stoppedIt := status[r.Ancestor] == StatusFailed || status[r.Ancestor] == StatusEarlyExit
		if !r.Ancestor.IsZero() && (r.Reason != ReasonAncestorError || !stoppedIt || !slices.Contains(ord.waits[r.Unit], r.Ancestor)) {
			t.Errorf("ancestors(%q), down %v, has %s needing %s, which it doesn't wait on or didn't stop it", data, ord.down, r.Unit, r.Ancestor)
		}
		if ord.down && r.Status == StatusEarlyExit && !slices.ContainsFunc(ord.waits[r.Unit], func(p unit.Path) bool { return stopped(status[p]) }) {
			t.Errorf("misnamed(%q) left %s an early exit, though no unit it waits on stopped", data, r.Unit)
		}
	}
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

// A version reads back as itself, ordered neither before nor after
// itself; what isn't one is ErrUnreadableVersion.
func FuzzParseVersion(f *testing.F) {
	for _, s := range []string{"v1.1.6", "1.12.1", "v1.13.0-beta1", "1.7.0-rc1", "latest", "01.1.6", "1.1", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, err := ParseVersion(s)
		if err != nil {
			if !errors.Is(err, ErrUnreadableVersion) {
				t.Errorf("ParseVersion(%q) error = %v, want ErrUnreadableVersion", s, err)
			}
			return
		}

		again, err := ParseVersion(v.String())

		if err != nil || again != v || v.Before(again) || again.Before(v) {
			t.Errorf("ParseVersion(%q) = %s, read back as %s, %v, want itself", s, v, again, err)
		}
	})
}

// A unit's tool is OpenTofu or Terraform at its minimum or later, or a
// *VersionError naming the unit and what it said.
func FuzzToolVersion(f *testing.F) {
	for _, s := range []string{"OpenTofu v1.12.1", "Terraform v1.9.8", "OpenTofu v1.6.2", "Terraform v1.7.0-rc1", "Tofoo v1.8.0", "OpenTofu", ""} {
		f.Add(s)
	}
	u, err := unit.ParsePath("acme-prod/a")
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, line string) {
		v, err := toolVersion(line, u)

		if e, ok := errors.AsType[*VersionError](err); ok {
			if e.Unit != u || !strings.Contains(line, e.Found) {
				t.Errorf("toolVersion(%q) refused %+v, want %s refused for what it said", line, e, u)
			}
			return
		}
		if err != nil || (v.Tool != ToolOpenTofu && v.Tool != ToolTerraform) || v.Version.Before(v.Tool.Minimum()) {
			t.Errorf("toolVersion(%q) = %s %s, %v, want OpenTofu or Terraform at its minimum or later", line, v.Tool, v.Version, err)
		}
	})
}
