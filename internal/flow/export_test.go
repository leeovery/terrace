package flow

import (
	"github.com/leeovery/terrace/internal/seam"
	"github.com/leeovery/terrace/internal/unit"
)

// KeyLineText is keys laid out as a key line in a line width cells wide,
// as text: each key and what it does.
func KeyLineText(width int, keys ...[2]string) string {
	s := newSheet(form{width: width})
	ks := make([]key, len(keys))
	for i, k := range keys {
		ks[i] = key{k[0], k[1]}
	}
	s.keyLine(ks)
	row := s.done()[0]
	return row.Text()
}

// PlanText is planText: OpenTofu's plan text among a unit's lines.
func PlanText(lines []string) []string { return planText(lines) }

// LatestLine is latestLine: an OpenTofu line as a unit's status shows it.
func LatestLine(line string) (string, bool) { return latestLine(line) }

// SignInFor is signInFor: why the run needs the delete sign-in.
func (v *View) SignInFor() string { return v.signInFor() }

// FlagWhat is what flag f of a round's summary sum says among its risks,
// as the run's view prints them, each unit by its path.
func FlagWhat(f seam.Flag, sum seam.Summary) string {
	return say(f, sum, unit.Path.String, raises(sum)).what
}

// CompactFlagWhat is what flag f of sum says in the compact summary, which
// prints every flag, each unit by its path.
func CompactFlagWhat(f seam.Flag, sum seam.Summary) string {
	return say(f, sum, unit.Path.String, everyFlag).what
}

// Waits is waits: why a unit waits for the next round, each unit named by
// its path.
func Waits(w *seam.Wait) string { return waits(w, unit.Path.String) }
