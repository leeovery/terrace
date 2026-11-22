package cli_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/rivo/uniseg"

	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/config"
)

// sgr is an SGR escape, which sets a pen.
var sgr = regexp.MustCompile("\x1b\\[[0-9;]*m")

// 3.3.1, 8.2.3: in a terminal each list draws at the terminal's width, in
// colour, asking the terminal its background alone: it reads no keys and
// takes no Ctrl-Z. Piped, it's plain text, with no escape anywhere.
func TestEachListDrawsInATerminalAndPrintsPlainWhenPiped(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		arrange func(w *world)
	}{
		{"runs", []string{"runs"}, func(w *world) { w.start(started(config.VerbPlan)) }},
		{"accounts", []string{"accounts"}, func(w *world) { w.lists.accounts = someAccounts() }},
		{"ls", []string{"ls"}, func(w *world) { w.lists.units = someUnits() }},
		{"output", []string{"output", "acme-prod/production"}, func(w *world) { w.lists.outputs = someReads() }},
		{"note", []string{"note", "k7f2", "the replacement is expected"}, func(w *world) { w.start(started(config.VerbPlan)) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			tt.arrange(w)
			scr := &screen{cols: 73, rows: 40}
			w.screen, w.terminals = scr, cli.Terminals{Stdin: true, Stdout: true}
			w.env = map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"}

			code, drawn, _ := w.terrace(tt.args...)

			if code != 0 || !strings.Contains(drawn, "\x1b[") {
				t.Fatalf("terrace %s in a terminal = %d, %q; want 0 and colour", tt.name, code, drawn)
			}
			for line := range strings.Lines(sgr.ReplaceAllString(drawn, "")) {
				line = strings.TrimSuffix(line, "\n")
				if uniseg.StringWidth(line) >= scr.cols {
					t.Errorf("terrace %s draws %q, past the terminal's last column", tt.name, line)
				}
			}
			if scr.keys != nil || scr.stops != nil || scr.asked != 1 {
				t.Errorf("terrace %s opened keys %t, took Ctrl-Z %t, and asked the background %d times; want neither, and once",
					tt.name, scr.keys != nil, scr.stops != nil, scr.asked)
			}

			w.screen, w.terminals = nil, cli.Terminals{}
			if tt.name == "note" {
				return
			}
			if _, piped, _ := w.terrace(tt.args...); strings.Contains(piped, "\x1b") || !strings.HasPrefix(piped, " terrace ─ ") {
				t.Errorf("terrace %s piped = %q, want its header, with no escape", tt.name, piped)
			}
		})
	}
}
