package config_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/config"
)

func TestGlobMatch(t *testing.T) {
	tests := []struct {
		pattern string
		unit    string
		want    bool
	}{
		{"legacy/dns", "legacy/dns", true},
		{"legacy/dns", "legacy/dns/eu-west-1", false},
		{"legacy/dns", "legacy", false},

		{"*/production", "acme-prod/production", true},
		{"*/production", "production", false},
		{"*/production", "acme/prod/production", false},
		{"legacy/common/global/dns-writer-*", "legacy/common/global/dns-writer-eu", true},
		{"legacy/common/global/dns-writer-*", "legacy/common/global/dns-reader", false},
		{"legacy/common/global/dns-writer-*", "legacy/common/global/dns-writer-eu/zone", false},

		{"**/database", "database", true},
		{"**/database", "acme-prod/production/database", true},
		{"**/database", "acme-prod/production/database/replica", false},

		{"*/production/**", "acme-prod/production", true},
		{"*/production/**", "acme-prod/production/eu-west-1/api/database", true},
		{"*/production/**", "acme-prod/staging/eu-west-1", false},

		{"acme-prod/**/database", "acme-prod/database", true},
		{"acme-prod/**/database", "acme-prod/production/eu-west-1/database", true},
		{"acme-prod/**/database", "acme-staging/production/database", false},
		{"a/**/b/**/c", "a/b/c", true},
		{"a/**/b/**/c", "a/x/b/y/z/c", true},
		{"a/**/b/**/c", "a/x/y/c", false},

		{"legacy/**", "legacy", true},
		{"legacy/**", "legacy/common/global", true},
		{"legacy/**", "legacy-old/common", false},

		{"**", ".", true},
		{"**", "acme-prod/production", true},
		{"*", ".", false},

		{"region-?", "region-a", true},
		{"region-?", "region-ab", false},
		{"region-[ab]", "region-b", true},
		{"region-[ab]", "region-c", false},
		{"region-?/x", "region-/x", false},
	}
	for _, tt := range tests {
		g, err := config.ParseGlob(tt.pattern)
		if err != nil {
			t.Fatalf("ParseGlob(%q): %v", tt.pattern, err)
		}
		if got := g.Match(tt.unit); got != tt.want {
			t.Errorf("%q matching %q = %v, want %v", tt.pattern, tt.unit, got, tt.want)
		}
	}
}

func TestParseGlobRefuses(t *testing.T) {
	for _, pattern := range []string{
		"",
		"/legacy/**",
		"legacy/",
		"legacy//dns",
		"./legacy",
		"legacy/../prod",
		"legacy**",
		"**legacy/dns",
		"region-[ab",
		`region-\`,
	} {
		if g, err := config.ParseGlob(pattern); err == nil {
			t.Errorf("ParseGlob(%q) = %v, want an error", pattern, g)
		}
	}
}
