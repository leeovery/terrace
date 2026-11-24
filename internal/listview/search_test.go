package listview_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/lists"
	"github.com/leeovery/terrace/internal/listview"
	"github.com/leeovery/terrace/internal/unit"
)

// searched is a tree of two accounts' units to search, from the root.
func searched(query string) listview.Search {
	var units []lists.Unit
	for _, p := range []string{
		"acme-prod/production/api/database", "acme-prod/production/api/cache", "acme-prod/production/data/etl",
		"acme-prod/production/data/bucket", "acme-prod/production/web/cdn", "acme-staging/staging/api/database",
	} {
		units = append(units, applied2d(p))
	}
	return listview.Search{Tree: listview.Tree{From: unit.Root(), RootName: "infra", Units: units, When: listedAt}, Query: query}
}

// A unit matches by its path below its top row: the query whole where it
// appears, else its letters in order, case aside.
func TestASearchMatchesTheQueryWholeOrItsLettersInOrder(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, query string
		want        int
	}{
		{"every unit, for nothing typed", "", 6},
		{"the query whole, in folders and units", "data", 4},
		{"case aside", "DATA", 4},
		{"the letters in order", "wcd", 1},
		{"not the letters out of order", "dcw", 0},
		{"not the top row's names", "staging", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := searched(tt.query).Matches(); got != tt.want {
				t.Errorf("%q matches %d units, want %d", tt.query, got, tt.want)
			}
		})
	}
}

// A search keeps every top row, saying how many of its units match, and
// under it only the rows that hold a match; one row folds the rest, as
// folders where they all are.
func TestASearchKeepsTheRowsThatHoldAMatchAndFoldsTheRest(t *testing.T) {
	t.Parallel()
	got := text(searched("etl").Rows(120).Rows)
	for _, want := range []string{"acme-prod/production", "1 match", "data", "etl", "1 more", "2 more folders", "acme-staging/staging", "no match"} {
		if lineWith(got, want) == "" {
			t.Errorf("the search reads\n%s\nwant a line with %q", got, want)
		}
	}
	for _, gone := range []string{"database", "bucket", "cdn"} {
		if line := lineWith(got, gone); line != "" {
			t.Errorf("the search reads\n%s\nwant no line with %q", got, gone)
		}
	}
}

// The letters that match are bold in the accent, and a unit's row says
// which unit it shows.
func TestASearchMarksTheLettersThatMatch(t *testing.T) {
	t.Parallel()
	laid := searched("etl").Rows(120)
	at := slices.IndexFunc(laid.Rows, func(r ink.Row) bool { return strings.Contains(r.Text(), "etl") })
	if at < 0 {
		t.Fatalf("the search reads\n%s\nwant etl's row", text(laid.Rows))
	}
	pal := ink.Palette{Depth: ink.DepthTrue, Shade: ink.ShadeDark}
	var etl ink.Row
	etl.Put(0, "etl", ink.AccentBold)
	if got := laid.Rows[at].Encode(pal); !strings.Contains(got, etl.Encode(pal)) {
		t.Errorf("etl's row is %q, want etl bold in the accent", got)
	}
	if want := path("acme-prod/production/data/etl"); laid.Units[at] != want {
		t.Errorf("etl's row shows %v, want %v", laid.Units[at], want)
	}
}
