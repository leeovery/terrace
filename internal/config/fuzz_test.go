package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/unit"
)

func FuzzParseGlob(f *testing.F) {
	for _, seed := range []struct{ pattern, unit string }{
		{"*/production/**", "acme-prod/production/api"},
		{"legacy/common/global/dns-writer-*", "legacy/common/global/dns-writer-eu"},
		{"a/**/**/c", "a/c"},
		{"region-[^ab]", "region-c"},
		{"**", "."},
	} {
		f.Add(seed.pattern, seed.unit)
	}
	f.Fuzz(func(t *testing.T, pattern, s string) {
		g, err := config.ParseGlob(pattern)
		if err != nil {
			return
		}
		again, err := config.ParseGlob(g.String())
		if err != nil {
			t.Fatalf("ParseGlob(%q) reads, but its String %q doesn't: %v", pattern, g.String(), err)
		}
		u, err := unit.ParsePath(s)
		if err != nil {
			return
		}
		if g.Match(u) != again.Match(u) {
			t.Errorf("ParseGlob(%q) and its String's glob disagree on %q", pattern, u)
		}
	})
}

func FuzzParse(f *testing.F) {
	example, err := os.ReadFile(filepath.Join("testdata", "example.hcl"))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(example)
	f.Add([]byte(""))
	f.Add([]byte("default {\n  apply = \"alow\"\n}\n"))
	f.Fuzz(func(t *testing.T, src []byte) {
		cfg, err := config.Parse(src, "terrace.hcl")
		if err != nil {
			return
		}
		for _, v := range []config.Verb{config.VerbPlan, config.VerbOutput, config.VerbApply, config.VerbDestroy} {
			p, err := cfg.Policy(v, []config.Unit{{Path: unit.Root(), Account: "acme-prod"}})
			if err == nil && p.Level != config.LevelAllow && p.Level != config.LevelHuman {
				t.Errorf("Parse(%q).Policy(%s) = level %q, want a level it knows that isn't never", src, v, p.Level)
			}
		}
	})
}
