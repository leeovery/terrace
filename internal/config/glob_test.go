package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
)

func TestGlobMatch(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		unit    string
		want    bool
	}{
		{"a plain path matches itself", "legacy/dns", "legacy/dns", true},
		{"a decomposed name matches a composed glob", "caf\u00e9/**", "cafe\u0301/app", true},
		{"a composed name matches a decomposed glob", "cafe\u0301/*", "caf\u00e9/app", true},
		{"a composed name misses another name", "caf\u00e9/*", "cafe/app", false},
		{"a plain path misses a folder below", "legacy/dns", "legacy/dns/eu-west-1", false},
		{"a plain path misses a folder above", "legacy/dns", "legacy", false},

		{"* fills one folder name", "*/production", "acme-prod/production", true},
		{"* fills no less than one name", "*/production", "production", false},
		{"* fills no more than one name", "*/production", "acme/prod/production", false},
		{"* ends a name", "legacy/common/global/dns-writer-*", "legacy/common/global/dns-writer-eu", true},
		{"* keeps the name's start", "legacy/common/global/dns-writer-*", "legacy/common/global/dns-reader", false},
		{"* stays in its name", "legacy/common/global/dns-writer-*", "legacy/common/global/dns-writer-eu/zone", false},

		{"** at the start fills no folders", "**/database", "database", true},
		{"** at the start fills many", "**/database", "acme-prod/production/database", true},
		{"** at the start keeps the end", "**/database", "acme-prod/production/database/replica", false},

		{"** at the end fills no folders", "*/production/**", "acme-prod/production", true},
		{"** at the end fills many", "*/production/**", "acme-prod/production/eu-west-1/api/database", true},
		{"** at the end keeps the start", "*/production/**", "acme-prod/staging/eu-west-1", false},

		{"** in the middle fills no folders", "acme-prod/**/database", "acme-prod/database", true},
		{"** in the middle fills many", "acme-prod/**/database", "acme-prod/production/eu-west-1/database", true},
		{"** in the middle keeps both ends", "acme-prod/**/database", "acme-staging/production/database", false},
		{"two ** fill none each", "a/**/b/**/c", "a/b/c", true},
		{"two ** fill some each", "a/**/b/**/c", "a/x/b/y/z/c", true},
		{"two ** keep the name between", "a/**/b/**/c", "a/x/y/c", false},
		{"repeated ** read as one", "a/**/**/c", "a/c", true},

		{"folder/** matches the folder", "legacy/**", "legacy", true},
		{"folder/** matches below it", "legacy/**", "legacy/common/global", true},
		{"folder/** misses a longer name", "legacy/**", "legacy-old/common", false},

		{"** matches the root", "**", ".", true},
		{"** matches any path", "**", "acme-prod/production", true},
		{"* misses the root", "*", ".", false},

		{"? fills one character", "region-?", "region-a", true},
		{"? fills no more than one", "region-?", "region-ab", false},
		{"? fills no less than one", "region-?/x", "region-/x", false},
		{"[...] matches a character in it", "region-[ab]", "region-b", true},
		{"[...] misses a character outside it", "region-[ab]", "region-c", false},
		{"[^...] misses a character in it", "region-[^ab]", "region-a", false},
		{"[^...] matches a character outside it", "region-[^ab]", "region-c", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g, err := config.ParseGlob(tt.pattern)
			if err != nil {
				t.Fatalf("ParseGlob(%q) error = %v", tt.pattern, err)
			}
			if got := g.Match(path(t, tt.unit)); got != tt.want {
				t.Errorf("ParseGlob(%q).Match(%q) = %v, want %v", tt.pattern, tt.unit, got, tt.want)
			}
		})
	}
}

func TestParseGlobRefuses(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
	}{
		{"an empty glob", ""},
		{"an absolute glob", "/legacy/**"},
		{"a trailing slash", "legacy/"},
		{"an empty folder name", "legacy//dns"},
		{"a . name", "./legacy"},
		{"a .. name", "legacy/../prod"},
		{"** ending a name", "legacy**"},
		{"** starting a name", "**legacy/dns"},
		{"an unclosed class", "region-[ab"},
		{"a trailing escape", `region-\`},
		{"braces", "legacy/{dns,vpc}"},
		{"a lone brace", "legacy/dns}"},
		{"a shell's negated class", "region-[!ab]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if g, err := config.ParseGlob(tt.pattern); err == nil {
				t.Errorf("ParseGlob(%q) = %v, want an error", tt.pattern, g)
			}
		})
	}
}

// Many ** against a deep path take time in proportion to the glob and the
// path, not exponential in the number of **: a matcher that backtracks
// takes minutes over this one.
func TestGlobMatchIsLinearInItsStars(t *testing.T) {
	g, err := config.ParseGlob(strings.Repeat("**/a/", 12) + "b")
	if err != nil {
		t.Fatal(err)
	}
	u := path(t, strings.TrimSuffix(strings.Repeat("a/", 60), "/"))

	start := time.Now()
	matched := g.Match(u)
	took := time.Since(start)

	if matched {
		t.Errorf("%s matched %s, which has no b", g, u)
	}
	if took > time.Second {
		t.Errorf("Match took %s, want well under a second", took)
	}
}
