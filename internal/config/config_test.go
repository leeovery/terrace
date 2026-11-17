package config_test

import (
	"bytes"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/errkind"
)

func parse(t *testing.T, src string) *config.Config {
	t.Helper()
	cfg, err := config.Parse([]byte(src), "terrace.hcl")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return cfg
}

func globs(t *testing.T, patterns ...string) []config.Glob {
	t.Helper()
	gs := make([]config.Glob, len(patterns))
	for i, p := range patterns {
		g, err := config.ParseGlob(p)
		if err != nil {
			t.Fatal(err)
		}
		gs[i] = g
	}
	return gs
}

func TestLoadDecodesTheSpecsExample(t *testing.T) {
	cfg, err := config.Load(filepath.Join("testdata", "example.hcl"))
	if err != nil {
		t.Fatal(err)
	}
	want := &config.Config{
		Default: config.Tier{Name: "default", Apply: config.Allow, Destroy: config.Human, PlanExpiry: time.Hour},
		Tiers: []config.Tier{
			{
				Name:       "legacy-dns-writers",
				Match:      globs(t, "legacy/common/global/dns-writer-*"),
				Apply:      config.Human,
				Destroy:    config.Never,
				PlanExpiry: time.Hour,
			},
			{
				Name:       "legacy",
				Match:      globs(t, "legacy/**"),
				Apply:      config.Never,
				Destroy:    config.Never,
				PlanArgs:   []string{"-lock=false"},
				PlanExpiry: time.Hour,
			},
			{
				Name:         "production",
				Match:        globs(t, "*/production/**"),
				Apply:        config.Human,
				Destroy:      config.Never,
				PlanExpiry:   time.Hour,
				PlanProfile:  "{account}",
				ApplyProfile: "{account}-apply",
				DeleteSignin: "{account}-delete",
			},
		},
		Guard:       &config.Guard{File: "account.hcl", Attribute: "locals.account_id"},
		DataHolding: []string{"terraform_data"},
		SourceMap:   map[string]string{"git::https://github.com/acme/modules.git": "../modules"},
		Parallelism: 10,
	}
	if !reflect.DeepEqual(cfg, want) {
		t.Errorf("Load(example) =\n%+v\nwant\n%+v", cfg, want)
	}
}

func TestZeroConfig(t *testing.T) {
	cfg, err := config.Load(filepath.Join(t.TempDir(), "terrace.hcl"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, config.Zero()) {
		t.Errorf("Load(no file) = %+v, want Zero()", cfg)
	}
	if cfg.Guard != nil {
		t.Errorf("Guard = %+v, want none", cfg.Guard)
	}
	tier := cfg.TierFor("acme-prod/production/database")
	want := config.Tier{Name: config.DefaultTier, Apply: config.Human, Destroy: config.Human, PlanExpiry: time.Hour}
	if !reflect.DeepEqual(tier, want) {
		t.Errorf("TierFor = %+v, want %+v", tier, want)
	}
	units := []config.Unit{{Path: "acme-prod/production/database"}, {Path: "."}}
	for verb, level := range map[config.Verb]config.Level{
		config.Plan:    config.Allow,
		config.Output:  config.Allow,
		config.Apply:   config.Human,
		config.Destroy: config.Human,
	} {
		p, err := cfg.Policy(verb, units)
		if err != nil || p.Level != level || p.Tier != config.DefaultTier {
			t.Errorf("Policy(%s) = %+v, %v, want level %s in the default tier", verb, p, err, level)
		}
	}
}

func TestEmptyFileIsZeroConfig(t *testing.T) {
	if cfg := parse(t, ""); !reflect.DeepEqual(cfg, config.Zero()) {
		t.Errorf("Parse(\"\") = %+v, want Zero()", cfg)
	}
}

const twoLegacyTiers = `
tier "legacy-dns-writers" {
  match   = ["legacy/common/global/dns-writer-*"]
  apply   = "human"
  destroy = "never"
}

tier "legacy" {
  match = ["legacy/**"]
  apply = "never"
}
`

// 2.S2: a unit takes the first tier whose match it fits.
func TestFirstMatchWins(t *testing.T) {
	cfg := parse(t, twoLegacyTiers)
	tests := []struct {
		unit, want string
	}{
		{"legacy/common/global/dns-writer-eu", "legacy-dns-writers"},
		{"legacy/common/global/vpc", "legacy"},
		{"acme-prod/production", config.DefaultTier},
	}
	for _, tt := range tests {
		if got := cfg.TierFor(tt.unit).Name; got != tt.want {
			t.Errorf("TierFor(%s) = %s, want %s", tt.unit, got, tt.want)
		}
	}
}

// 2.S4: a tier that leaves out apply or destroy takes the default block's;
// a default block that leaves one out, or none, gives human.
func TestTiersInheritTheDefaultBlock(t *testing.T) {
	tests := []struct {
		name                 string
		src                  string
		apply, destroy       config.Level
		defApply, defDestroy config.Level
	}{
		{
			name: "default block sets both",
			src: `default {
  apply   = "allow"
  destroy = "never"
}
tier "app" { match = ["app"] }`,
			apply: config.Allow, destroy: config.Never, defApply: config.Allow, defDestroy: config.Never,
		},
		{
			name: "tier sets destroy alone",
			src: `default {
  apply   = "allow"
  destroy = "human"
}
tier "app" {
  match   = ["app"]
  destroy = "never"
}`,
			apply: config.Allow, destroy: config.Never, defApply: config.Allow, defDestroy: config.Human,
		},
		{
			name: "default block leaves out destroy",
			src: `default { apply = "allow" }
tier "app" { match = ["app"] }`,
			apply: config.Allow, destroy: config.Human, defApply: config.Allow, defDestroy: config.Human,
		},
		{
			name:  "no default block",
			src:   `tier "app" { match = ["app"] }`,
			apply: config.Human, destroy: config.Human, defApply: config.Human, defDestroy: config.Human,
		},
		{
			name: "default block after the tier",
			src: `tier "app" { match = ["app"] }
default { apply = "allow" }`,
			apply: config.Allow, destroy: config.Human, defApply: config.Allow, defDestroy: config.Human,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := parse(t, tt.src)
			if tier := cfg.TierFor("app"); tier.Apply != tt.apply || tier.Destroy != tt.destroy {
				t.Errorf("app's tier: apply %s, destroy %s; want %s, %s", tier.Apply, tier.Destroy, tt.apply, tt.destroy)
			}
			if tier := cfg.TierFor("other"); tier.Apply != tt.defApply || tier.Destroy != tt.defDestroy {
				t.Errorf("default tier: apply %s, destroy %s; want %s, %s", tier.Apply, tier.Destroy, tt.defApply, tt.defDestroy)
			}
		})
	}
}

func TestTiersDoNotInheritTheDefaultBlocksOtherSettings(t *testing.T) {
	cfg := parse(t, `
default {
  plan_args    = ["-lock=false"]
  plan_expiry  = "10m"
  plan_profile = "shared"
}
tier "app" { match = ["app"] }
`)
	want := config.Tier{Name: "app", Match: globs(t, "app"), Apply: config.Human, Destroy: config.Human, PlanExpiry: time.Hour}
	if got := cfg.TierFor("app"); !reflect.DeepEqual(got, want) {
		t.Errorf("TierFor(app) = %+v, want %+v", got, want)
	}
}

func TestLoadUnreadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "terrace.hcl")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := config.Load(path)
	if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
		t.Errorf("Load(a folder) error = %v, kind %q, want kind %q", err, kind, errkind.KindConfig)
	}
}

// 2.3.19, 2.S5: every config terrace can't read is an error with HCL's
// diagnostic at the file and line.
func TestInvalidConfig(t *testing.T) {
	tests := []struct {
		name    string
		src     string
		line    int
		summary string
	}{
		{"bad HCL", "tier \"app\" {\n  match = [\n", 3, "Missing expression"},
		{"unknown block", "default {}\nwidget {}\n", 2, "Unsupported block type"},
		{"unknown top-level attribute", "\nparalelism = 4\n", 2, "Unsupported argument"},
		{"unknown tier attribute", "tier \"app\" {\n  match = [\"app\"]\n  aply = \"allow\"\n}\n", 3, "Unsupported argument"},
		{"match in the default block", "default {\n  match = [\"app\"]\n}\n", 2, "Unsupported argument"},
		{"apply out of its set", "default {\n  destroy = \"human\"\n  apply = \"alow\"\n}\n", 3, "Invalid apply"},
		{"destroy out of its set", "tier \"app\" {\n  match = [\"app\"]\n\n  destroy = \"ask\"\n}\n", 4, "Invalid destroy"},
		{"level of the wrong type", "default {\n  apply = [\"allow\"]\n}\n", 2, "Unsuitable value type"},
		{"bad duration", "tier \"app\" {\n  match = [\"app\"]\n  plan_expiry = \"an hour\"\n}\n", 3, "Invalid plan_expiry"},
		{"zero duration", "default {\n  plan_expiry = \"0s\"\n}\n", 2, "Invalid plan_expiry"},
		{"bad glob", "tier \"app\" {\n  match = [\n    \"app\",\n    \"region-[ab\",\n  ]\n}\n", 4, "Invalid glob"},
		{"missing match", "\ntier \"app\" {\n  apply = \"allow\"\n}\n", 2, "Missing required argument"},
		{"empty match", "tier \"app\" {\n  match = []\n}\n", 2, "Empty match"},
		{"duplicate tier", "tier \"app\" {\n  match = [\"a\"]\n}\ntier \"app\" {\n  match = [\"b\"]\n}\n", 4, "Duplicate tier"},
		{"tier named default", "\ntier \"default\" {\n  match = [\"a\"]\n}\n", 2, "Reserved tier name"},
		{"empty tier name", "tier \"\" {\n  match = [\"a\"]\n}\n", 1, "Invalid tier name"},
		{"tier without a name", "\ntier {\n  match = [\"a\"]\n}\n", 2, "Missing name for tier"},
		{"two default blocks", "default {}\n\ndefault {}\n", 3, "Duplicate default block"},
		{"two account guards", "account_guard {\n  file = \"account.hcl\"\n  attribute = \"account_id\"\n}\naccount_guard {\n  file = \"account.hcl\"\n  attribute = \"account_id\"\n}\n", 5, "Duplicate account_guard block"},
		{"guard missing its attribute", "account_guard {\n  file = \"account.hcl\"\n}\n", 1, "Missing required argument"},
		{"guard file with a folder", "account_guard {\n  file = \"config/account.hcl\"\n  attribute = \"locals.account_id\"\n}\n", 2, "Invalid file"},
		{"guard attribute not a path", "account_guard {\n  file = \"account.hcl\"\n  attribute = \"locals..account_id\"\n}\n", 3, "Invalid attribute"},
		{"unknown placeholder", "tier \"app\" {\n  match = [\"app\"]\n  apply_profile = \"{acount}-apply\"\n}\n", 3, "Invalid apply_profile"},
		{"unclosed placeholder", "default {\n  plan_profile = \"{account\"\n}\n", 2, "Invalid plan_profile"},
		{"zero parallelism", "\n\nparallelism = 0\n", 3, "Invalid parallelism"},
		{"fractional parallelism", "parallelism = 2.5\n", 1, "Unsuitable value type"},
		{"data_holding not a list", "data_holding = \"terraform_data\"\n", 1, "Unsuitable value type"},
		{"source_map not a map", "source_map = [\"../modules\"]\n", 1, "Unsuitable value type"},
		{"a variable", "default {\n  apply = var.level\n}\n", 2, "Variables not allowed"},
		{"a function", "default {\n  plan_expiry = format(\"%dm\", 30)\n}\n", 2, "Function calls not allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := config.Parse([]byte(tt.src), "terrace.hcl")
			if err == nil {
				t.Fatalf("Parse = %+v, want an error", cfg)
			}
			cfgErr, ok := errors.AsType[*config.Error](err)
			if !ok {
				t.Fatalf("error = %v, want a *config.Error", err)
			}
			if kind, _ := errkind.Of(err); kind != errkind.KindConfig {
				t.Errorf("kind = %q, want %q", kind, errkind.KindConfig)
			}
			first := cfgErr.Diagnostics[0]
			if first.Subject == nil || first.Subject.Filename != "terrace.hcl" || first.Subject.Start.Line != tt.line {
				t.Errorf("first diagnostic %q at %v, want terrace.hcl line %d", first.Summary, first.Subject, tt.line)
			}
			if tt.summary != "" && first.Summary != tt.summary {
				t.Errorf("first diagnostic = %q: %s, want %q", first.Summary, first.Detail, tt.summary)
			}
		})
	}
}

func TestInvalidConfigReportsEveryError(t *testing.T) {
	_, err := config.Parse([]byte("default {\n  apply = \"alow\"\n  destroy = \"nevr\"\n}\n"), "terrace.hcl")
	cfgErr, ok := errors.AsType[*config.Error](err)
	if !ok || len(cfgErr.Diagnostics) != 2 {
		t.Fatalf("error = %v, want two diagnostics", err)
	}
}

func TestErrorWritesHCLText(t *testing.T) {
	src := "default {\n  apply = \"alow\"\n}\n"
	_, err := config.Parse([]byte(src), "terrace.hcl")
	cfgErr, ok := errors.AsType[*config.Error](err)
	if !ok {
		t.Fatalf("error = %v, want a *config.Error", err)
	}
	var out bytes.Buffer
	if err := cfgErr.WriteText(&out, 0, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Error: Invalid apply", "on terrace.hcl line 2, in default:", `apply = "alow"`, `not "alow"`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("text = %q, want it to hold %q", out.String(), want)
		}
	}
}

func TestTopLevelSettings(t *testing.T) {
	cfg := parse(t, `
data_holding = ["terraform_data", "aws_efs_file_system"]
source_map   = { "git::https://github.com/acme/modules.git" = "../modules", "git::https://github.com/acme/network.git" = "../network" }
parallelism  = 4
`)
	if want := []string{"terraform_data", "aws_efs_file_system"}; !reflect.DeepEqual(cfg.DataHolding, want) {
		t.Errorf("DataHolding = %v, want %v", cfg.DataHolding, want)
	}
	if want := map[string]string{
		"git::https://github.com/acme/modules.git": "../modules",
		"git::https://github.com/acme/network.git": "../network",
	}; !maps.Equal(cfg.SourceMap, want) {
		t.Errorf("SourceMap = %v, want %v", cfg.SourceMap, want)
	}
	if cfg.Parallelism != 4 {
		t.Errorf("Parallelism = %d, want 4", cfg.Parallelism)
	}
}
