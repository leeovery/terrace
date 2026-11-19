//go:build integration

package plan_test

import (
	"encoding/json/v2"
	"flag"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/plan"
	"github.com/leeovery/terrace/internal/runner"
	"github.com/leeovery/terrace/internal/seam"
)

var update = flag.Bool("update", false, "rewrite testdata/tofu from real OpenTofu plans")

// tofu runs the OpenTofu mise.toml pins in a folder of the test's own, with
// an environment of its own and no CLI config, so nothing of the person's
// reaches it and it reaches no registry: every config here uses only the
// built-in terraform_data.
type tofu struct {
	bin string
	env []string
	dir string
}

func newTofu(t *testing.T) tofu {
	t.Helper()
	pin := pinnedTofu(t)
	bin, err := exec.LookPath("tofu")
	if err != nil {
		t.Fatalf("no tofu on the PATH: install OpenTofu %s (mise install): %v", pin, err)
	}
	home := t.TempDir()
	cliConfig := filepath.Join(home, "tofurc")
	if err := os.WriteFile(cliConfig, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + home, "TF_CLI_CONFIG_FILE=" + cliConfig, "TF_IN_AUTOMATION=1", "CHECKPOINT_DISABLE=1"}
	// The test guard gives mise's shim a home without mise's data or trust,
	// so a shim is told both where its tools are and which version to run.
	if shims := filepath.Dir(bin); filepath.Base(shims) == "shims" {
		env = append(env, "MISE_DATA_DIR="+filepath.Dir(shims), "MISE_OPENTOFU_VERSION="+pin)
	}
	tf := tofu{bin: bin, env: env, dir: t.TempDir()}
	var version struct {
		Version string `json:"terraform_version"`
	}
	if err := json.Unmarshal(tf.run(t, "version", "-json"), &version); err != nil || version.Version != pin {
		t.Fatalf("%s is OpenTofu %q (%v), not the %s mise.toml pins", bin, version.Version, err, pin)
	}
	return tf
}

// pinnedTofu is the OpenTofu version the repository's mise.toml pins.
func pinnedTofu(t *testing.T) string {
	t.Helper()
	toml, err := os.ReadFile(filepath.Join("..", "..", "mise.toml"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^opentofu *= *"([^"]+)"`).FindSubmatch(toml)
	if m == nil {
		t.Fatal("mise.toml pins no opentofu")
	}
	return string(m[1])
}

func (tf tofu) run(t *testing.T, args ...string) []byte {
	t.Helper()
	res, err := runner.Exec{}.Run(t.Context(), runner.Command{Dir: tf.dir, Env: tf.env, Name: tf.bin, Args: args})
	if err != nil {
		t.Fatalf("tofu %v: %v\n%s", args, err, res.Stderr)
	}
	return res.Stdout
}

func (tf tofu) write(t *testing.T, config string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(tf.dir, "main.tf"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
}

// scenario is a real plan: a config applied, the state then changed by
// arrange where it's set, and a config planned, each with its -var
// arguments; and the secrets it plants.
type scenario struct {
	name        string
	first, then string
	vars        [2][]string
	arrange     func(t *testing.T, dir string)
	fixture     string
	secrets     []string
}

// plantedSecret is a secret every scenario holds, unchanged, where nothing
// copies it unmarked: so no copy of a plan may show it, as OpenTofu's text
// never does.
const (
	plantedSecret = "PLANTED-SECRET-1"
	planted       = `
resource "terraform_data" "zz_planted" {
  triggers_replace = sensitive("` + plantedSecret + `")
}
`
)

// plan plays s, beside the planted secret, and returns its plan as
// `tofu show` writes it, JSON and text.
func (tf tofu) plan(t *testing.T, s scenario) ([]byte, string) {
	t.Helper()
	tf.write(t, s.first+planted)
	tf.run(t, "init", "-input=false", "-no-color")
	tf.run(t, append([]string{"apply", "-auto-approve", "-input=false", "-no-color"}, s.vars[0]...)...)
	if s.arrange != nil {
		s.arrange(t, tf.dir)
	}
	tf.write(t, s.then+planted)
	tf.run(t, append([]string{"plan", "-input=false", "-no-color", "-out=plan.out"}, s.vars[1]...)...)
	return tf.run(t, "show", "-json", "plan.out"), string(tf.run(t, "show", "-no-color", "plan.out"))
}

// assertHidesWhatOpenTofuHides fails where a secret OpenTofu's text of the
// plan doesn't print shows in what u says: its masked copy, or an
// attribute. It can't see a copy that lacks the marks of the side it
// duplicates: built-in providers have no schema marks to lose. The real
// plans in testdata/review guard that.
func assertHidesWhatOpenTofuHides(t *testing.T, text string, u plan.Unit, secrets []string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(text, s) {
			continue
		}
		if holds(decodeAny(t, u.Masked), s) {
			t.Errorf("the masked plan holds %q, which OpenTofu doesn't print", s)
		}
		for _, c := range u.Changes {
			for _, a := range c.Attributes {
				if strings.Contains(a.Name, s) || holds(decodedOrNil(t, a.Before), s) || holds(decodedOrNil(t, a.After), s) {
					t.Errorf("%s's attribute %s holds %q, which OpenTofu doesn't print: %s → %s", c.Address, a.Name, s, a.Before, a.After)
				}
			}
		}
	}
}

// holds reports whether the decoded JSON v holds s in a string, a number or
// a member's name, at any depth.
func holds(v any, s string) bool {
	switch v := v.(type) {
	case string:
		return strings.Contains(v, s)
	case float64:
		return strings.Contains(strconv.FormatFloat(v, 'f', -1, 64), s)
	case map[string]any:
		for name, sub := range v {
			if strings.Contains(name, s) || holds(sub, s) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(v, func(sub any) bool { return holds(sub, s) })
	}
	return false
}

// keepState copies the state at dir to prev.tfstate, which a config reads
// back with terraform_remote_state.
func keepState(t *testing.T, dir string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "terraform.tfstate"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "prev.tfstate"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// depose gives each resource in the state at dir, but the planted one, a
// deposed object beside its current one, as a create_before_destroy whose
// destroy failed leaves.
func depose(t *testing.T, dir string) {
	t.Helper()
	path := filepath.Join(dir, "terraform.tfstate")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	for _, r := range state["resources"].([]any) {
		res := r.(map[string]any)
		if res["name"] == "zz_planted" {
			continue
		}
		current := res["instances"].([]any)[0].(map[string]any)
		attrs := maps.Clone(current["attributes"].(map[string]any))
		attrs["id"] = "old-object-id"
		deposed := maps.Clone(current)
		deposed["deposed"], deposed["attributes"] = "abcd1234", attrs
		res["instances"] = append(res["instances"].([]any), deposed)
	}
	state["serial"] = state["serial"].(float64) + 1
	if data, err = json.Marshal(state); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestRealOpenTofuPlansReadAsTheirFixtures(t *testing.T) {
	for _, s := range scenarios() {
		t.Run(s.name, func(t *testing.T) {
			raw, text := newTofu(t).plan(t, s)
			path := filepath.Join("testdata", "tofu", s.fixture)
			if *update {
				if err := os.WriteFile(path, raw, 0o644); err != nil {
					t.Fatal(err)
				}
			}

			got := read(t, raw, plan.DataHolding{})
			want := read(t, readFixture(t, filepath.Join("tofu", s.fixture)), plan.DataHolding{})

			if g, w := shape(got.Changes), shape(want.Changes); !slices.Equal(g, w) {
				t.Errorf("real plan's changes = %q, the fixture's %q: run with -update", g, w)
			}
			if !slices.Equal(got.Outputs, want.Outputs) {
				t.Errorf("real plan's outputs = %q, the fixture's %q: run with -update", got.Outputs, want.Outputs)
			}
			if !slices.EqualFunc(got.Flags, want.Flags, flagsAlike) {
				t.Errorf("real plan's flags = %+v, the fixture's %+v: run with -update", got.Flags, want.Flags)
			}
			assertMasksExactly(t, raw, got)
			assertAttributesExact(t, raw, got)
			assertHidesWhatOpenTofuHides(t, text, got, append(s.secrets, plantedSecret))
		})
	}
}

// shape is each change's kind, address, deposed key, source and import,
// and its attributes by name, which a real plan and its fixture share:
// their ids are random.
func shape(changes []seam.Change) []string {
	var out []string
	for _, c := range changes {
		line := changeLine(c)
		for _, a := range c.Attributes {
			line += " " + a.Name + "/" + string(a.Why)
		}
		out = append(out, line)
	}
	return out
}

func flagsAlike(a, b seam.Flag) bool {
	return a.Level == b.Level && a.Kind == b.Kind && a.Address == b.Address && a.Deposed == b.Deposed &&
		a.Then == b.Then && a.From == b.From && slices.Equal(a.ForcedBy, b.ForcedBy)
}

func scenarios() []scenario {
	secrets := [2]string{firstSecret, secondSecret}
	return []scenario{
		{
			name: "imports, a move, a removal and a destroy", first: stateBefore, then: stateAfter,
			fixture: "state.json",
		},
		{
			name: "an import the apply replaces", first: "", then: importReplaced,
			fixture: "import-replaced.json",
		},
		{
			name: "sensitive values, whole and nested", first: sensitiveConfig, then: sensitiveConfig,
			vars:    [2][]string{{"-var", "secret=" + firstSecret}, {"-var", "secret=" + secondSecret}},
			fixture: "sensitive.json", secrets: secrets[:],
		},
		{
			name: "outputs alone, one sensitive, one only made sensitive", first: outputsBefore, then: outputsAfter,
			vars:    [2][]string{{"-var", "token=" + firstSecret}, {"-var", "token=" + secondSecret}},
			fixture: "outputs.json", secrets: secrets[:],
		},
		{
			name: "a sensitive map's keys", first: mapKeyConfig, then: mapKeyConfig,
			vars: [2][]string{
				{"-var", `users={"MAPKEY-USER-ONE"="MAPKEY-PASS-ONE"}`},
				{"-var", `users={"MAPKEY-USER-TWO"="MAPKEY-PASS-TWO"}`},
			},
			fixture: "mapkey.json", secrets: []string{"MAPKEY-USER-ONE", "MAPKEY-PASS-ONE", "MAPKEY-USER-TWO", "MAPKEY-PASS-TWO"},
		},
		{
			name: "a key from a sensitive variable", first: constKeyConfig, then: constKeyConfig,
			vars:    [2][]string{{"-var", "secret=CONSKEY-ONE"}, {"-var", "secret=CONSKEY-TWO"}},
			fixture: "conskey.json", secrets: []string{"CONSKEY-ONE", "CONSKEY-TWO"},
		},
		{
			name: "a sensitive key whose value is known after apply", first: unknownKeyConfig, then: unknownKeyConfig,
			vars:    [2][]string{{"-var", "secret=UNKKEY-ONE", "-var", "v=a"}, {"-var", "secret=UNKKEY-TWO", "-var", "v=b"}},
			fixture: "unkkey.json", secrets: []string{"UNKKEY-ONE", "UNKKEY-TWO"},
		},
		{
			name: "a sensitive output's type", first: outputTypeConfig, then: outputTypeConfig,
			vars:    [2][]string{{"-var", "secret=OUTTYPE-ONE"}, {"-var", "secret=OUTTYPE-TWO"}},
			fixture: "outtype.json", secrets: []string{"OUTTYPE-ONE", "OUTTYPE-TWO"},
		},
		{
			name: "a sensitive boolean and number", first: boolConfig, then: boolConfig,
			vars:    [2][]string{{"-var", "flag=true", "-var", "num=7919113"}, {"-var", "flag=false", "-var", "num=7919114"}},
			fixture: "boolsec.json", secrets: []string{"7919113", "7919114"},
		},
		{
			name: "a deposed object", first: deposedConfig, then: deposedConfig, arrange: depose,
			vars:    [2][]string{{"-var", "secret=DEPOSED-SECRET-1"}, {"-var", "secret=DEPOSED-SECRET-1"}},
			fixture: "deposed.json", secrets: []string{"DEPOSED-SECRET-1"},
		},
		{
			name: "a list and a map known only after apply", first: "", then: partlyUnknownConfig,
			fixture: "partly-unknown.json",
		},
		{
			name: "outputs made sensitive, and no longer", first: flipsBefore, then: flipsAfter,
			vars:    [2][]string{{"-var", "token=tokval-1"}, {"-var", "token=tokval-1"}},
			fixture: "sensitivity-flips.json", secrets: []string{"tokval-1", "constant-tok", "was hidden", "the same"},
		},
		{
			name: "a key copied unmarked from a sensitive value", first: copiedKeyBefore, then: copiedKeyAfter,
			vars:    [2][]string{{"-var", "secret=TYPESECRET-9"}, {"-var", "secret=TYPESECRET-9"}},
			fixture: "copied-key.json", secrets: []string{"TYPESECRET-9"},
		},
		{
			name: "a secret OpenTofu writes escaped", first: escapedBefore, then: escapedAfter,
			vars:    [2][]string{{"-var", `creds={code="7<9",pin="4821"}`}, {"-var", `creds={code="7<9",pin="4821"}`}},
			fixture: "escaped.json", secrets: []string{"7<9", "4821"},
		},
		{
			name: "a resource a sensitive output exports whole", first: exportedConfig, then: exportedConfig,
			vars: [2][]string{
				{"-var", "pw=hunter2-long", "-var", "ver=15.4"},
				{"-var", "pw=hunter2-long", "-var", "ver=16.1"},
			},
			fixture: "exported.json", secrets: []string{"hunter2-long"},
		},
		{
			name: "values made sensitive, unchanged", first: madeSensitiveBefore, then: madeSensitiveAfter,
			fixture: "made-sensitive.json",
		},
		{
			name: "copied keys whose values are known after apply", first: copiedKeyBefore, then: copiedKeysUnknown,
			vars:    [2][]string{{"-var", "secret=TYPESECRET-9"}, {"-var", "secret=TYPESECRET-9"}},
			fixture: "copied-keys-unknown.json", secrets: []string{"TYPESECRET-9"},
		},
		{
			name: "a copied key whose value is known after apply", first: copiedKeyBefore, then: copiedKeyLater,
			vars:    [2][]string{{"-var", "secret=KEYSECRET-77"}, {"-var", "secret=KEYSECRET-77"}},
			fixture: "copied-key-later.json", secrets: []string{"KEYSECRET-77"},
		},
		{
			name: "a list grown before a sensitive element, and a sensitive trigger", first: listShiftBefore,
			then: listShiftAfter, fixture: "list-shift.json", secrets: []string{"SECRETEL-1", "REPLACEPW-1", "REPLACEPW-2"},
		},
		{
			name: "a trigger made sensitive, unchanged", first: triggerPlain, then: triggerSensitive,
			vars:    [2][]string{{"-var", "pw=" + firstSecret}, {"-var", "pw=" + firstSecret}},
			fixture: "made-sensitive-trigger.json", secrets: []string{firstSecret},
		},
		{
			name: "a trigger no longer sensitive, unchanged", first: triggerSensitive, then: triggerPlain,
			vars:    [2][]string{{"-var", "pw=" + firstSecret}, {"-var", "pw=" + firstSecret}},
			fixture: "made-plain-trigger.json", secrets: []string{firstSecret},
		},
		{
			name: "a path into a data source's sensitive map", first: dataSourceBefore, then: dataSourceAfter,
			arrange: keepState,
			vars:    [2][]string{nil, {"-var", `m={"STEPKEY-SECRET"="step-value","OTHERKEY-SECRET"="v"}`}},
			fixture: "data-source-path.json",
		},
	}
}

// The configs each scenario applies, then plans.
const (
	stateBefore = `
resource "terraform_data" "old" {
  input = "goes"
}
resource "terraform_data" "mover" {
  input = "moves"
}
resource "terraform_data" "forgotten" {
  input = "forgotten"
}
`
	stateAfter = `
moved {
  from = terraform_data.mover
  to   = terraform_data.moved
}
resource "terraform_data" "moved" {
  input = "moves"
}
removed {
  from = terraform_data.forgotten
  lifecycle {
    destroy = false
  }
}
import {
  to = terraform_data.clean
  id = "imported-clean"
}
resource "terraform_data" "clean" {}
import {
  to = terraform_data.import_replaced
  id = "imported-replaced"
}
resource "terraform_data" "import_replaced" {
  triggers_replace = "v1"
}
import {
  to = terraform_data.import_updated
  id = "imported-updated"
}
resource "terraform_data" "import_updated" {
  input = "set"
}
`
	importReplaced = `
import {
  to = terraform_data.import_replaced
  id = "imported-replaced"
}
resource "terraform_data" "import_replaced" {
  triggers_replace = "v1"
}
`
	outputsBefore = `
variable "token" {
  type      = string
  sensitive = true
}
resource "terraform_data" "kept" {
  input = "kept"
}
output "endpoint" {
  value = "db-v1.acme.internal"
}
output "token" {
  value     = var.token
  sensitive = true
}
output "unchanged" {
  value = terraform_data.kept.output
}
output "made_sensitive" {
  value = "the same"
}
`
	outputsAfter = `
variable "token" {
  type      = string
  sensitive = true
}
resource "terraform_data" "kept" {
  input = "kept"
}
output "endpoint" {
  value = "db-v2.acme.internal"
}
output "token" {
  value     = var.token
  sensitive = true
}
output "unchanged" {
  value = terraform_data.kept.output
}
output "made_sensitive" {
  value     = "the same"
  sensitive = true
}
`
	sensitiveConfig = `
variable "secret" {
  type      = string
  sensitive = true
}
resource "terraform_data" "nested" {
  input = {
    list = [var.secret, "public"]
    obj  = { key = var.secret, open = "visible" }
    set  = toset([var.secret, "a"])
  }
}
resource "terraform_data" "whole" {
  input = var.secret
}
output "secret" {
  value     = var.secret
  sensitive = true
}
output "plain" {
  value = "plain-${terraform_data.whole.id}"
}
`
	mapKeyConfig = `
variable "users" {
  type      = map(string)
  sensitive = true
}
resource "terraform_data" "m" {
  input = var.users
}
output "users" {
  value     = var.users
  sensitive = true
}
`
	constKeyConfig = `
variable "secret" {
  type      = string
  sensitive = true
}
resource "terraform_data" "c" {
  input = { (var.secret) = "plainvalue" }
}
`
	unknownKeyConfig = `
variable "secret" {
  type      = string
  sensitive = true
}
variable "v" {
  type = string
}
resource "terraform_data" "other" {
  triggers_replace = var.v
}
resource "terraform_data" "c" {
  input = { (var.secret) = terraform_data.other.id }
}
`
	outputTypeConfig = `
variable "secret" {
  type      = string
  sensitive = true
}
output "creds" {
  value     = { (var.secret) = "v" }
  sensitive = true
}
`
	boolConfig = `
variable "flag" {
  type      = bool
  sensitive = true
}
variable "num" {
  type      = number
  sensitive = true
}
resource "terraform_data" "b" {
  input = { flag = var.flag, num = var.num }
}
`
	deposedConfig = `
variable "secret" {
  type      = string
  sensitive = true
}
resource "terraform_data" "db" {
  input = var.secret
}
`
	partlyUnknownConfig = `
resource "terraform_data" "x" {
  input = "a,b"
}
resource "terraform_data" "y" {
  input = {
    plain = "shown"
    parts = split(",", terraform_data.x.id)
    obj   = { for k in split(",", terraform_data.x.id) : k => k }
  }
}
`
	flipsBefore = `
variable "token" {
  type      = string
  sensitive = true
}
resource "terraform_data" "kept" {
  input = "kept"
}
output "endpoint" {
  value = "db-v1.acme.internal"
}
output "token" {
  value     = var.token
  sensitive = true
}
output "same_token" {
  value     = "constant-tok"
  sensitive = true
}
output "made_sensitive" {
  value = "the same"
}
output "made_plain" {
  value     = "was hidden"
  sensitive = true
}
`
	flipsAfter = `
variable "token" {
  type      = string
  sensitive = true
}
resource "terraform_data" "kept" {
  input = "kept"
}
output "endpoint" {
  value = "db-v1.acme.internal"
}
output "token" {
  value     = var.token
  sensitive = true
}
output "same_token" {
  value     = "constant-tok"
  sensitive = true
}
output "made_sensitive" {
  value     = "the same"
  sensitive = true
}
output "made_plain" {
  value = "was hidden"
}
`
	copiedKeyBefore = `
variable "secret" {
  type      = string
  sensitive = true
}
resource "terraform_data" "src" {
  input = var.secret
}
`
	copiedKeyAfter = copiedKeyBefore + `
resource "terraform_data" "dst" {
  input = { (terraform_data.src.output) = "y" }
}
output "o" {
  value = { (terraform_data.src.output) = "x" }
}
output "o2" {
  value = [terraform_data.src.output, "pub"]
}
`
	escapedBefore = `
variable "creds" {
  type      = object({ code = string, pin = string })
  sensitive = true
}
resource "terraform_data" "src" {
  input = var.creds
}
`
	escapedAfter = escapedBefore + `
resource "terraform_data" "dst" {
  input = terraform_data.src.output
}
resource "terraform_data" "plain" {
  input = { pin = "4821", code = "7<9" }
}
`
	exportedConfig = `
variable "pw" {
  type      = string
  sensitive = true
}
variable "ver" {
  type = string
}
resource "terraform_data" "db" {
  input = {
    engine   = "postgres"
    port     = 5432
    password = var.pw
  }
  triggers_replace = var.ver
}
output "db" {
  value     = terraform_data.db
  sensitive = true
}
`
	madeSensitiveBefore = `
resource "terraform_data" "s" {
  input = "same-value"
}
resource "terraform_data" "u" {
  input = { keep = "same", n = 1 }
}
`
	madeSensitiveAfter = `
resource "terraform_data" "s" {
  input = sensitive("same-value")
}
resource "terraform_data" "u" {
  input = { keep = "same", n = sensitive(1) }
}
`
	copiedKeysUnknown = copiedKeyBefore + `
resource "terraform_data" "other" {
  input = "x"
}
resource "terraform_data" "dst" {
  input = { (terraform_data.src.output) = terraform_data.other.id }
}
resource "terraform_data" "nested" {
  input = {
    tags = { (terraform_data.src.output) = "v" }
    list = [terraform_data.src.output, terraform_data.other.id]
  }
}
output "o3" {
  value = { (terraform_data.src.output) = terraform_data.other.id }
}
`
	copiedKeyLater = copiedKeyBefore + `
resource "terraform_data" "x" {
  input = "later"
}
resource "terraform_data" "dst" {
  input = { (terraform_data.src.output) = terraform_data.x.id }
}
`
	listShiftBefore = `
resource "terraform_data" "l" {
  input = ["alpha-one", sensitive("SECRETEL-1"), "gamma-three"]
}
resource "terraform_data" "f" {
  input            = "x"
  triggers_replace = sensitive("REPLACEPW-1")
}
`
	listShiftAfter = `
resource "terraform_data" "l" {
  input = ["new-zero", "alpha-one", sensitive("SECRETEL-1"), "gamma-three"]
}
resource "terraform_data" "f" {
  input            = "x"
  triggers_replace = sensitive("REPLACEPW-2")
}
`
	triggerPlain = `
variable "pw" {
  type = string
}
resource "terraform_data" "t" {
  input            = "x"
  triggers_replace = var.pw
}
output "o" {
  value = var.pw
}
`
	triggerSensitive = `
variable "pw" {
  type      = string
  sensitive = true
}
resource "terraform_data" "t" {
  input            = "x"
  triggers_replace = var.pw
}
output "o" {
  value     = var.pw
  sensitive = true
}
`
	dataSourceBefore = `
output "x" {
  value = "x"
}
`
	dataSourceAfter = `
variable "m" {
  type      = map(string)
  sensitive = true
}
data "terraform_remote_state" "d" {
  backend  = "local"
  config   = { path = "prev.tfstate" }
  defaults = var.m
}
resource "terraform_data" "r" {
  triggers_replace = nonsensitive(data.terraform_remote_state.d.defaults["STEPKEY-SECRET"])
}
output "x" {
  value = "x"
}
`
)
