package home_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/seam"
)

// Decision 86: the logins say what they are, and each account not logged
// in says how it stands: logged out, with how to log in where there's a
// command; in the wrong account; or that terrace can't tell.
func TestTheLoginsSayHowEachAccountStands(t *testing.T) {
	t.Parallel()
	wrong := signedIn("acme-shared")
	wrong.Login.Reaches = "444455556666"
	untold := lists.Profile{Profile: "acme-staging", Login: lists.Login{Unchecked: lists.Unchecked{Reason: lists.UncheckedOutOfReach}}}
	w := idleWorld()
	w.Logins = append(logins(), login(wrong), login(untold))

	lines := drawn(t, w, screen.Size{Cols: 173, Rows: 53})

	want := " logins  ✓ acme-prod   ✓ acme-staging   ✗ acme-shared logged out; to log in:   ✗ acme-shared wrong account   · acme-staging can't tell"
	if !has(lines, want) {
		t.Errorf("home reads\n%s\nwant %q in it", strings.Join(lines, "\n"), want)
	}
}

// Decision 86: the unit under the cursor says what the run that holds it
// waits on the person for, or that its plan can still be applied.
func TestTheUnitUnderTheCursorSaysWhatItsRunWaitsFor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		state seam.State
		want  string
	}{
		{seam.StateWaiting, "run k7f2   +1 ~2 ±1 · waits for your approval"},
		{seam.StateSigningIn, "run k7f2   +1 ~2 ±1 · waits for your delete sign-in"},
		{seam.StatePlanned, "run k7f2   +1 ~2 ±1 · can still be applied"},
	}
	for _, tt := range tests {
		t.Run(string(tt.state), func(t *testing.T) {
			t.Parallel()
			w := homeWorld()
			for i := range w.Units {
				for k := range w.Units[i].Holding {
					w.Units[i].Holding[k].State = tt.state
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
