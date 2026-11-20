package config_test

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
	"github.com/leeovery/terrace/internal/hcldiag"
)

func TestLoadDecodesTheSpecsExample(t *testing.T) {
	cfg := example(t)

	wantDefault := config.Tier{Name: "default", Apply: config.LevelAllow, Destroy: config.LevelHuman, PlanExpiry: time.Hour}
	if got := cfg.Default(); !reflect.DeepEqual(got, wantDefault) {
		t.Errorf("Default() = %+v, want %+v", got, wantDefault)
	}
	wantTiers := []config.Tier{
		{
			Name:       "legacy-dns-writers",
			Match:      globs(t, "legacy/common/global/dns-writer-*"),
			Apply:      config.LevelHuman,
			Destroy:    config.LevelNever,
			PlanExpiry: time.Hour,
		},
		{
			Name:       "legacy",
			Match:      globs(t, "legacy/**"),
			Apply:      config.LevelNever,
			Destroy:    config.LevelNever,
			PlanArgs:   []string{"-lock=false"},
			PlanExpiry: time.Hour,
		},
		{
			Name:       "production",
			Match:      globs(t, "*/production/**"),
			Apply:      config.LevelHuman,
			Destroy:    config.LevelNever,
			PlanExpiry: time.Hour,
			Profiles: map[config.Phase]config.ProfileTemplate{
				config.PhasePlan:         "{account}",
				config.PhaseApply:        "{account}-apply",
				config.PhaseDeleteSignin: "{account}-delete",
			},
		},
	}
	if got := cfg.Tiers(); !reflect.DeepEqual(got, wantTiers) {
		t.Errorf("Tiers() =\n%+v\nwant\n%+v", got, wantTiers)
	}
	if got := cfg.Guard(); got == nil || got.File != "account.hcl" || got.Attribute.String() != "locals.account_id" {
		t.Errorf("Guard() = %+v, want account.hcl at locals.account_id", got)
	}
	if got := cfg.DataHolding(); !slices.Equal(got, []string{"terraform_data"}) {
		t.Errorf("DataHolding() = %q, want [terraform_data]", got)
	}
	if got, want := cfg.SourceMap(), map[string]string{"git::https://github.com/acme/modules.git": "../modules"}; !maps.Equal(got, want) {
		t.Errorf("SourceMap() = %v, want %v", got, want)
	}
	if got := cfg.Parallelism(); got != 10 {
		t.Errorf("Parallelism() = %d, want 10", got)
	}
}

// The caller loads only a terrace.hcl it found: one gone by the time it's
// read is an error, never a repo with no config.
func TestLoadRefusesAFileGoneSinceItWasFound(t *testing.T) {
	_, err := config.Load(filepath.Join(t.TempDir(), "terrace.hcl"))

	if diagErr, ok := errors.AsType[*hcldiag.Error](err); !ok || diagErr.Diagnostics[0].Summary != "Unreadable config" {
		t.Errorf("Load(no file) error = %v, want an Unreadable config *hcldiag.Error", err)
	}
}

// 2.2: a repo found with no terrace.hcl takes Zero, and one found with one
// takes what it says.
func TestLoadOrZeroTakesZeroForARepoWithNone(t *testing.T) {
	cfg, err := config.LoadOrZero("")
	if err != nil || !reflect.DeepEqual(cfg, config.Zero()) {
		t.Errorf("LoadOrZero(\"\") = %+v, %v, want Zero()", cfg, err)
	}
	path := filepath.Join(t.TempDir(), "terrace.hcl")
	if err := os.WriteFile(path, []byte("parallelism = 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg, err := config.LoadOrZero(path); err != nil || cfg.Parallelism() != 3 {
		t.Errorf("LoadOrZero(%s) = %+v, %v, want its parallelism of 3", path, cfg, err)
	}
}

func TestEmptyFileIsZeroConfig(t *testing.T) {
	if cfg := parse(t, ""); !reflect.DeepEqual(cfg, config.Zero()) {
		t.Errorf("Parse(\"\") = %+v, want Zero()", cfg)
	}
}

// 2.2: with no terrace.hcl, plan and output run, apply and destroy wait for
// a person, and there's no account guard.
func TestZeroConfigPolicy(t *testing.T) {
	tests := []struct {
		name string
		verb config.Verb
		want config.Level
	}{
		{"plans", config.VerbPlan, config.LevelAllow},
		{"outputs", config.VerbOutput, config.LevelAllow},
		{"waits to apply", config.VerbApply, config.LevelHuman},
		{"waits to destroy", config.VerbDestroy, config.LevelHuman},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := policy(t, config.Zero(), tt.verb, units(t, "acme-prod/production/database", "."))
			if p.Level != tt.want || p.Tier != config.DefaultTier {
				t.Errorf("Zero().Policy(%s) = %s in %s, want %s in the default tier", tt.verb, p.Level, p.Tier, tt.want)
			}
		})
	}
}

func TestZeroConfigHasNoGuard(t *testing.T) {
	if g := config.Zero().Guard(); g != nil {
		t.Errorf("Zero().Guard() = %+v, want none", g)
	}
}

// 2.S2: a unit takes the first tier whose match it fits.
func TestTierForTakesTheFirstMatch(t *testing.T) {
	cfg := parse(t, tier("legacy-dns-writers", "legacy/common/global/dns-writer-*")+tier("legacy", "legacy/**"))
	tests := []struct {
		name, unit string
		want       config.TierName
	}{
		{"a unit both match takes the first", "legacy/common/global/dns-writer-eu", "legacy-dns-writers"},
		{"a unit the second alone matches takes it", "legacy/common/global/vpc", "legacy"},
		{"a unit neither matches takes the default", "acme-prod/production", config.DefaultTier},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cfg.TierFor(path(t, tt.unit)).Name; got != tt.want {
				t.Errorf("TierFor(%s) = %s, want %s", tt.unit, got, tt.want)
			}
		})
	}
}

// 2.3.7: a tier that leaves out apply or destroy takes the default block's;
// a default block that leaves one out, or none, gives human.
func TestTiersInheritTheDefaultBlock(t *testing.T) {
	tests := []struct {
		name                 string
		src                  string
		apply, destroy       config.Level
		defApply, defDestroy config.Level
	}{
		{
			name:  "takes both from the default block",
			src:   block("default", `apply = "allow"`, `destroy = "never"`) + tier("app", "app"),
			apply: config.LevelAllow, destroy: config.LevelNever, defApply: config.LevelAllow, defDestroy: config.LevelNever,
		},
		{
			name:  "keeps its own destroy",
			src:   block("default", `apply = "allow"`, `destroy = "human"`) + tier("app", "app", `destroy = "never"`),
			apply: config.LevelAllow, destroy: config.LevelNever, defApply: config.LevelAllow, defDestroy: config.LevelHuman,
		},
		{
			name:  "takes human where the default block leaves destroy out",
			src:   block("default", `apply = "allow"`) + tier("app", "app"),
			apply: config.LevelAllow, destroy: config.LevelHuman, defApply: config.LevelAllow, defDestroy: config.LevelHuman,
		},
		{
			name:  "takes human with no default block",
			src:   tier("app", "app"),
			apply: config.LevelHuman, destroy: config.LevelHuman, defApply: config.LevelHuman, defDestroy: config.LevelHuman,
		},
		{
			name:  "inherits from a default block written after it",
			src:   tier("app", "app") + block("default", `apply = "allow"`),
			apply: config.LevelAllow, destroy: config.LevelHuman, defApply: config.LevelAllow, defDestroy: config.LevelHuman,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := parse(t, tt.src)
			if got := cfg.TierFor(path(t, "app")); got.Apply != tt.apply || got.Destroy != tt.destroy {
				t.Errorf("app's tier: apply %s, destroy %s; want %s, %s", got.Apply, got.Destroy, tt.apply, tt.destroy)
			}
			if got := cfg.Default(); got.Apply != tt.defApply || got.Destroy != tt.defDestroy {
				t.Errorf("default tier: apply %s, destroy %s; want %s, %s", got.Apply, got.Destroy, tt.defApply, tt.defDestroy)
			}
		})
	}
}

func TestTiersTakeNothingElseFromTheDefaultBlock(t *testing.T) {
	cfg := parse(t, block("default", `plan_args = ["-lock=false"]`, `plan_expiry = "10m"`, `plan_profile = "shared"`)+tier("app", "app"))

	want := config.Tier{Name: "app", Match: globs(t, "app"), Apply: config.LevelHuman, Destroy: config.LevelHuman, PlanExpiry: time.Hour}
	if got := cfg.TierFor(path(t, "app")); !reflect.DeepEqual(got, want) {
		t.Errorf("TierFor(app) = %+v, want %+v", got, want)
	}
}

func TestConfigHandsOutCopies(t *testing.T) {
	cfg := example(t)
	prod := path(t, "acme-prod/production/api")

	tr := cfg.TierFor(prod)
	tr.Profiles[config.PhasePlan] = "changed"
	tr.Match[0] = globs(t, "x")[0]
	cfg.DataHolding()[0] = "changed"
	cfg.SourceMap()["changed"] = "changed"
	cfg.Guard().File = "changed.hcl"

	if got := cfg.TierFor(prod); got.Profiles[config.PhasePlan] != "{account}" || got.Match[0].String() != "*/production/**" {
		t.Errorf("after changing a copy, TierFor(%s) = %+v, want it unchanged", prod, got)
	}
	if got := cfg.DataHolding(); got[0] != "terraform_data" {
		t.Errorf("after changing a copy, DataHolding() = %q", got)
	}
	if _, ok := cfg.SourceMap()["changed"]; ok {
		t.Error("after changing a copy, SourceMap() holds the change")
	}
	if got := cfg.Guard().File; got != "account.hcl" {
		t.Errorf("after changing a copy, Guard().File = %q", got)
	}
}

func TestLoadRefusesAFileItCantRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "terrace.hcl")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := config.Load(path)

	if _, ok := errors.AsType[*hcldiag.Error](err); !ok {
		t.Errorf("Load(a folder) error = %v, want a *hcldiag.Error", err)
	}
}

// 2.3.19, 2.S5: every config terrace can't read is an error with HCL's
// diagnostic at the file and line.
func TestParseRefusesAnInvalidConfig(t *testing.T) {
	guard := block("account_guard", `file = "account.hcl"`, `attribute = "account_id"`)
	tests := []struct {
		name    string
		src     string
		line    int
		summary string
	}{
		{"bad HCL", "tier \"app\" {\n  match = [\n", 3, "Missing expression"},
		{"an unknown block", "default {}\nwidget {}\n", 2, "Unsupported block type"},
		{"an unknown top-level attribute", "\nparalelism = 4\n", 2, "Unsupported argument"},
		{"an unknown tier attribute", tier("app", "app", `aply = "allow"`), 3, "Unsupported argument"},
		{"match in the default block", block("default", `match = ["app"]`), 2, "Unsupported argument"},
		{"apply out of its set", block("default", `destroy = "human"`, `apply = "alow"`), 3, "Invalid apply"},
		{"destroy out of its set", tier("app", "app", "", `destroy = "ask"`), 4, "Invalid destroy"},
		{"a level of the wrong type", block("default", `apply = ["allow"]`), 2, "Unsuitable value type"},
		{"a bad duration", tier("app", "app", `plan_expiry = "an hour"`), 3, "Invalid plan_expiry"},
		{"a zero duration", block("default", `plan_expiry = "0s"`), 2, "Invalid plan_expiry"},
		{"a bad glob", "tier \"app\" {\n  match = [\n    \"app\",\n    \"region-[ab\",\n  ]\n}\n", 4, "Invalid glob"},
		{"a missing match", "\n" + block(`tier "app"`, `apply = "allow"`), 2, "Missing required argument"},
		{"an empty match", block(`tier "app"`, "match = []"), 2, "Empty match"},
		{"a duplicate tier", tier("app", "a") + tier("app", "b"), 4, "Duplicate tier"},
		{"a tier named default", "\n" + tier("default", "a"), 2, "Reserved tier name"},
		{"an empty tier name", tier("", "a"), 1, "Invalid tier name"},
		{"a tier without a name", "\n" + block("tier", `match = ["a"]`), 2, "Missing name for tier"},
		{"two default blocks", "default {}\n\ndefault {}\n", 3, "Duplicate default block"},
		{"two account guards", guard + guard, 5, "Duplicate account_guard block"},
		{"a guard missing its attribute", block("account_guard", `file = "account.hcl"`), 1, "Missing required argument"},
		{"a guard file in a folder", block("account_guard", `file = "config/account.hcl"`, `attribute = "account_id"`), 2, "Invalid file"},
		{"a guard attribute that isn't a path", block("account_guard", `file = "account.hcl"`, `attribute = "locals..account_id"`), 3, "Invalid attribute"},
		{"an unknown placeholder", guard + tier("app", "app", `apply_profile = "{acount}-apply"`), 7, "Invalid apply_profile"},
		{"an unclosed placeholder", guard + block("default", `plan_profile = "{account"`), 6, "Invalid plan_profile"},
		{"an empty profile", tier("app", "app", `apply_profile = ""`), 3, "Invalid apply_profile"},
		{"a profile of spaces", block("default", `plan_profile = "  "`), 2, "Invalid plan_profile"},
		{"a profile edged with a space", block("default", `plan_profile = "acme-plan "`), 2, "Invalid plan_profile"},
		{"{account} with no account guard", tier("app", "app", `plan_args = []`, `delete_signin = "{account}-delete"`), 4, "Profile needs an account guard"},
		{"{account} in the default block with no account guard", block("default", `plan_profile = "{account}"`), 2, "Profile needs an account guard"},
		{"zero parallelism", "\n\nparallelism = 0\n", 3, "Invalid parallelism"},
		{"fractional parallelism", "parallelism = 2.5\n", 1, "Unsuitable value type"},
		{"data_holding not a list", "data_holding = \"terraform_data\"\n", 1, "Unsuitable value type"},
		{"source_map not a map", "source_map = [\"../modules\"]\n", 1, "Unsuitable value type"},
		{"a variable", block("default", "apply = var.level"), 2, "Variables not allowed"},
		{"a function", block("default", `plan_expiry = format("%dm", 30)`), 2, "Function calls not allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := config.Parse([]byte(tt.src), "terrace.hcl")
			diagErr, ok := errors.AsType[*hcldiag.Error](err)
			if !ok {
				t.Fatalf("Parse(%q) = %+v, %v, want a *hcldiag.Error", tt.src, cfg, err)
			}
			if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
				t.Errorf("kind = %q, want %q", kind, errkind.KindConfig)
			}
			first := diagErr.Diagnostics[0]
			if first.Subject == nil || first.Subject.Filename != "terrace.hcl" || first.Subject.Start.Line != tt.line || first.Summary != tt.summary {
				t.Errorf("first diagnostic %q at %v, want %q at terrace.hcl line %d", first.Summary, first.Subject, tt.summary, tt.line)
			}
		})
	}
}

func TestParseReportsEveryError(t *testing.T) {
	_, err := config.Parse([]byte(block("default", `apply = "alow"`, `destroy = "nevr"`)), "terrace.hcl")

	diagErr, ok := errors.AsType[*hcldiag.Error](err)
	if !ok || len(diagErr.Diagnostics) != 2 {
		t.Fatalf("Parse error = %v, want two diagnostics", err)
	}
}

func TestErrorWritesHCLsOwnText(t *testing.T) {
	_, err := config.Parse([]byte(block("default", `apply = "alow"`)), "terrace.hcl")
	diagErr, ok := errors.AsType[*hcldiag.Error](err)
	if !ok {
		t.Fatalf("Parse error = %v, want a *hcldiag.Error", err)
	}
	var out bytes.Buffer

	if err := diagErr.WriteText(&out, hcldiag.TextOptions{}); err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{"Error: Invalid apply", "on terrace.hcl line 2, in default:", `apply = "alow"`, `not "alow"`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("WriteText = %q, want it to hold %q", out.String(), want)
		}
	}
}

func TestParseReadsTheTopLevelSettings(t *testing.T) {
	cfg := parse(t, `
data_holding = ["terraform_data", "aws_efs_file_system"]
source_map   = { "git::https://github.com/acme/modules.git" = "../modules", "git::https://github.com/acme/network.git" = "../network" }
parallelism  = 4
`)
	if want := []string{"terraform_data", "aws_efs_file_system"}; !slices.Equal(cfg.DataHolding(), want) {
		t.Errorf("DataHolding() = %q, want %q", cfg.DataHolding(), want)
	}
	want := map[string]string{
		"git::https://github.com/acme/modules.git": "../modules",
		"git::https://github.com/acme/network.git": "../network",
	}
	if !maps.Equal(cfg.SourceMap(), want) {
		t.Errorf("SourceMap() = %v, want %v", cfg.SourceMap(), want)
	}
	if cfg.Parallelism() != 4 {
		t.Errorf("Parallelism() = %d, want 4", cfg.Parallelism())
	}
}
