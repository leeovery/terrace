package home_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/home"
	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/screen/screentest"
	"github.com/leeovery/terrace/internal/seam"
)

// drawn is the text of home over w at size, after keys.
func drawn(t *testing.T, w home.World, size screen.Size, keys ...string) []string {
	t.Helper()
	got, err := screentest.Capture(t.Context(), home.New(nil, w), screentest.Fixture{Size: size, Now: at1410, Keys: keys}, nordfox)
	if err != nil {
		t.Fatal(err)
	}
	g, err := frametest.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	return g.Text()
}

// has reports whether a line of lines holds part.
func has(lines []string, part string) bool {
	return slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, part) })
}

// Short of rows, home keeps its keys on the last row, the logins, and the
// cursor's row in sight; recent runs show only where two of them fit, the
// rest counted.
func TestShortOfRowsHomeKeepsWhatItsFor(t *testing.T) {
	t.Parallel()
	for rows := 53; rows >= 12; rows-- {
		lines := drawn(t, homeWorld(), screen.Size{Cols: 173, Rows: rows}, toDatabase...)
		switch {
		case !strings.Contains(lines[len(lines)-1], "q quit"):
			t.Errorf("at 173x%d the last row reads %q, want the keys", rows, lines[len(lines)-1])
		case !has(lines, "acme-shared"):
			t.Errorf("at 173x%d home reads\n%s\nwant the logins", rows, strings.Join(lines, "\n"))
		case !has(lines, "▌  database"):
			t.Errorf("at 173x%d home reads\n%s\nwant the cursor's row", rows, strings.Join(lines, "\n"))
		}
		recent := slices.IndexFunc(lines, func(l string) bool { return strings.TrimSpace(l) == "recent runs" })
		if recent < 0 {
			continue
		}
		if !strings.Contains(lines[recent+1], "f9t1") || !strings.Contains(lines[recent+2], "u3k9") {
			t.Errorf("at 173x%d recent runs read\n%s\nwant two runs at least", rows, strings.Join(lines[recent:], "\n"))
		}
		if shown := runsAfter(lines[recent+1:]); shown < len(earlierCodes) && !has(lines[recent:], "▼ "+strconv.Itoa(len(earlierCodes)-shown)+" more") {
			t.Errorf("at 173x%d recent runs show %d of %d, and don't count the rest", rows, shown, len(earlierCodes))
		}
	}
}

// Before discovery has found a unit, and in a repo with none, home draws
// its head, the logins and the keys, and every key but those that leave
// moves nothing; the search matches nothing.
func TestHomeWithNoUnitsDrawsItsFrame(t *testing.T) {
	t.Parallel()
	opening := home.World{Repo: "~/infra", Finding: true, Logins: logins(), Zone: homeWorld().Zone}
	empty := opening
	empty.Finding = false
	tests := []struct {
		name  string
		world home.World
		want  string
	}{
		{"discovery still finding", opening, "⠋ finding units"},
		{"no units", empty, "0 units"},
	}
	for _, tt := range tests {
		for _, size := range sweepSizes {
			lines := drawn(t, tt.world, size, "↓", "←", "→", "⏎", "s", "w", "p", "a", "/", "x", "esc")
			if !strings.Contains(lines[0], tt.want) || !strings.Contains(lines[len(lines)-1], "q quit") || !has(lines, "acme-shared") {
				t.Errorf("%s at %dx%d home reads\n%s\nwant %q in the header, the logins and the keys",
					tt.name, size.Cols, size.Rows, strings.Join(lines, "\n"), tt.want)
			}
		}
	}
}

// Decisions 76 and 85: while discovery runs, home shows the units the
// last one kept, uncounted, its header's spinner turning a frame with each
// spinner frame, alone where its words don't fit.
func TestWhileFindingTheSpinnerTurns(t *testing.T) {
	t.Parallel()
	size := screen.Size{Cols: 108, Rows: 24}
	h := home.New(nil, findingWorld())
	for i, want := range []string{"⠋ finding units", "⠙ finding units", "⠹ finding units"} {
		header := h.Draw(size, at1410.Add(time.Duration(i)*flow.SpinnerFrame))[0].Text()
		if !strings.HasSuffix(header, want) {
			t.Errorf("%d frames on, the header reads %q, want it to end %q", i, header, want)
		}
	}
	w := findingWorld()
	w.Repo = "~/src/a-long-repository-name"
	if header := home.New(nil, w).Draw(screen.Size{Cols: 52, Rows: 30}, at1410)[0].Text(); !strings.HasSuffix(header, " ⠋") || strings.Contains(header, "finding") {
		t.Errorf("at 52 columns the header reads %q, want the spinner alone", header)
	}
}

// Decision 85: until the logins first answer, their row reads that they're
// being checked, its spinner turning; once they have, it holds them, and
// where terrace knows none of their accounts, says so (decision 83). Home
// is busy, drawn at every spinner frame, while it's finding units or
// checking logins, and not otherwise.
func TestUntilTheyAnswerTheLoginsAreBeingChecked(t *testing.T) {
	t.Parallel()
	w := homeWorld()
	w.Logins, w.CheckingLogins = nil, true
	h := home.New(nil, w)
	rows := h.Draw(screen.Size{Cols: 108, Rows: 30}, at1410.Add(flow.SpinnerFrame))
	if !hasLine(rows, " ⠙ checking logins") || !h.Busy() {
		t.Errorf("checking the logins, home draws\n%s\nbusy %t; want a row reading \" ⠙ checking logins\", busy", texts(rows), h.Busy())
	}
	w.Logins, w.CheckingLogins = []home.Login{{Unknown: true}}, false
	rows = home.New(nil, w).Draw(screen.Size{Cols: 108, Rows: 30}, at1410)
	if !hasLine(rows, " · terrace doesn't know which accounts this repo uses: name them in an account_guard block in terrace.hcl") ||
		hasLine(rows, " ⠋ checking logins") {
		t.Errorf("answered with no account terrace knows, home draws\n%s\nwant the logins' row saying the accounts are unknown", texts(rows))
	}
	if h := home.New(nil, homeWorld()); h.Busy() {
		t.Errorf("with every unit found and the logins answered, home is busy")
	}
	if h := home.New(nil, findingWorld()); !h.Busy() {
		t.Errorf("finding units, home isn't busy")
	}
}

// hasLine reports whether one of rows reads line.
func hasLine(rows []ink.Row, line string) bool {
	return slices.ContainsFunc(rows, func(r ink.Row) bool { return r.Text() == line })
}

// texts are rows' text, a line each.
func texts(rows []ink.Row) string {
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(r.Text() + "\n")
	}
	return b.String()
}

// earlierCodes are the frames' recent runs, newest first.
var earlierCodes = []string{"f9t1", "u3k9", "h3w8", "w2j5", "d8x3", "n4p8", "c6y0", "g2l8", "e5b3", "j4s7", "x2w6"}

// runsAfter is how many of lines, from the first, are recent runs' rows.
func runsAfter(lines []string) int {
	n := 0
	for n < len(lines) && n < len(earlierCodes) && strings.Contains(lines[n], earlierCodes[n]) {
		n++
	}
	return n
}

// Decision 76: a name wider than its column is cut with …, a unit's from
// its start and a folder's at its end, so every column fits the screen and
// the unit under the cursor keeps its room beside them.
func TestALongNameIsCutSoEveryColumnKeepsItsRoom(t *testing.T) {
	t.Parallel()
	lines := drawn(t, longWorld(), screen.Size{Cols: 108, Rows: 24}, toDatabase...)
	cursor := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "▌") })
	if cursor < 0 {
		t.Fatalf("home reads\n%s\nwant the cursor's row drawn", strings.Join(lines, "\n"))
	}
	row := lines[cursor]
	if !strings.Contains(row, "▌  …") || !strings.Contains(row, "-database") || !strings.Contains(row, "tier       production") {
		t.Errorf("the cursor's row reads %q, want its unit cut from its start, and the unit under the cursor beside it", row)
	}
	if !has(lines, "shared-pla… ") {
		t.Errorf("home reads\n%s\nwant shared-platform-services cut at its end", strings.Join(lines, "\n"))
	}
}

// Short of room, the logins count the accounts logged in, and name those
// that aren't, the account whose login command shows under the line
// leading to it. The accounts that aren't logged in never give way and are
// never cut: where no line naming them fits, both are counted, and the
// line under points to the list that names them.
func TestTheShortLoginsCountTheAccountsLoggedIn(t *testing.T) {
	t.Parallel()
	oneOut := []home.Login{login(signedIn("acme-prod")), login(signedIn("acme-staging")), login(signedOut("acme-shared"))}
	threeOut := []home.Login{login(signedOut("acme-prod")), login(signedOut("acme-staging")), login(signedOut("acme-shared"))}
	tests := []struct {
		name   string
		logins []home.Login
		cols   int
		want   []string
	}{
		{"one logged out", oneOut, 52, []string{" ✓ 2 accounts logged in   ✗ acme-shared logged out:", "   aws sso login --profile acme-shared"}},
		{"three logged out at 52", threeOut, 52, []string{" ✗ 3 accounts logged out", "   terrace accounts to see which"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := homeWorld()
			w.Logins = tt.logins
			lines := drawn(t, w, screen.Size{Cols: tt.cols, Rows: 30})
			at := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, tt.want[0]) })
			if at < 0 || lines[at] != tt.want[0] || len(tt.want) > 1 && (at+1 >= len(lines) || lines[at+1] != tt.want[1]) {
				t.Errorf("home reads\n%s\nwant %q in it", strings.Join(lines, "\n"), tt.want)
			}
		})
	}
}

// Decision 76: in the search, letters type into the query, those the
// columns take as keys among them; and a query wider than its line is cut
// from its start, its end and the cursor in sight, beside how many match.
func TestTheSearchTypesLettersAndKeepsItsCursorInSight(t *testing.T) {
	t.Parallel()
	lines := drawn(t, homeWorld(), screen.Size{Cols: 52, Rows: 30}, "/", "q", "s", "w", "p", "a")
	if !has(lines, "/ qswpa") {
		t.Errorf("the search reads\n%s\nwant / qswpa typed", strings.Join(lines, "\n"))
	}
	long := []string{"/"}
	for range 60 {
		long = append(long, "x")
	}
	lines = drawn(t, homeWorld(), screen.Size{Cols: 52, Rows: 30}, append(long, "Z")...)
	query := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, " / ") })
	if query < 0 || !strings.Contains(lines[query], "/ …xxx") || !strings.Contains(lines[query], "xxxZ") || !strings.Contains(lines[query], "0 match · esc clears") {
		t.Errorf("the search reads\n%s\nwant its query cut from its start, ending xxxZ, and how many match", strings.Join(lines, "\n"))
	}
}

// Decision 76: the tier's words, too wide to join its line, wrap under it
// rather than being cut.
func TestTheTiersWordsWrapUnderIt(t *testing.T) {
	t.Parallel()
	w := homeWorld()
	for i, u := range w.Units {
		if u.Path == prod("api/database") {
			w.Units[i].Levels = seam.TierLevels{Apply: config.LevelHuman, Destroy: config.LevelNever}
		}
	}
	lines := drawn(t, w, screen.Size{Cols: 108, Rows: 24}, toDatabase...)
	at := slices.IndexFunc(lines, func(l string) bool { return strings.HasSuffix(l, "│ tier       production") })
	if at < 0 || !strings.HasSuffix(lines[at+1], "│            apply needs you, destroy") || !strings.HasSuffix(lines[at+2], "│            never runs here") {
		t.Errorf("home reads\n%s\nwant the tier's words wrapped under it", strings.Join(lines, "\n"))
	}
}

// A waiting run's state leads with what approving it destroys, a replace
// among it, counted; one that destroys nothing leads with what it waits
// for.
func TestAWaitingRunLeadsWithWhatItDestroys(t *testing.T) {
	t.Parallel()
	changed := k7f2()
	changed.Summary.Units[0].Changes[2].Kind = seam.ChangeKindChange
	tests := []struct {
		name string
		run  listview.Run
		want string
	}{
		{"one that replaces a resource", k7f2(), "apply acme-prod/production       destroys 1 resource · waits for your approval, then your delete sign-in · flags"},
		{"one that destroys nothing", changed, "apply acme-prod/production       waits for your approval, then your delete sign-in · flags"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := homeWorld()
			w.Going = []listview.Run{tt.run}
			lines := drawn(t, w, screen.Size{Cols: 173, Rows: 53})
			if !slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, tt.want) }) {
				t.Errorf("home reads\n%s\nwant the waiting run's row to hold %q", strings.Join(lines, "\n"), tt.want)
			}
		})
	}
}

// Short of room, a waiting run's row lets the word "flags" go before its
// words give way, then its words a clause at a time down to the shortest
// that says it waits for you, at every width home draws.
func TestAWaitingRunAlwaysSaysItWaitsForYou(t *testing.T) {
	t.Parallel()
	tests := []struct {
		cols int
		want string
	}{
		{52, "destroys 1 resource · needs you · ✖1 ▲3"},
		{73, "destroys 1 resource · waits for your approval · ✖1 ▲3"},
		{108, "destroys 1 resource · waits for you · ✖1 ▲3"},
		{138, "destroys 1 resource · waits for your approval · ✖1 ▲3"},
		{173, "destroys 1 resource · waits for your approval, then your delete sign-in · flags ✖1 ▲3"},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.cols), func(t *testing.T) {
			t.Parallel()
			if lines := drawn(t, homeWorld(), screen.Size{Cols: tt.cols, Rows: 40}); !has(lines, tt.want) {
				t.Errorf("home reads\n%s\nwant the waiting run's row to hold %q", strings.Join(lines, "\n"), tt.want)
			}
		})
	}
}

// A run whose delete sign-in wasn't set up says it can't be approved,
// waiting or planned, never that it waits or can still be applied: in
// full where there's room, and in short at 52 columns.
func TestARunWhoseSignInIsntSetUpSaysItCantBeApproved(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		state seam.State
		cols  int
		want  string
	}{
		{"waiting, in full", seam.StateWaiting, 173, "destroys 1 resource · can't be approved: its delete sign-in wasn't set up · flags ✖1 ▲3"},
		{"planned, in full", seam.StatePlanned, 173, "destroys 1 resource · planned · can't be approved: its delete sign-in wasn't set up · flags ✖1 ▲3"},
		{"waiting, in short", seam.StateWaiting, 52, "destroys 1 resource · can't be approved"},
		{"planned, in short", seam.StatePlanned, 52, "destroys 1 resource · can't be approved"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := homeWorld()
			k := k7f2()
			k.State, k.SignInMissing = tt.state, true
			w.Going = []listview.Run{k}
			lines := drawn(t, w, screen.Size{Cols: tt.cols, Rows: 40})
			if !has(lines, tt.want) || has(lines, "waits for") || has(lines, "can still be applied") {
				t.Errorf("home reads\n%s\nwant the run's row to hold %q, and nothing of waiting or applying later", strings.Join(lines, "\n"), tt.want)
			}
		})
	}
}

// What a waiting run destroys, the shortest words that say it waits for
// you, and its flags' counts never give way, on one row at 90 columns:
// beside a long target, the target is cut for them.
func TestAWaitingRunsWordsAndFlagsNeverGiveWay(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, target, want string
	}{
		{"a long target", "acme-prod/production/services/payments",
			"? k7f2  apply …/payments    destroys 1 resource · needs you · ✖1 ▲3  plan expires in 52m"},
		{"a longer one", "acme-prod/production/services/payments/gateway-eu-west-1",
			"? k7f2  apply …y-eu-west-1  destroys 1 resource · needs you · ✖1 ▲3  plan expires in 52m"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			w := homeWorld()
			k := k7f2()
			k.Target, k.RunStarted.Target = tt.target, path(tt.target)
			w.Going = []listview.Run{k}
			if lines := drawn(t, w, screen.Size{Cols: 90, Rows: 30}); !has(lines, tt.want) {
				t.Errorf("home reads\n%s\nwant the waiting run's row to read %q", strings.Join(lines, "\n"), tt.want)
			}
		})
	}
}
