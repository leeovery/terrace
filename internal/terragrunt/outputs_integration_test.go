//go:build integration

package terragrunt_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/git/gittest"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// excludingOutput are scratch units an exclude block takes out of output,
// or doesn't: b's takes it and its dependency a out; command's if reads
// the command, which is output; planned's reads it too, and holds for a
// plan alone.
func excludingOutput() map[string]string {
	return map[string]string{
		"a": "",
		"b": "dependency \"a\" {\n  config_path  = \"../a\"\n  mock_outputs = { o = \"m\" }\n}\n" +
			"exclude {\n  if                   = true\n  actions              = [\"output\"]\n  exclude_dependencies = true\n}\n",
		"command": "exclude {\n  if      = get_terraform_command() == \"output\"\n  actions = [\"all\"]\n}\n",
		"planned": "exclude {\n  if      = get_terraform_command() == \"plan\"\n  actions = [\"all\"]\n}\n",
		"secret":  "",
	}
}

// One run of output reads every unit: each unit's outputs are its own, read
// from the line of the log that names it, a sensitive one without its
// value (spec 3.4.15). Terragrunt alone says which units it leaves out,
// with its reason: those an exclude block takes out, a dependent's
// exclude_dependencies among them, and one whose if reads the command. A
// unit whose read fails says so on its row, and fails no other.
func TestOutputsReadEveryUnitInOneRun(t *testing.T) {
	d := newDemo(t, "applied")
	c := d.client()
	applyScratch(t, d, c, excludingOutput(), map[string]string{
		"secret": "output \"password\" {\n  value     = \"hunter2\"\n  sensitive = true\n}\n\noutput \"port\" {\n  value = 5432\n}\n",
	})
	writeScratch(t, d, map[string]string{"broken": "terraform {\n  source = \"file:///no/such/module\"\n}\n"})
	units := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "scratch")})
	database := d.discover(t, c, terragrunt.DiscoverInput{Target: mustPath(t, "acme-prod/production/api/eu-west-1/database")})
	runDir := gittest.TempDir(t)

	got, err := c.Outputs(t.Context(), terragrunt.OutputsInput{
		Root: d.root, Units: append(units, database...), Dir: runDir, LogFile: logFile(t),
	})

	if err != nil {
		t.Fatalf("Outputs() error = %v", err)
	}
	read := map[unit.Path]terragrunt.UnitOutputs{}
	for _, r := range got {
		read[r.Unit] = r
	}
	for _, name := range []string{"a", "b", "command"} {
		if r := read[mustPath(t, "scratch/"+name)]; r.Status != terragrunt.StatusExcluded || r.Reason != terragrunt.ReasonExcludeBlock || r.Outputs != nil {
			t.Errorf("Outputs() of scratch/%s = %+v, want it excluded by its exclude block, with no outputs", name, r)
		}
	}
	if r := read[mustPath(t, "scratch/planned")]; r.Status != terragrunt.StatusSucceeded || len(r.Outputs) != 1 || string(r.Outputs[0].Value) != `"v"` {
		t.Errorf("Outputs() of scratch/planned = %+v, want its o", r)
	}
	if r := read[mustPath(t, "scratch/secret")]; len(r.Outputs) != 2 || !r.Outputs[0].Sensitive || r.Outputs[0].Value != nil || string(r.Outputs[1].Value) != "5432" {
		t.Errorf("Outputs() of scratch/secret = %+v, want the password without its value, and the port", r)
	}
	if r := read[database[0].Path]; len(r.Outputs) != 1 || r.Outputs[0].Name != "endpoint" || !strings.Contains(string(r.Outputs[0].Value), "rds.amazonaws.com") {
		t.Errorf("Outputs() of %s = %+v, want its endpoint", database[0].Path, r)
	}
	if r := read[mustPath(t, "scratch/broken")]; r.Status != terragrunt.StatusFailed || r.Outputs != nil {
		t.Errorf("Outputs() of scratch/broken = %+v, want it failed, with no outputs", r)
	}
	if row := fmt.Sprintf("%+v", got); strings.Contains(row, "hunter2") {
		t.Errorf("Outputs() = %s, which quotes a sensitive value", row)
	}
	rec := c.Runner.(*recording)
	d.sample(t, "output/read.log", rec.streamedOutput(), runDir, sampleRun)
	d.sampleReport(t, "output/read.report.json", runDir, runDir, sampleRun)
	d.sample(t, "output/units.txt", []byte(unitList(append(units, database...))))
}

// sized is a module whose output o is a string of rows times columns of
// sixteen bytes, and whose output secret is sensitive.
func sized(rows, columns int) string {
	return fmt.Sprintf("resource \"terraform_data\" \"x\" {\n  input = \"x\"\n}\n\n"+
		"output \"o\" {\n  value = join(\"\", [for i in range(%d) : join(\"\", [for j in range(%d) : \"0123456789abcdef\"])])\n}\n\n"+
		"output \"secret\" {\n  value     = \"hunter2\"\n  sensitive = true\n}\n", rows, columns)
}

// A unit's outputs are read whole whatever their size, though Terragrunt
// logs a tool's output in messages of at most 32 KiB: one over 32 KiB, one
// over a megabyte, each read beside units whose hooks print to stdout and
// stderr as they run, which the log keeps apart (spec 3.4.15).
func TestOutputsReadOutputsOfAnySize(t *testing.T) {
	d := newDemo(t, "applied")
	c := d.client()
	hook := "terraform {\n  before_hook \"pre\" {\n    commands = [\"output\"]\n" +
		"    execute  = [\"sh\", \"-c\", \"for i in 1 2 3 4 5 6 7 8; do echo hook-$i; echo hook-$i >&2; done\"]\n  }\n}\n"
	hcl := map[string]string{"kib": "", "mib": "", "hooked-a": hook, "hooked-b": hook}
	modules := map[string]string{"kib": sized(100, 25), "mib": sized(1000, 70), "hooked-a": sized(200, 25), "hooked-b": sized(200, 25)}
	units := applyScratch(t, d, c, hcl, modules)

	got, err := c.Outputs(t.Context(), terragrunt.OutputsInput{
		Root: d.root, Units: units, Dir: gittest.TempDir(t), LogFile: logFile(t),
	})

	if err != nil {
		t.Fatalf("Outputs() error = %v", err)
	}
	want := map[string]int{"kib": 100 * 25, "mib": 1000 * 70, "hooked-a": 200 * 25, "hooked-b": 200 * 25}
	for _, r := range got {
		name := strings.TrimPrefix(r.Unit.String(), "scratch/")
		if r.Err != nil || len(r.Outputs) != 2 || string(r.Outputs[0].Value) != `"`+strings.Repeat("0123456789abcdef", want[name])+`"` {
			t.Errorf("Outputs() of %s = %d outputs, %v; want o whole, of %d bytes", r.Unit, len(r.Outputs), r.Err, 16*want[name])
		}
	}
}

// unitList is units' paths, a line each, in their order.
func unitList(units []terragrunt.Unit) string {
	var b strings.Builder
	for _, u := range units {
		b.WriteString(u.Path.String() + "\n")
	}
	return b.String()
}

// A run of output Terragrunt fails before any unit runs is an error in
// Terragrunt's words, as for a unit's config it can't parse.
func TestOutputsRefuseARunTerragruntFails(t *testing.T) {
	d := newDemo(t, "fresh")
	writeScratch(t, d, map[string]string{"u": "terraform {\n"})
	path := filepath.Join(d.root, "scratch", "u")

	_, err := d.client().Outputs(t.Context(), terragrunt.OutputsInput{
		Root: d.root, Units: []terragrunt.Unit{{Path: mustPath(t, "scratch/u")}}, Dir: gittest.TempDir(t), LogFile: logFile(t),
	})

	if e, ok := errors.AsType[*terragrunt.Error](err); !ok || e.Said == "" {
		t.Errorf("Outputs() of %s = %v, want a *terragrunt.Error in Terragrunt's words", path, err)
	}
	wantKind(t, err, errkind.KindConfig)
}
