package config_test

import (
	"errors"
	"os"
	stdpath "path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"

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
		got := g.Match(u)
		if got != again.Match(u) {
			t.Errorf("ParseGlob(%q) and its String's glob disagree on %q", pattern, u)
		}
		// Names compare composed, so the references see both sides that way.
		composed := norm.NFC.String(pattern)
		segments := strings.Split(composed, "/")
		names := strings.Split(norm.NFC.String(u.String()), "/")
		if u.IsRoot() {
			names = nil
		}
		if strings.Count(pattern, "**") > 8 || len(names) > 24 {
			return
		}
		if want := referenceMatch(segments, names); got != want {
			t.Errorf("ParseGlob(%q).Match(%q) = %v, the reference says %v", pattern, u, got, want)
		}
		// Over a whole path, path.Match lets a class such as [^0] take a /,
		// which a folder's name never holds: only globs without one compare.
		if !slices.Contains(segments, "**") && !strings.Contains(pattern, "[") && !u.IsRoot() {
			if want, _ := stdpath.Match(composed, norm.NFC.String(u.String())); got != want {
				t.Errorf("ParseGlob(%q).Match(%q) = %v, path.Match says %v", pattern, u, got, want)
			}
		}
	})
}

// referenceMatch is the plain backtracking matcher a glob's meaning is
// written in: ** takes any number of folders, every other segment one, as
// path.Match has it. Exponential in its **, so fed only small cases.
func referenceMatch(segments, names []string) bool {
	if len(segments) == 0 {
		return len(names) == 0
	}
	if segments[0] == "**" {
		for skip := range len(names) + 1 {
			if referenceMatch(segments[1:], names[skip:]) {
				return true
			}
		}
		return false
	}
	if len(names) == 0 {
		return false
	}
	ok, _ := stdpath.Match(segments[0], names[0])
	return ok && referenceMatch(segments[1:], names[1:])
}

func FuzzParse(f *testing.F) {
	example, err := os.ReadFile(filepath.Join("testdata", "example.hcl"))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(example, "acme-prod/production/api", "legacy/dns")
	f.Add([]byte(""), ".", "acme-prod/tools")
	f.Add([]byte("default {\n  apply = \"alow\"\n}\n"), "app", "app")
	f.Fuzz(func(t *testing.T, src []byte, first, second string) {
		cfg, err := config.Parse(src, "terrace.hcl")
		if err != nil {
			return
		}
		for _, tier := range append(cfg.Tiers(), cfg.Default()) {
			if !known(tier.Apply) || !known(tier.Destroy) || tier.PlanExpiry <= 0 {
				t.Errorf("Parse(%q) gave tier %q apply %q, destroy %q, expiry %s: want known levels and an expiry above zero",
					src, tier.Name, tier.Apply, tier.Destroy, tier.PlanExpiry)
			}
		}
		a, errA := unit.ParsePath(first)
		b, errB := unit.ParsePath(second)
		if errA != nil || errB != nil {
			return
		}
		for _, v := range []config.Verb{config.VerbPlan, config.VerbOutput, config.VerbApply, config.VerbDestroy} {
			alone, okAlone := level(t, cfg, v, a)
			both, okBoth := level(t, cfg, v, a, b)
			if okAlone && okBoth && alone.StricterThan(both) {
				t.Errorf("Parse(%q): %s of %s needs %s, and adding %s drops it to %s", src, v, a, alone, b, both)
			}
		}
	})
}

func known(l config.Level) bool {
	_, err := config.ParseLevel(string(l))
	return err == nil
}

// level is the level a run of v over paths needs, refused for never or
// not, and false where the run is refused for something else: profiles
// its units can't share.
func level(t *testing.T, cfg *config.Config, v config.Verb, paths ...unit.Path) (config.Level, bool) {
	t.Helper()
	us := make([]config.Unit, len(paths))
	for i, p := range paths {
		us[i] = config.Unit{Path: p, Account: "acme-prod"}
	}
	p, err := cfg.Policy(v, us)
	if _, never := errors.AsType[*config.NeverError](err); never {
		return config.LevelNever, true
	}
	if _, profiles := errors.AsType[*config.ProfilesError](err); profiles {
		return "", false
	}
	if err != nil {
		t.Fatalf("Policy(%s, %v) = %v, want a level or a refusal", v, paths, err)
	}
	if !known(p.Level) || p.Level == config.LevelNever {
		t.Fatalf("Policy(%s, %v) = level %q, want a level it knows that isn't never", v, paths, p.Level)
	}
	return p.Level, true
}
