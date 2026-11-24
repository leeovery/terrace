package home_test

import (
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/home"
	"github.com/leeovery/terrace/internal/ink"
)

// plainText is rows' text, a line a row, trailing blanks trimmed.
func plainText(rows []ink.Row) string {
	lines := make([]string, len(rows))
	for i := range rows {
		lines[i] = strings.TrimRight(rows[i].Text(), " ")
	}
	return strings.Join(lines, "\n")
}

// Bare terrace where stdout is no terminal prints home's runs going or
// waiting, as its head shows them, and the logins under them; with none
// going, a line says so; with the logins unknown, they're left out.
func TestPlainHomePrintsTheRunsGoingAndTheLogins(t *testing.T) {
	t.Parallel()
	noLogins := homeWorld()
	noLogins.Logins = nil
	tests := []struct {
		name  string
		world home.World
		want  string
	}{
		{"runs going", homeWorld(), strings.Join([]string{
			" ? k7f2  apply acme-prod/production       waits for your click and sign-in · ✖1 ▲3                       expires in 52m",
			" ⠋ m3q9  plan acme-staging/staging/api    agent · 4 of 6 planned                                                 1m 12s",
			"",
			" ✓ acme-prod   ✓ acme-staging   ✗ acme-shared signed out; to sign in:",
			"   aws sso login --profile acme-shared",
		}, "\n")},
		{"none going", idleWorld(), strings.Join([]string{
			" no runs going or waiting",
			"",
			" ✓ acme-prod   ✓ acme-staging   ✗ acme-shared signed out; to sign in:",
			"   aws sso login --profile acme-shared",
		}, "\n")},
		{"the logins unknown", noLogins, strings.Join([]string{
			" ? k7f2  apply acme-prod/production       waits for your click and sign-in · ✖1 ▲3                       expires in 52m",
			" ⠋ m3q9  plan acme-staging/staging/api    agent · 4 of 6 planned                                                 1m 12s",
		}, "\n")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := plainText(home.Plain(tt.world, 120, at1410)); got != tt.want {
				t.Errorf("plain home reads\n%s\nwant\n%s", got, tt.want)
			}
		})
	}
}
