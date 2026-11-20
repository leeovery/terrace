package terminal_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/leeovery/terrace/internal/ink"
	"github.com/leeovery/terrace/internal/terminal"
	"github.com/leeovery/terrace/internal/testguard"
)

func TestMain(m *testing.M) { testguard.Main(m) }

// Ctrl-C arrives as a key, as the view sets the terminal; Esc alone is a
// key, and an escape sequence, as an arrow sends or a late answer to the
// background query, is dropped whole.
func TestDecodeReadsTheKeysAViewTakes(t *testing.T) {
	t.Parallel()
	ctrlC, esc, enter := terminal.Key{Kind: terminal.KeyCtrlC}, terminal.Key{Kind: terminal.KeyEsc}, terminal.Key{Kind: terminal.KeyEnter}
	r := func(c rune) terminal.Key { return terminal.Key{Rune: c} }
	tests := []struct {
		name string
		in   string
		want []terminal.Key
	}{
		{"Ctrl-C", "\x03", []terminal.Key{ctrlC}},
		{"Esc alone", "\x1b", []terminal.Key{esc}},
		{"Enter", "\r", []terminal.Key{enter}},
		{"characters", "dé", []terminal.Key{r('d'), r('é')}},
		{"an arrow dropped", "\x1b[Ad", []terminal.Key{r('d')}},
		{"a late answer to OSC 11 dropped", "\x1b]11;rgb:2e2e/3434/4040\x07c", []terminal.Key{r('c')}},
		{"a late answer to DA1 dropped", "\x1b[?62;22c", nil},
		{"other controls dropped", "\x01\x7fd", []terminal.Key{r('d')}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := terminal.Decode([]byte(tt.in)); !slices.Equal(got, tt.want) {
				t.Errorf("Decode(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

// The background is read from the OSC 11 answer wherever it sits among the
// terminal's answers, ended by BEL or ST (design/terminal-ui.md, "Dark or
// light").
func TestParseAnswerFindsTheBackground(t *testing.T) {
	t.Parallel()
	dark := ink.RGB{R: 0x2e, G: 0x34, B: 0x40}
	tests := []struct {
		name   string
		answer string
		want   ink.RGB
		ok     bool
	}{
		{"ended by BEL", "\x1b]11;rgb:2e2e/3434/4040\x07", dark, true},
		{"ended by ST", "\x1b]11;rgb:2e2e/3434/4040\x1b\\", dark, true},
		{"before DA1's answer", "\x1b]11;rgb:2e2e/3434/4040\x07\x1b[?62;22c", dark, true},
		{"after a key typed", "d\x1b]11;rgb:2e2e/3434/4040\x07", dark, true},
		{"DA1's answer alone", "\x1b[?62;22c", ink.RGB{}, false},
		{"cut short", "\x1b]11;rgb:2e2e/34", ink.RGB{}, false},
		{"nothing", "", ink.RGB{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := terminal.ParseAnswer([]byte(tt.answer))
			if got != tt.want || ok != tt.ok {
				t.Errorf("ParseAnswer(%q) = %v, %t; want %v, %t", tt.answer, got, ok, tt.want, tt.ok)
			}
		})
	}
}

// A file that's no terminal is never asked anything: it has no size, no
// background, and takes no keys.
func TestAFileThatsNoTerminalIsAskedNothing(t *testing.T) {
	t.Parallel()
	f, err := os.Create(filepath.Join(t.TempDir(), "out"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }() // a temporary file, only read here

	if terminal.IsTerminal(f) {
		t.Error("IsTerminal(a file) = true, want false")
	}
	if cols, rows := terminal.Size(f); cols != 0 || rows != 0 {
		t.Errorf("Size(a file) = %d, %d; want none", cols, rows)
	}
	if bg, ok := terminal.Background(f, f, terminal.AskWithin); ok {
		t.Errorf("Background(a file) = %v, true; want none, and nothing written", bg)
	}
	if _, err := terminal.OpenKeys(f); err == nil {
		t.Error("OpenKeys(a file) gave keys, want an error")
	}
	if info, err := f.Stat(); err != nil || info.Size() != 0 {
		t.Errorf("the file holds %d bytes (%v), want none written to it", info.Size(), err)
	}
}
