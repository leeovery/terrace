package listview_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/leeovery/terrace/internal/flow"
	"github.com/leeovery/terrace/internal/frametest"
	"github.com/leeovery/terrace/internal/ink"
)

// TestEachListPrintsPlainOutsideATerminal holds each list, printed where
// output isn't a terminal, to its text golden: the rows a terminal gets, at
// the flow's widest, with no escape anywhere (design/terminal-ui.md,
// "Plain output"; 8.4.3).
func TestEachListPrintsPlainOutsideATerminal(t *testing.T) {
	t.Parallel()
	for name, rows := range framed(flow.MostWidth) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			if err := flow.NewLines(&out, ink.None).Draw(rows, nil); err != nil {
				t.Fatal(err)
			}
			if strings.ContainsRune(out.String(), '\x1b') {
				t.Errorf("plain output holds an escape:\n%q", out.String())
			}
			frametest.CheckText(t, filepath.Join("testdata", "plain", name+".txt"), out.String())
		})
	}
}
