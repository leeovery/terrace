package home_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/home"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/seam"
)

// Decision 86: the logins say what they are, and each account not logged
// in says how it stands: logged out, the one whose login command shows
// under the line leading to it; in the wrong account; or that terrace
// can't tell. Counted short of room, those not logged in read so where
// any isn't logged out.
func TestTheLoginsSayHowEachAccountStands(t *testing.T) {
	t.Parallel()
	wrong := signedIn("acme-shared")
	wrong.Login.Reaches = "444455556666"
	untold := lists.Profile{Profile: "acme-staging", Login: lists.Login{Unchecked: lists.Unchecked{Reason: lists.UncheckedOutOfReach}}}
	w := idleWorld()
	w.Logins = append(logins(), login(wrong), login(untold), login(signedOut("acme-staging")))

	lines := drawn(t, w, screen.Size{Cols: 173, Rows: 53})

	want := " logins  ✓ acme-prod   ✓ acme-staging   ✗ acme-shared logged out; to log in:   ✗ acme-shared wrong account   · acme-staging can't tell   ✗ acme-staging logged out"
	if !has(lines, want) {
		t.Errorf("home reads\n%s\nwant %q in it", strings.Join(lines, "\n"), want)
	}
	w.Logins = []home.Login{login(signedOut("acme-prod")), login(wrong), login(untold)}
	if lines := drawn(t, w, screen.Size{Cols: 52, Rows: 30}); !has(lines, " ✗ 3 not logged in") {
		t.Errorf("home reads\n%s\nwant ✗ 3 not logged in", strings.Join(lines, "\n"))
	}
}

// Decision 86: the unit under the cursor says what the run that holds it
// waits on the person for, that it can't be approved, its delete sign-in
// not set up, or that its plan can still be applied.
func TestTheUnitUnderTheCursorSaysWhatItsRunWaitsFor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		state   seam.State
		missing bool
		want    string
	}{
		{"waiting", seam.StateWaiting, false, "run k7f2   +1 ~2 ±1 · waits for your approval"},
		{"its sign-in not set up", seam.StateWaiting, true, "run k7f2   +1 ~2 ±1 · can't be approved: its delete sign-in wasn't set up"},
		{"signing in", seam.StateSigningIn, false, "run k7f2   +1 ~2 ±1 · waits for your delete sign-in"},
		{"planned", seam.StatePlanned, false, "run k7f2   +1 ~2 ±1 · can still be applied"},
		{"planned, its sign-in not set up", seam.StatePlanned, true, "run k7f2   +1 ~2 ±1 · can't be approved: its delete sign-in wasn't set up"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := homeWorld()
			for i := range w.Units {
				for k := range w.Units[i].Holding {
					w.Units[i].Holding[k].State, w.Units[i].Holding[k].SignInMissing = tt.state, tt.missing
				}
			}
			if lines := drawn(t, w, screen.Size{Cols: 173, Rows: 53}, toDatabase...); !has(lines, tt.want) {
				t.Errorf("home reads\n%s\nwant %q in it", strings.Join(lines, "\n"), tt.want)
			}
		})
	}
}

// Where the run that holds the unit under the cursor says where it stands
// under its counts, short of room, its changes follow that line, not the
// counts' own.
func TestTheRunsChangesFollowItsWrappedLine(t *testing.T) {
	t.Parallel()
	w := homeWorld()
	for i := range w.Units {
		for k := range w.Units[i].Holding {
			w.Units[i].Holding[k].State = seam.StateSigningIn
		}
	}

	lines := drawn(t, w, screen.Size{Cols: 108, Rows: 44}, toDatabase...)

	at := slices.IndexFunc(lines, func(l string) bool { return strings.HasSuffix(l, "│ run k7f2   +1 ~2 ±1") })
	if at < 0 || at+2 >= len(lines) || !strings.HasSuffix(lines[at+1], "│            waits for your delete sign-in") || !strings.Contains(lines[at+2], "│            ± ") {
		t.Errorf("home reads\n%s\nwant k7f2's counts, where it stands under them, then its changes", strings.Join(lines, "\n"))
	}
}

// Where a run more would take the table to two lines a run and runs are
// left out, the rows they'd leave blank go to the columns: the recent runs
// end with the gap before the logins, no blank rows above it.
func TestRecentRunsLeftOutLeaveNoBlankRows(t *testing.T) {
	t.Parallel()
	lines := drawn(t, idleWorld(), screen.Size{Cols: 108, Rows: 24})

	at := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "   ▼ ") && strings.HasSuffix(l, " more runs") })
	if at < 0 || at+2 >= len(lines) || strings.TrimSpace(lines[at+1]) != "" || !strings.HasPrefix(lines[at+2], " logins") {
		t.Errorf("home reads\n%s\nwant the recent runs to end one row above the logins", strings.Join(lines, "\n"))
	}
}
