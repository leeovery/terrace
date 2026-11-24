package shellword_test

import (
	"testing"

	"github.com/leeovery/terrace/internal/shellword"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

func TestQuoteLeavesAPlainWordAndQuotesAnyOther(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"a plain word", "acme-prod/production", "acme-prod/production"},
		{"a space", "acme prod", "'acme prod'"},
		{"a single quote", "alex's", `'alex'\''s'`},
		{"nothing", "", "''"},
		{"a glob", "a*", "'a*'"},
		{"an equals sign within", "--profile=admin@acme-prod", "--profile=admin@acme-prod"},
		{"a leading equals sign, zsh's command path", "=ls", "'=ls'"},
		{"a leading tilde, a home folder", "~acme", "'~acme'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := shellword.Quote(tt.in); got != tt.want {
				t.Errorf("Quote(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestJoinQuotesEachWordAlone(t *testing.T) {
	got := shellword.Join("terrace", "apply", "acme prod/api", "--local")

	if want := "terrace apply 'acme prod/api' --local"; got != want {
		t.Errorf("Join() = %q, want %q", got, want)
	}
}
