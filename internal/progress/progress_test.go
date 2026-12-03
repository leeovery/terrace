package progress_test

import (
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/progress"
)

const part progress.Part = "units"

// Start tells a part as it starts, with its count, and once what it
// returns is called, as it lands.
func TestStartTellsAPartAsItStartsAndAsItLands(t *testing.T) {
	var told []progress.Report
	tell := progress.Tell(func(r progress.Report) { told = append(told, r) })

	landed := tell.Start(part, 7)

	started := []progress.Report{{Part: part, Count: 7}}
	if !slices.Equal(told, started) {
		t.Fatalf("Start(%q, 7) told %+v, want %+v", part, told, started)
	}
	landed()
	if want := append(started, progress.Report{Part: part, Count: 7, Landed: true}); !slices.Equal(told, want) {
		t.Errorf("landing told %+v, want %+v", told, want)
	}
}

// Count tells a part under way its count changed.
func TestCountTellsAPartsNewCount(t *testing.T) {
	var told []progress.Report
	tell := progress.Tell(func(r progress.Report) { told = append(told, r) })

	tell.Count(part, 2)

	if want := []progress.Report{{Part: part, Count: 2}}; !slices.Equal(told, want) {
		t.Errorf("Count(%q, 2) told %+v, want %+v", part, told, want)
	}
}

// A nil Tell tells nothing, and its landing does nothing.
func TestANilTellTellsNothing(t *testing.T) {
	var tell progress.Tell

	tell.Start(part, 1)()
	tell.Count(part, 1)
}
