package terragrunt_test

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/runner/runnertest"
	"github.com/leeovery/terrace/internal/terragrunt"
	"github.com/leeovery/terrace/internal/unit"
)

// outputRun is how a scripted run of output over units goes: its log and
// report, and how Terragrunt ended it.
type outputRun struct {
	units  []unit.Path
	args   []string
	log    []byte
	report []byte
	err    error
}

// read reads r's units' outputs from sampleRoot under profile, its runner
// a fake answering as r says, terrace's own environment holding a profile
// and output arguments of the user's own.
func (r outputRun) read(t *testing.T, profile config.ProfileName) ([]terragrunt.UnitOutputs, *runnertest.Fake, error) {
	t.Helper()
	return r.readWith(t, profile, nil)
}

// readWith is read, handing the run's events to events.
func (r outputRun) readWith(t *testing.T, profile config.ProfileName, events func(terragrunt.Event)) ([]terragrunt.UnitOutputs, *runnertest.Fake, error) {
	t.Helper()
	runDir := t.TempDir()
	units := make([]terragrunt.Unit, len(r.units))
	for i, u := range r.units {
		units[i] = terragrunt.Unit{Path: u}
	}
	tail := slices.Concat([]string{"--experiment", "optional-dependency-outputs", "--no-dependency-outputs", "--", "output"}, r.args)
	files := map[string][]byte{}
	if r.report != nil {
		files[filepath.Join(runDir, "report.json")] = []byte(strings.ReplaceAll(string(r.report), sampleRun, runDir))
	}
	fake := runnertest.New()
	fake.SeedStream(sampleRoot, runArgv(runDir, r.units, tail...), runnertest.Streamed{Files: files, Stdout: r.log, Err: r.err})
	c := terragrunt.Client{Runner: fake, Environ: []string{"PATH=/usr/bin:/bin", "AWS_PROFILE=admin", "TF_CLI_ARGS_output=-raw"}}
	got, err := c.Outputs(t.Context(), terragrunt.OutputsInput{
		Root: sampleRoot, Units: units, Profile: profile, Dir: runDir, LogFile: logFile(t), Events: events,
		Args: r.args,
	})
	return got, fake, err
}

// sampledRead is the run the samples hold: one run of output over scratch's
// units and api/database.
func sampledRead(t *testing.T) outputRun {
	t.Helper()
	var units []unit.Path
	for line := range strings.Lines(string(readSample(t, "output/units.txt"))) {
		units = append(units, mustPath(t, strings.TrimSpace(line)))
	}
	return outputRun{
		units:  units,
		log:    readSample(t, "output/read.log"),
		report: readSample(t, "output/read.report.json"),
		err:    runnertest.Exit(1),
	}
}

// byUnit is reads by their units.
func byUnit(reads []terragrunt.UnitOutputs) map[string]terragrunt.UnitOutputs {
	out := map[string]terragrunt.UnitOutputs{}
	for _, r := range reads {
		out[r.Unit.String()] = r
	}
	return out
}

// One run of output reads every unit, in the order given: each unit's
// outputs are those of the log's line that names it, sorted by name; each
// unit Terragrunt left out is so, with its reason; and a unit whose read
// failed says so on its row, failing none other, nor the read (spec
// 3.1.7, 3.4.15).
func TestOutputsReadEveryUnitFromOneRun(t *testing.T) {
	r := sampledRead(t)

	got, _, err := r.read(t, "")

	if err != nil {
		t.Fatalf("Outputs() error = %v", err)
	}
	if paths := unitsOf(got); !slices.Equal(paths, r.units) {
		t.Errorf("Outputs() read %v, want %v, in their order", paths, r.units)
	}
	reads := byUnit(got)
	if o := reads["acme-prod/production/api/eu-west-1/database"].Outputs; fmt.Sprint(stringed(o)) != `[{endpoint false "acme-prod-api.c9x2k4mzt1qa.eu-west-1.rds.amazonaws.com:5432"}]` {
		t.Errorf("Outputs() of database = %v, want its endpoint", stringed(o))
	}
	if o := reads["scratch/planned"].Outputs; fmt.Sprint(stringed(o)) != `[{o false "v"}]` {
		t.Errorf("Outputs() of scratch/planned = %v, want its o", stringed(o))
	}
	for _, name := range []string{"scratch/a", "scratch/b", "scratch/command"} {
		if r := reads[name]; r.Status != terragrunt.StatusExcluded || r.Reason != terragrunt.ReasonExcludeBlock || r.Outputs != nil {
			t.Errorf("Outputs() of %s = %+v, want it excluded by its exclude block", name, r)
		}
	}
	if r := reads["scratch/broken"]; r.Status != terragrunt.StatusFailed || !strings.Contains(r.Cause, "no/such/module") || r.Outputs != nil {
		t.Errorf("Outputs() of scratch/broken = %+v, want it failed, saying why", r)
	}
}

func unitsOf(reads []terragrunt.UnitOutputs) []unit.Path {
	out := make([]unit.Path, len(reads))
	for i, r := range reads {
		out[i] = r.Unit
	}
	return out
}

// stringed is outputs with their values as text, for a test's message.
func stringed(outputs []terragrunt.Output) []string {
	out := make([]string, len(outputs))
	for i, o := range outputs {
		out[i] = fmt.Sprintf("{%s %t %s}", o.Name, o.Sensitive, o.Value)
	}
	return out
}

// The read runs under the plan profile's clean environment, which takes
// out the user's own output arguments, with terrace's own that make output
// print JSON in the environment, never among its arguments, and the tiers'
// output_args after the command (spec 6.1.2, 6.2, 2.3.9).
func TestOutputsReadUnderThePlanProfileWithJSON(t *testing.T) {
	u := mustPath(t, "scratch/planned")
	r := outputRun{
		units:  []unit.Path{u},
		args:   []string{"-lock=false"},
		log:    []byte(toolLine("stdout", u.String(), []string{"output", "-lock=false"}, "{}\n")),
		report: succeeded([]terragrunt.Unit{{Path: u}}),
	}

	got, fake, err := r.read(t, "acme-prod")

	if err != nil || len(got) != 1 || got[0].Outputs == nil || len(got[0].Outputs) != 0 {
		t.Fatalf("Outputs() = %+v, %v, want planned's, none", got, err)
	}
	env := fake.Ran()[0].Env
	var cliArgs []string
	for _, kv := range env {
		if strings.HasPrefix(kv, "TF_CLI_ARGS_output=") {
			cliArgs = append(cliArgs, kv)
		}
	}
	if !slices.Contains(env, "AWS_PROFILE=acme-prod") || slices.Contains(env, "AWS_PROFILE=admin") || !slices.Equal(cliArgs, []string{"TF_CLI_ARGS_output=-json"}) {
		t.Errorf("the read ran with %v, want the plan profile's clean environment, and TF_CLI_ARGS_output=-json alone", env)
	}
}

// A sensitive output keeps no value, from the moment it's read (spec
// 3.4.15).
func TestOutputsHoldNoSensitiveValue(t *testing.T) {
	got, _, err := sampledRead(t).read(t, "")

	o := byUnit(got)["scratch/secret"].Outputs
	if err != nil || len(o) != 2 || o[0].Name != "password" || !o[0].Sensitive || o[0].Value != nil || string(o[1].Value) != "5432" {
		t.Errorf("Outputs() of scratch/secret = %v, %v; want the password sensitive with no value, then the port", stringed(o), err)
	}
	if s := fmt.Sprintf("%#v", got); strings.Contains(s, "hunter2") {
		t.Errorf("Outputs() holds the sensitive value: %s", s)
	}
}

// JSON terrace can't read is that unit's row's fault, without the words
// JSON's own error would give, which may quote a value: the other units'
// reads stand.
func TestOutputsMarkJSONTheyCantReadOnItsRow(t *testing.T) {
	a, b := mustPath(t, "scratch/a"), mustPath(t, "scratch/b")
	r := outputRun{
		units: []unit.Path{a, b},
		log: []byte(toolLine("stdout", "scratch/a", []string{"output"}, `{"password": {"sensitive": true, "value": "hunter2"`+"\n") +
			toolLine("stdout", "scratch/b", []string{"output"}, `{"o": {"sensitive": false, "value": "v"}}`+"\n")),
		report: succeeded([]terragrunt.Unit{{Path: a}, {Path: b}}),
	}

	got, _, err := r.read(t, "")

	reads := byUnit(got)
	if err != nil || !errors.Is(reads["scratch/a"].Err, terragrunt.ErrUnreadableOutputs) || reads["scratch/a"].Outputs != nil {
		t.Errorf("Outputs() of scratch/a = %+v, %v; want ErrUnreadableOutputs on its row", reads["scratch/a"], err)
	}
	if kind, _ := errkind.Of(reads["scratch/a"].Err); kind != errkind.KindVersion || strings.Contains(fmt.Sprint(reads["scratch/a"].Err), "hunter2") {
		t.Errorf("scratch/a's error = %v, kind %q; want kind version, quoting nothing", reads["scratch/a"].Err, kind)
	}
	if o := reads["scratch/b"].Outputs; fmt.Sprint(stringed(o)) != `[{o false "v"}]` {
		t.Errorf("Outputs() of scratch/b = %v, want its o", stringed(o))
	}
}

// A run Terragrunt fails before any unit runs is an error in its words:
// of kind version where it refuses the experiment the read runs under,
// else as Terragrunt says.
func TestOutputsRefuseARunTerragruntFailed(t *testing.T) {
	tests := []struct {
		name, said string
		kind       errkind.Kind
	}{
		{"of the experiment refused", "unknown experiment optional-dependency-outputs", errkind.KindVersion},
		{"of config it can't parse", "scratch/u/terragrunt.hcl:2,1-1: Unclosed configuration block", errkind.KindConfig},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line, err := json.Marshal(map[string]string{"level": "error", "msg": tt.said})
			if err != nil {
				t.Fatal(err)
			}
			r := outputRun{units: []unit.Path{mustPath(t, "scratch/u")}, log: append(line, '\n'), err: runnertest.Exit(1)}

			_, _, err = r.read(t, "")

			if e, ok := errors.AsType[*terragrunt.Error](err); !ok || !strings.Contains(e.Said, tt.said) {
				t.Errorf("Outputs() error = %v, want a *terragrunt.Error saying %q", err, tt.said)
			}
			wantKind(t, err, tt.kind)
		})
	}
}

// A unit's output is joined as the tool wrote it: Terragrunt logs it in
// messages of at most 32 KiB, cut anywhere, a string's middle among them,
// and a newline is added nowhere the tool wrote none. An attempt a retry
// follows leaves nothing of its output.
func TestOutputsJoinAUnitsOutputAsTheToolWroteIt(t *testing.T) {
	u := mustPath(t, "scratch/big")
	value := strings.Repeat("0123456789-", 9000)
	printed := `{"big": {"sensitive": false, "value": "` + value + `"}}` + "\n"
	var log strings.Builder
	log.WriteString(toolLine("stdout", u.String(), []string{"output"}, `{"big": {"sensitive": false, "value": "attempt one`))
	log.WriteString(logLine("warn", u.String(), "Encountered retryable error: any\nAttempt 1 of 2. Waiting 1 second(s) before retrying..."))
	for piece := range slices.Chunk([]byte(printed), 32768) {
		log.WriteString(toolLine("stdout", u.String(), []string{"output"}, string(piece)))
	}
	r := outputRun{units: []unit.Path{u}, log: []byte(log.String()), report: succeeded([]terragrunt.Unit{{Path: u}})}

	got, _, err := r.read(t, "")

	if err != nil || len(got) != 1 || got[0].Err != nil || len(got[0].Outputs) != 1 {
		t.Fatalf("Outputs() = %+v, %v; want big's one output", got, err)
	}
	if v := string(got[0].Outputs[0].Value); v != `"`+value+`"` {
		t.Errorf("Outputs() of big = %d bytes, want the %d of its value, whole", len(v), len(value)+2)
	}
}

// The units' output, which holds secrets in clear, reaches no event; what
// else the run says does.
func TestOutputsHandNoEventTheirOutput(t *testing.T) {
	u := mustPath(t, "scratch/secret")
	r := outputRun{
		units: []unit.Path{u},
		log: []byte(toolLine("stdout", u.String(), []string{"output"}, `{"password": {"sensitive": true, "value": "hunter2"}}`+"\n") +
			toolLine("stderr", u.String(), []string{"output"}, "a warning\n")),
		report: succeeded([]terragrunt.Unit{{Path: u}}),
	}
	var events []terragrunt.Event

	_, _, err := r.readWith(t, "", func(e terragrunt.Event) { events = append(events, e) })

	if err != nil {
		t.Fatalf("Outputs() error = %v", err)
	}
	if s := fmt.Sprintf("%+v", events); strings.Contains(s, "hunter2") || !strings.Contains(s, "a warning") {
		t.Errorf("the read's events = %s, want the warning, and no output", s)
	}
}

// A line that isn't the log's, which may be a piece of a unit's output,
// never becomes the words of a read Terragrunt fails.
func TestOutputsKeepTextOutOfTheirError(t *testing.T) {
	r := outputRun{units: []unit.Path{mustPath(t, "scratch/u")}, log: []byte("hunter2\n"), err: runnertest.Exit(1)}

	_, _, err := r.read(t, "")

	if e, ok := errors.AsType[*terragrunt.Error](err); !ok || strings.Contains(e.Said, "hunter2") || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("Outputs() error = %v, want a *terragrunt.Error that doesn't quote the text", err)
	}
}

// A read streams through a log file, as a plan does: given none, it's
// ErrNoLogFile, and nothing runs.
func TestOutputsNeedALogFile(t *testing.T) {
	fake := runnertest.New()
	in := terragrunt.OutputsInput{Root: sampleRoot, Units: []terragrunt.Unit{{Path: mustPath(t, "scratch/u")}}, Dir: t.TempDir()}

	_, err := terragrunt.Client{Runner: fake}.Outputs(t.Context(), in)

	if !errors.Is(err, terragrunt.ErrNoLogFile) || len(fake.Ran()) != 0 {
		t.Errorf("Outputs() error = %v, having run %d; want ErrNoLogFile, nothing run", err, len(fake.Ran()))
	}
}
