package home_test

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/config"
	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/home"
	"github.com/leeovery/terrace/internal/screen"
	"github.com/leeovery/terrace/internal/screen/screentest"
)

// sweepSizes are Lee's sizes, and the least width home draws at
// (design/terminal-ui.md, "The width sweep").
var sweepSizes = []screen.Size{
	{Cols: 73, Rows: 61}, {Cols: 73, Rows: 36}, {Cols: 138, Rows: 30}, {Cols: 138, Rows: 15}, {Cols: 108, Rows: 44},
	{Cols: 108, Rows: 24}, {Cols: 173, Rows: 53}, {Cols: 109, Rows: 53}, {Cols: 52, Rows: 30},
}

// longWorld is home at 14:10 in an estate whose folders and units have
// long names.
func longWorld() home.World {
	w := homeWorld()
	long := map[string]string{
		"api": "customer-facing-api", "database": "primary-postgres-database", "service": "public-api-service",
		"platform": "shared-platform-services", "endpoints": "private-vpc-interface-endpoints",
	}
	for i, u := range w.Units {
		names := u.Path.Names()
		for j, n := range names {
			if l, ok := long[n]; ok {
				names[j] = l
			}
		}
		w.Units[i].Path = path(strings.Join(names, "/"))
		for j, n := range u.Needs {
			w.Units[i].Needs[j] = path(strings.ReplaceAll(strings.ReplaceAll(n.String(), "/api/", "/customer-facing-api/"), "/platform/", "/shared-platform-services/"))
		}
	}
	return w
}

// veryLongWorld is longWorld with an account, a folder, a unit and a tier
// whose names are wider than any column, and without the account guard.
func veryLongWorld() home.World {
	w := longWorld()
	for i, u := range w.Units {
		p := u.Path.String()
		p = strings.ReplaceAll(p, "acme-prod", "acme-production-account-with-a-very-long-name")
		p = strings.ReplaceAll(p, "eu-west-1", "eu-west-1-region-folder-that-goes-on-and-on")
		p = strings.ReplaceAll(p, "vpc", "vpc-with-an-extremely-long-unit-name-that-never-ends-at-all")
		w.Units[i].Path = path(p)
		w.Units[i].Tier = config.TierName("production-tier-with-a-long-name")
		w.Units[i].Needs = nil
	}
	w.Accounts = nil
	return w
}

// sweepNames are names the sweep holds home to never cutting where
// there's room: the accounts, folders and units, and the runs' codes.
func sweepNames(w home.World) []string {
	seen := map[string]bool{}
	for _, u := range w.Units {
		for _, n := range u.Path.Names() {
			seen[n] = true
		}
	}
	for _, r := range slices.Concat(w.Going, w.Recent) {
		seen[string(r.Code)] = true
	}
	return slices.Sorted(func(yield func(string) bool) {
		for n := range seen {
			if !yield(n) {
				return
			}
		}
	})
}

// folded is a row that says how many more there are, out of view.
var folded = regexp.MustCompile(`▼ \d+ more`)

// sweepAccepted are the breaks home draws on purpose, each "view WxH:
// rule" with its reason; the test fails on one no longer drawn.
var sweepAccepted = map[string]string{
	"long 109x53: a cut name with room": cutForThePreview,
	"long 108x44: a cut name with room": cutForThePreview,
	"long 108x24: a cut name with room": cutForThePreview,
}

// cutForThePreview is why a unit's long name is cut beside blank cells: the
// blanks are the unit under the cursor's, whose room the columns keep
// (decision 76).
const cutForThePreview = "the unit under the cursor keeps its room, the units' names cut from their start"

// TestTheWidthSweepFindsNoBreakInHome draws home and its search, in each
// of the frames' worlds and the long-names world, at each sweep size, and
// holds each to the width checks, no row wider than the screen.
func TestTheWidthSweepFindsNoBreakInHome(t *testing.T) {
	t.Parallel()
	views := map[string]fixture{
		"home": fixtures["home"], "home-idle": fixtures["home-idle"], "home-finding": fixtures["home-finding"],
		"home-signed": fixtures["home-signed"], "search": fixtures["search"],
		"long":        {longWorld, at1410, []string{"←", "↓", "→"}},
		"long-search": {longWorld, at1410, []string{"/", "d", "a", "t", "a", "b"}},
		"very-long":   {veryLongWorld, at1410, nil},
	}
	seen := map[string]bool{}
	for view, f := range views {
		w := f.world()
		names := sweepNames(w)
		sweep := frametest.Sweep{Names: names, Fold: folded, Draws: func(rows []string) bool {
			return slices.ContainsFunc(rows, func(r string) bool { return strings.Contains(r, "acme-") })
		}}
		for _, size := range sweepSizes {
			h := home.New(nil, w)
			got, err := screentest.Capture(t.Context(), h, screentest.Fixture{Size: size, Now: f.now, Keys: f.keys}, nordfox)
			if err != nil {
				t.Fatalf("%s at %dx%d: %v", view, size.Cols, size.Rows, err)
			}
			for y, r := range h.Draw(size, f.now) {
				if r.Width() > size.Cols {
					t.Errorf("%s at %dx%d: row %d is %d cells wide, past the screen: %q", view, size.Cols, size.Rows, y, r.Width(), r.Text())
				}
			}
			g, err := frametest.Parse(got)
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range sweep.Check(g, size.Cols) {
				key := fmt.Sprintf("%s %dx%d: %s", view, size.Cols, size.Rows, b.Rule)
				if _, ok := sweepAccepted[key]; ok {
					seen[key] = true
					continue
				}
				t.Errorf("%s, %s", key, b.Shown)
			}
		}
	}
	for key, why := range sweepAccepted {
		if !seen[key] {
			t.Errorf("%s is accepted (%s), and no longer drawn: take it off the list", key, why)
		}
	}
}
