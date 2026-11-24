package screen_test

import (
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/screen"
)

// A key line's hints drop as the terminal narrows: those the view names
// first, in its order, then the rest from the right; the last, q quit,
// always stays (design/terminal-ui.md, "The key line").
func TestAKeyLinesHintsDropInTheirOrder(t *testing.T) {
	t.Parallel()
	keys := []screen.Key{{"↑↓", "move"}, {"⏎", "open"}, {"l", "log"}, {"a", "apply"}, {"q", "quit"}}
	drop := []string{"l", "↑↓", "⏎"}
	tests := []struct {
		width int
		want  string
	}{
		{60, " ↑↓ move   ⏎ open   l log   a apply   q quit"},
		{44, " ↑↓ move   ⏎ open   a apply   q quit"},
		{36, " ⏎ open   a apply   q quit"},
		{26, " a apply   q quit"},
		{17, " q quit"},
		{4, " q quit"},
	}
	for _, tt := range tests {
		row := screen.KeyLine(tt.width, keys, drop...)
		if got := strings.TrimRight(row.Text(), " "); got != tt.want {
			t.Errorf("at %d columns, the key line reads %q, want %q", tt.width, got, tt.want)
		}
	}
}
