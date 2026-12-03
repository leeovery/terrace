package cli_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/rivo/uniseg"

	"github.com/leeovery/terrace/internal/cli"
	"github.com/leeovery/terrace/internal/config"
)

// 3.3.1: a list in a terminal it can't read keys from, stdin elsewhere,
// draws in colour without asking the terminal anything.
func TestAListAsksNothingOfATerminalItCantReadFrom(t *testing.T) {
	w := newWorld(t)
	w.start(started(config.VerbPlan))
	scr := &screen{cols: 73, rows: 40}
	w.screen, w.terminals = scr, cli.Terminals{Stdout: true}
	w.env = map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"}

	code, drawn, _ := w.terrace("runs")

	if code != 0 || !strings.Contains(drawn, "\x1b[") || scr.asked != 0 {
		t.Errorf("terrace runs = %d, colour %t, asking the background %d times; want 0, colour, and never",
			code, strings.Contains(drawn, "\x1b["), scr.asked)
	}
}

// 4.8.7: SIGTERM and SIGHUP end a list's wait for the terminal's answer as
// an interrupt does: it's asked under the context they end.
func TestAListsQuestionOfTheTerminalEndsWithATerminate(t *testing.T) {
	w := newWorld(t)
	w.start(started(config.VerbPlan))
	scr := &screen{cols: 73, rows: 40}
	w.screen, w.terminals = scr, cli.Terminals{Stdin: true, Stdout: true}
	w.env = map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"}
	w.terminated = func(ctx context.Context) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(ctx)
		cancel()
		return ctx, cancel
	}

	code, _, _ := w.terrace("runs")

	if code != 0 || scr.asked != 1 || !scr.askedEnded {
		t.Errorf("terrace runs = %d, asking the background %d times, its context ended %t; want 0, once, under the context a terminate ends",
			code, scr.asked, scr.askedEnded)
	}
}

// sgr is an SGR escape, which sets a pen.
var sgr = regexp.MustCompile("\x1b\\[[0-9;]*m")

// 3.3.1, 8.2.3: in a terminal each list draws at the terminal's width, in
// colour, asking the terminal its background alone: it reads no keys.
// Those that gather as they're watched take Ctrl-Z while they do, so it
// puts the terminal back before the process stops, and hand it back once
// printed (decision 85); the rest take none. Piped, it's plain text, with
// no escape anywhere.
func TestEachListDrawsInATerminalAndPrintsPlainWhenPiped(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		arrange func(w *world)
		gathers bool
	}{
		{"runs", []string{"runs"}, func(w *world) { w.start(started(config.VerbPlan)) }, false},
		{"accounts", []string{"accounts"}, func(w *world) { w.lists.accounts = someAccounts() }, true},
		{"ls", []string{"ls"}, func(w *world) { w.lists.units = someUnits() }, true},
		{"output", []string{"output", "acme-prod/production"}, func(w *world) { w.lists.outputs = someReads() }, true},
		{"note", []string{"note", "k7f2", "the replacement is expected"}, func(w *world) { w.start(started(config.VerbPlan)) }, false},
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
			took, handed := scr.stops != nil, scr.stops != nil && scr.stops.released.Load()
			if scr.keys != nil || took != tt.gathers || took && !handed || scr.asked != 1 {
				t.Errorf("terrace %s opened keys %t, took Ctrl-Z %t, handed it back %t, and asked the background %d times; want no keys, Ctrl-Z taken and handed back %t, the background once",
					tt.name, scr.keys != nil, took, handed, scr.asked, tt.gathers)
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
