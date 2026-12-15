package home_test

import (
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/home"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/seam/seamtest"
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
			" ? k7f2  apply acme-prod/production       destroys 1 resource · waits for your approval · ✖1 ▲3     plan expires in 52m",
			" ⠋ m3q9  plan acme-staging/staging/api    started by the agent · 4 of 6 units planned                            1m 12s",
			"",
			" logins  ✓ acme-prod   ✓ acme-staging   ✗ acme-shared logged out; to log in:",
			"   aws sso login --profile acme-shared",
		}, "\n")},
		{"none going", idleWorld(), strings.Join([]string{
			" no runs going or waiting",
			"",
			" logins  ✓ acme-prod   ✓ acme-staging   ✗ acme-shared logged out; to log in:",
			"   aws sso login --profile acme-shared",
		}, "\n")},
		{"the logins unknown", noLogins, strings.Join([]string{
			" ? k7f2  apply acme-prod/production       destroys 1 resource · waits for your approval · ✖1 ▲3     plan expires in 52m",
			" ⠋ m3q9  plan acme-staging/staging/api    started by the agent · 4 of 6 units planned                            1m 12s",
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

// Without the account guard, a login whose credentials the estate's own
// config chooses is no account terrace knows: the logins leave it out,
// and where it's the only one, the line says the accounts are unknown and
// what names them.
func TestTheLoginsLeaveOutAnAccountTerraceDoesNotKnow(t *testing.T) {
	t.Parallel()
	when := listview.When{Now: at1410, Zone: seamtest.Zone}
	empty := lists.Profile{Login: lists.Login{Unchecked: lists.Unchecked{Reason: lists.UncheckedEnvironmentEmpty}}}
	unknown := home.LoginOf(listview.Account{Profiles: []lists.Profile{empty}}, when)
	profiled := home.LoginOf(listview.Account{Profiles: []lists.Profile{signedIn("acme-prod")}}, when)
	tests := []struct {
		name   string
		logins []home.Login
		want   string
	}{
		{"every one unknown", []home.Login{unknown}, " · terrace doesn't know which accounts this repo uses: name them in an account_guard block in terrace.hcl"},
		{"one known", []home.Login{profiled, unknown}, " logins  ✓ acme-prod"},
		{"the guard set", logins(), " logins  ✓ acme-prod   ✓ acme-staging   ✗ acme-shared logged out; to log in:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := idleWorld()
			w.Logins = tt.logins
			lines := strings.Split(plainText(home.Plain(w, 120, at1410)), "\n")
			if len(lines) < 3 || lines[2] != tt.want {
				t.Errorf("plain home reads\n%s\nwant its logins %q", strings.Join(lines, "\n"), tt.want)
			}
		})
	}
}
