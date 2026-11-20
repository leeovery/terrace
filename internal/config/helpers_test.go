package config_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/testguard"
	"github.com/leeovery/terrace/internal/unit"
)

func TestMain(m *testing.M) { testguard.Main(m) }

func parse(t *testing.T, src string) *config.Config {
	t.Helper()
	cfg, err := config.Parse([]byte(src), "terrace.hcl")
	if err != nil {
		t.Fatalf("Parse error = %v", err)
	}
	return cfg
}

// example is the spec's full example, 2.3.20.
func example(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Load(filepath.Join("testdata", "example.hcl"))
	if err != nil {
		t.Fatalf("Load(example) error = %v", err)
	}
	return cfg
}

// block is an HCL block of kind with each line inside it.
func block(kind string, lines ...string) string {
	var b strings.Builder
	b.WriteString(kind + " {\n")
	for _, l := range lines {
		b.WriteString("  " + l + "\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// tier is a tier block named name matching glob, with lines after its
// match.
func tier(name, glob string, lines ...string) string {
	return block(fmt.Sprintf("tier %q", name), append([]string{fmt.Sprintf("match = [%q]", glob)}, lines...)...)
}

func path(t *testing.T, s string) unit.Path {
	t.Helper()
	p, err := unit.ParsePath(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func paths(t *testing.T, ss ...string) []unit.Path {
	t.Helper()
	ps := make([]unit.Path, len(ss))
	for i, s := range ss {
		ps[i] = path(t, s)
	}
	return ps
}

// units are units with no account at each path.
func units(t *testing.T, ss ...string) []config.Unit {
	t.Helper()
	us := make([]config.Unit, len(ss))
	for i, s := range ss {
		us[i] = config.Unit{Path: path(t, s)}
	}
	return us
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

func policy(t *testing.T, cfg *config.Config, v config.Verb, us []config.Unit) config.Policy {
	t.Helper()
	p, err := cfg.Policy(v, us)
	if err != nil {
		t.Fatalf("Policy(%s) error = %v", v, err)
	}
	return p
}
