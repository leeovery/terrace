//go:build integration

package terragrunt_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
func sized(rows, columns int) string { return filled("0123456789abcdef", rows, columns) }

// filled is a module whose output o is fill, rows times columns times,
// and whose output secret is sensitive.
func filled(fill string, rows, columns int) string {
	return fmt.Sprintf("resource \"terraform_data\" \"x\" {\n  input = \"x\"\n}\n\n"+
		"output \"o\" {\n  value = join(\"\", [for i in range(%d) : join(\"\", [for j in range(%d) : \"%s\"])])\n}\n\n"+
		"output \"secret\" {\n  value     = \"hunter2\"\n  sensitive = true\n}\n", rows, columns, fill)
}

// sizedUnit is a scratch unit of TestOutputsReadOutputsOfAnySize: its
// config, and what its o is filled with, how many times.
type sizedUnit struct {
	config, fill string
	times        int
}

// A unit's outputs are read whole whatever their size, though Terragrunt
// logs a tool's output in messages of at most 32 KiB: one over 32 KiB, one
// over a megabyte, each read beside units whose hooks print to stdout and
// stderr as they run, which the log keeps apart (spec 3.4.15). Outputs of
// characters of two, three and four bytes are read whole, or, where the
// log cut a character between two messages, which its bytes are gone
// from, none, the row saying so: never a value the log changed.
func TestOutputsReadOutputsOfAnySize(t *testing.T) {
	d := newDemo(t, "applied")
	c := d.client()
	hook := "terraform {\n  before_hook \"pre\" {\n    commands = [\"output\"]\n" +
		"    execute  = [\"sh\", \"-c\", \"for i in 1 2 3 4 5 6 7 8; do echo hook-$i; echo hook-$i >&2; done\"]\n  }\n}\n"
	units := map[string]sizedUnit{
		"kib":      {"", "0123456789abcdef", 100 * 25},
		"mib":      {"", "0123456789abcdef", 1000 * 70},
		"hooked-a": {hook, "0123456789abcdef", 200 * 25},
		"hooked-b": {hook, "0123456789abcdef", 200 * 25},
		"two":      {"", "é", 100 * 400},
		"three":    {"", "€", 100 * 400},
		"four":     {"", "😀", 100 * 400},
	}
	hcl, modules := map[string]string{}, map[string]string{}
	for name, u := range units {
		hcl[name], modules[name] = u.config, filled(u.fill, 100, u.times/100)
	}
	scratch := applyScratch(t, d, c, hcl, modules)

	got, err := c.Outputs(t.Context(), terragrunt.OutputsInput{
		Root: d.root, Units: scratch, Dir: gittest.TempDir(t), LogFile: logFile(t),
	})

	if err != nil {
		t.Fatalf("Outputs() error = %v", err)
	}
	for _, r := range got {
		u := units[strings.TrimPrefix(r.Unit.String(), "scratch/")]
		whole := r.Err == nil && len(r.Outputs) == 2 && string(r.Outputs[0].Value) == `"`+strings.Repeat(u.fill, u.times)+`"`
		cut := errors.Is(r.Err, terragrunt.ErrCutOutputs) && r.Outputs == nil && u.fill != "0123456789abcdef"
		if !whole && !cut {
			t.Errorf("Outputs() of %s = %d outputs, %v; want o whole, %d times %q, or none where the log cut a character", r.Unit, len(r.Outputs), r.Err, u.times, u.fill)
		}
	}
}

// A hook that prints with no newline glues the log's next line onto its
// output, here a piece of another unit's big output, which OpenTofu
// prints slowly so the hook's write comes between its pieces: the line is
// parted, and both units read whole.
func TestOutputsPartALogLineGluedToAHooksOutput(t *testing.T) {
	d := newDemo(t, "applied")
	d.env = slices.DeleteFunc(d.env, func(v string) bool { return strings.HasPrefix(v, "TG_TF_PATH=") })
	c := d.client()
	slow := filepath.Join(d.world, "slow-tofu")
	writeFile(t, slow, "#!/bin/sh\nif [ \"$1\" = output ]; then\n  tmp=$(mktemp -d)\n  tofu \"$@\" > \"$tmp/out\" || exit $?\n"+
		"  cd \"$tmp\" && split -b 20000 out part && for f in part*; do cat \"$f\"; sleep 0.2; done\n  exit 0\nfi\nexec tofu \"$@\"\n")
	if err := os.Chmod(slow, 0o755); err != nil {
		t.Fatal(err)
	}
	glue := "terraform {\n  before_hook \"pre\" {\n    commands = [\"output\"]\n    execute  = [\"sleep\", \"1.5\"]\n  }\n" +
		"  after_hook \"post\" {\n    commands = [\"output\"]\n    execute  = [\"sh\", \"-c\", \"printf no-newline\"]\n  }\n}\n"
	units := applyScratch(t, d, c,
		map[string]string{"big": "terraform_binary = \"" + slow + "\"\n", "glue": glue},
		map[string]string{"big": sized(1000, 25), "glue": sized(10, 25)})
	var texts []string

	got, err := c.Outputs(t.Context(), terragrunt.OutputsInput{
		Root: d.root, Units: units, Dir: gittest.TempDir(t), LogFile: logFile(t),
		Events: func(e terragrunt.Event) {
			if e.Kind == terragrunt.EventText {
				texts = append(texts, e.Text)
			}
		},
	})

	if err != nil {
		t.Fatalf("Outputs() error = %v", err)
	}
	want := map[string]int{"big": 1000 * 25, "glue": 10 * 25}
	for _, r := range got {
		name := strings.TrimPrefix(r.Unit.String(), "scratch/")
		if r.Err != nil || len(r.Outputs) != 2 || string(r.Outputs[0].Value) != `"`+strings.Repeat("0123456789abcdef", want[name])+`"` {
			t.Errorf("Outputs() of %s = %d outputs, %v; want o whole, of %d bytes", r.Unit, len(r.Outputs), r.Err, 16*want[name])
		}
	}
	if !slices.Contains(texts, "no-newline") {
		t.Errorf("the read's text = %q, want the hook's output, parted from the log's line", texts)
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
